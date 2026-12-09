import hashlib
import io
import json
import re
import subprocess
import sys
import threading
from pathlib import Path
from types import ModuleType

import numpy as np
import pytest

from ai_separator.cli import TWO_STEMS, main, watch_parent
from ai_separator.separate import KARAOKE_MODEL, VOCALS_MODEL, decode, describe, ffmpeg

SONG_ID = "01JF8Z5Q4N2V7XK3M9T6R8W0YC"
PROTOCOL = Path(__file__).resolve().parents[3] / "packages/protocol"
MANIFEST = PROTOCOL / "schemas/manifest.schema.json"
STEMS = ("instrumental", "backing", "lead")
WORD = '{"timingGranularity": "word"}'  # what the fake aligner writes
# Invented words: tests never carry song lyrics.
LINE_TIMED = {
    "formatVersion": 1,
    "timingGranularity": "line",
    "lines": [
        {"id": "l1", "startMs": 1000, "endMs": 2000, "singer": "A", "lane": 0, "text": "plim vash"}
    ],
}


class FakeSeparator:
    """Stands in for audio-separator: scales the input instead of loading or downloading models."""

    fail_on: str | None = None

    def __init__(self, **_: object) -> None:
        self.torch_device = "cpu"

    def load_model(self, model: str) -> None:
        if model == self.fail_on:
            sys.exit(1)  # what audio-separator does when a model fails to load

    def separate_numpy(self, audio: np.ndarray, sample_rate: int) -> dict[str, np.ndarray]:
        assert sample_rate == 44100
        assert audio.shape[1] == 2
        return {"Vocals": audio * 0.4, "Instrumental": audio * 0.6}


@pytest.fixture
def separator(monkeypatch: pytest.MonkeyPatch) -> type[FakeSeparator]:
    module = ModuleType("audio_separator.separator")
    module.Separator = FakeSeparator  # type: ignore[attr-defined]
    monkeypatch.setitem(sys.modules, "audio_separator", ModuleType("audio_separator"))
    monkeypatch.setitem(sys.modules, "audio_separator.separator", module)
    return FakeSeparator


@pytest.fixture
def bundle(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    monkeypatch.setenv("ENCORE_MODELS_DIR", str(tmp_path / "models"))
    bundle = tmp_path / "a.ksong"
    bundle.mkdir()
    ffmpeg("-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", str(bundle / "a.wav"))
    write_manifest(bundle, "a.wav")
    return bundle


@pytest.fixture
def aligned(monkeypatch: pytest.MonkeyPatch) -> list[tuple]:
    """Stands in for align: records what it aligned from, and writes word-timed lyrics."""
    calls: list[tuple] = []

    def align(
        source: Path, vocals: list[Path], models: Path, *, offset_ms: int, out: Path
    ) -> dict[str, int]:
        calls.append((source, json.loads(source.read_text()), vocals, models, offset_ms, out))
        out.write_text(WORD)
        return {"lines": 3, "aligned": 2, "shiftMs": offset_ms}

    monkeypatch.setattr("ai_separator.cli.align", align)
    return calls


def write_manifest(bundle: Path, base_audio: str) -> None:
    manifest = {"assets": {"baseAudio": {"path": base_audio}}}
    (bundle / "manifest.json").write_text(json.dumps(manifest))


def with_lyrics(bundle: Path, doc: dict) -> None:
    manifest = json.loads((bundle / "manifest.json").read_text())
    manifest["assets"]["lyrics"] = {"path": "lyrics.json"}
    (bundle / "manifest.json").write_text(json.dumps(manifest))
    (bundle / "lyrics.json").write_text(json.dumps(doc))


def merge(bundle: Path, job: dict) -> None:
    """What core/ai does with a done job: its assets into the manifest."""
    manifest = json.loads((bundle / "manifest.json").read_text())
    manifest["assets"] |= job["assets"]
    (bundle / "manifest.json").write_text(json.dumps(manifest))


def run(bundle: Path, capsys: pytest.CaptureFixture[str], **fields: object) -> tuple[int, dict]:
    request = bundle.parent / "request.json"
    job = {"id": "job-1", "songId": SONG_ID, "bundlePath": str(bundle)} | fields
    request.write_text(json.dumps(job))
    code = main([str(request)])
    return code, json.loads(capsys.readouterr().out)


def level(path: Path) -> float:
    return float(np.sqrt(np.mean(decode(path) ** 2)))


def test_writes_three_opus_stems(
    bundle: Path, separator: type[FakeSeparator], capsys: pytest.CaptureFixture[str]
) -> None:
    code, job = run(bundle, capsys)
    assert code == 0
    assert job["status"] == "done"
    assert job["capabilities"] == {"hasThreeStems": True, "hasTwoStems": False}
    assert job["assets"].keys() == {"instrumental", "backing", "lead"}
    assert job["warnings"] == []
    schema = json.loads(MANIFEST.read_text())["$defs"]
    for role, asset in job["assets"].items():
        stem = bundle / asset["path"]
        assert asset == {
            "path": f"stems/{role}.opus",
            "mimeType": "audio/ogg",
            "sizeBytes": stem.stat().st_size,
            "sha256": hashlib.sha256(stem.read_bytes()).hexdigest(),
        }
        assert re.fullmatch(schema["asset"]["properties"]["path"]["pattern"], asset["path"])
        probe = ["ffprobe", "-v", "error", "-show_entries", "stream=codec_name,sample_rate"]
        out = subprocess.check_output([*probe, "-of", "csv=p=0", stem], text=True)
        assert out.strip() == "opus,48000"
    assert job["assets"].keys() <= schema["assets"]["properties"].keys()
    assert job["capabilities"].keys() <= schema["capabilities"]["properties"].keys()
    # Pass 1 keeps 0.6 as instrumental; pass 2 splits the 0.4 of vocals into 0.4 lead, 0.6 backing.
    mix = level(bundle / "a.wav")
    for role, gain in {"instrumental": 0.6, "lead": 0.16, "backing": 0.24}.items():
        assert level(bundle / f"stems/{role}.opus") == pytest.approx(gain * mix, rel=0.05)


def test_falls_back_to_two_stems(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr(separator, "fail_on", KARAOKE_MODEL)
    code, job = run(bundle, capsys)
    assert code == 0
    assert job["capabilities"] == {"hasThreeStems": False, "hasTwoStems": True}
    assert job["assets"].keys() == {"instrumental", "lead"}
    assert job["warnings"] == [TWO_STEMS]
    assert level(bundle / "stems/lead.opus") == pytest.approx(
        0.4 * level(bundle / "a.wav"), rel=0.05
    )


def test_fails_when_vocals_cannot_be_split(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    code, job = run(bundle, capsys)
    assert code == 1
    assert job == {
        "id": "job-1",
        "type": "ai_upgrade",
        "status": "failed",
        "songId": SONG_ID,
        "error": f"could not load {VOCALS_MODEL}, see the log",
    }
    assert not (bundle / "stems").exists()


@pytest.mark.parametrize(
    ("base_audio", "error"),
    [
        ("../a.wav", "baseAudio is outside the bundle"),
        ("missing.wav", "ffmpeg: "),
        (None, "manifest.json has no assets.baseAudio.path"),
    ],
)
def test_fails_on_a_bad_base_audio(
    bundle: Path,
    separator: type[FakeSeparator],
    capsys: pytest.CaptureFixture[str],
    base_audio: str | None,
    error: str,
) -> None:
    write_manifest(bundle, base_audio)  # type: ignore[arg-type]
    code, job = run(bundle, capsys)
    assert code == 1
    assert job["error"].startswith(error)


def test_reports_word_timed_lyrics(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    code, job = run(bundle, capsys)
    assert code == 0
    stems = [bundle / "stems/lead.opus", bundle / "stems/backing.opus"]
    source, models = bundle / "lyrics.line.json", bundle.parent / "models"
    assert aligned == [(source, LINE_TIMED, stems, models, 0, bundle / "lyrics.json")]
    assert json.loads(source.read_text()) == LINE_TIMED  # the line timing stays beside it
    assert job["capabilities"] == {"hasThreeStems": True, "hasTwoStems": False, "hasWordSync": True}
    assert job["assets"]["lyrics"] == {
        "path": "lyrics.json",
        "mimeType": "application/json",
        "sizeBytes": 29,
        "sha256": hashlib.sha256(WORD.encode()).hexdigest(),
    }
    assert job["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": 0}
    assert job["warnings"] == []
    schema = json.loads(MANIFEST.read_text())["$defs"]["alignment"]
    assert job["alignment"].keys() == schema["properties"].keys()


def test_prints_the_contract_fixture(
    bundle: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """The done Job core/ai's test merges: packages/protocol/testdata/ai-upgrade-done.json. Its
    files hold placeholders: each stem its role, the lyrics what the fake aligner writes."""

    def separate(_: Path, bundle: Path, __: Path) -> dict[str, dict[str, object]]:
        (bundle / "stems").mkdir()
        for role in STEMS:
            (bundle / f"stems/{role}.opus").write_text(role)
        return {role: describe(bundle, f"stems/{role}.opus", "audio/ogg") for role in STEMS}

    def align(*_: object, out: Path, **__: object) -> dict[str, int]:
        out.write_text(WORD)
        return {"lines": 34, "aligned": 31, "shiftMs": -1400}

    monkeypatch.setattr("ai_separator.cli.separate", separate)
    monkeypatch.setattr("ai_separator.cli.align", align)
    with_lyrics(bundle, LINE_TIMED)
    fixture = json.loads((PROTOCOL / "testdata/ai-upgrade-done.json").read_text())
    code, job = run(bundle, capsys, id=fixture["id"])
    assert code == 0
    assert job == fixture


def test_reports_lyrics_an_earlier_run_word_timed(
    bundle: Path, separator: type[FakeSeparator], capsys: pytest.CaptureFixture[str]
) -> None:
    with_lyrics(bundle, json.loads(WORD))
    code, job = run(bundle, capsys)  # the real align, never called: nothing to align from
    assert code == 0
    assert job["capabilities"]["hasWordSync"] is True
    assert job["assets"]["lyrics"]["sha256"] == hashlib.sha256(WORD.encode()).hexdigest()
    assert "alignment" not in job
    assert job["warnings"] == []
    assert not (bundle / "lyrics.line.json").exists()  # word timing (LRCLIB's own) stays


def test_a_second_run_reuses_the_stems_and_aligns_from_the_source(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    _, first = run(bundle, capsys)
    merge(bundle, first)
    stems = {role: (bundle / f"stems/{role}.opus").read_bytes() for role in STEMS}
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)  # separating again would fail
    code, job = run(bundle, capsys, lyricOffsetMs=-1500)
    assert code == 0
    assert {role: job["assets"][role] for role in STEMS} == {r: first["assets"][r] for r in STEMS}
    assert {role: (bundle / f"stems/{role}.opus").read_bytes() for role in STEMS} == stems
    # From the line timing, not the word-timed lyrics.json of the first run, moved by the nudge.
    source, doc, _, _, offset, out = aligned[1]
    assert (source, doc, offset, out) == (
        bundle / "lyrics.line.json",
        LINE_TIMED,
        -1500,
        bundle / "lyrics.json",
    )
    assert job["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": -1500}


@pytest.mark.parametrize("damage", ["changed", "missing"])
def test_separates_again_when_a_stem_is_not_as_listed(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    damage: str,
) -> None:
    _, first = run(bundle, capsys)
    merge(bundle, first)
    backing = bundle / "stems/backing.opus"
    if damage == "changed":
        backing.write_bytes(b"other")
    else:
        backing.unlink()
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    code, job = run(bundle, capsys, alignOnly=True)
    assert code == 1  # it separated, and that failed
    assert job["error"] == f"could not load {VOCALS_MODEL}, see the log"


def test_reuses_two_stems_and_still_warns(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr(separator, "fail_on", KARAOKE_MODEL)
    _, first = run(bundle, capsys)
    merge(bundle, first)
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    code, job = run(bundle, capsys)
    assert code == 0
    assert job["assets"] == first["assets"]
    assert job["capabilities"] == {"hasThreeStems": False, "hasTwoStems": True}
    assert job["warnings"] == [TWO_STEMS]


def test_a_resync_aligns_word_timed_lyrics_from_their_line_stamps(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    capsys: pytest.CaptureFixture[str],
) -> None:
    line = LINE_TIMED["lines"][0]
    tokens = [
        {"text": "plim ", "startMs": 900, "endMs": 1300},
        {"text": "vash", "startMs": 1300, "endMs": 1900},
    ]
    words = line | {"startMs": 900, "endMs": 1900, "timing": "word", "tokens": tokens}
    with_lyrics(bundle, LINE_TIMED | {"timingGranularity": "word", "lines": [words]})
    _, first = run(bundle, capsys)
    assert not aligned  # a first run leaves word timing as it is
    merge(bundle, first)
    code, job = run(bundle, capsys, alignOnly=True)
    assert code == 0
    source = bundle / "lyrics.line.json"
    expected = LINE_TIMED | {"lines": [line | {"startMs": 900, "endMs": 1900}]}
    assert aligned[0][:2] == (source, expected)
    assert json.loads(source.read_text()) == expected
    assert job["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": 0}


# Alignment that breaks, or that leaves the file as it was (no line kept), reports no lyrics and
# says why.
@pytest.mark.parametrize(
    ("fake_align", "warning"),
    [
        (lambda *_, **__: 1 / 0, "Word sync failed: division by zero"),
        (lambda *_, **__: None, "Word sync failed: no line matched the singing."),
    ],
    ids=["raises", "keeps-no-line"],
)
def test_keeps_the_stems_when_alignment_fails(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    fake_align: object,
    warning: str,
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    monkeypatch.setattr("ai_separator.cli.align", fake_align)
    code, job = run(bundle, capsys)
    assert code == 0
    assert job["status"] == "done"
    assert job["assets"].keys() == {"instrumental", "backing", "lead"}
    assert job["capabilities"] == {"hasThreeStems": True, "hasTwoStems": False}
    assert "alignment" not in job
    assert job["warnings"] == [warning]
    assert json.loads((bundle / "lyrics.json").read_text()) == LINE_TIMED


def test_rejects_invalid_request_from_stdin(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("sys.stdin", io.StringIO('{"id": "job-1"}'))
    assert main(["-"]) == 2
    out = capsys.readouterr()
    assert out.out == ""
    assert "invalid job request: songId" in out.err


def test_exits_when_the_parent_dies() -> None:
    parents = iter([100, 100, 1])  # re-parented on the third look
    codes: list[int] = []
    stopped = threading.Event()

    def stop(code: int) -> None:
        codes.append(code)
        stopped.set()

    watch_parent(0.001, lambda: next(parents), stop)
    assert stopped.wait(5)
    assert codes == [3]
