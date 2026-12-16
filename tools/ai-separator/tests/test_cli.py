import hashlib
import json
import subprocess
import sys
from pathlib import Path
from types import ModuleType

import numpy as np
import pytest
from jsonschema import Draft202012Validator

from ai_separator.bundle import Bundle
from ai_separator.cli import (
    ALIGNED,
    CHANGED,
    KEPT_STEMS,
    NO_LINE,
    SKIPPED,
    SOURCE,
    TWO_STEMS,
    find,
    kept_stems,
    main,
    merge,
)
from ai_separator.separate import KARAOKE_MODEL, VOCALS_MODEL, decode, describe, ffmpeg

SONG_ID = "01JF8Z5Q4N2V7XK3M9T6R8W0YC"
SCHEMA = Path(__file__).resolve().parents[3] / "packages/protocol/schemas/manifest.schema.json"
VALIDATOR = Draft202012Validator(json.loads(SCHEMA.read_text()))
STEMS = ("instrumental", "backing", "lead")
CAPABILITIES = ("hasThreeStems", "hasTwoStems", "hasWordSync", "hasPitchMap", "hasVideo")
CAPABILITIES += ("videoHasBurnedLyrics",)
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
        print(f"loading {model}")  # a library printing to stdout must not mix with the summaries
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
    """`a.ksong` in a library folder: a 1 s tone and a manifest as Encore writes it."""
    monkeypatch.setenv("ENCORE_MODELS_DIR", str(tmp_path / "models"))
    bundle = tmp_path / "library/a.ksong"
    bundle.mkdir(parents=True)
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


def write_manifest(bundle: Path, base_audio: str | None, **fields: object) -> None:
    base = {"path": base_audio, "mimeType": "audio/wav", "sizeBytes": 0, "sha256": "0" * 64}
    manifest = {
        "schemaVersion": 1,
        "id": SONG_ID,
        "title": "Song",
        "artist": "Band",
        "durationMs": 1000,
        "lyricOffsetMs": 0,
        "duetMode": "solo",
        "singers": [{"id": "A", "label": "Singer", "colorSlot": 0}],
        "capabilities": dict.fromkeys(CAPABILITIES, False),
        "assets": {} if base_audio is None else {"baseAudio": base},
        "source": {"type": "local_folder"},
    }
    (bundle / "manifest.json").write_text(json.dumps(manifest | fields))


def edit_manifest(bundle: Path, **fields: object) -> None:
    """What Encore does to a manifest, e.g. when the user nudges the lyrics."""
    manifest = json.loads((bundle / "manifest.json").read_text())
    (bundle / "manifest.json").write_text(json.dumps(manifest | fields))


def manifest_of(bundle: Path) -> dict:
    """The bundle's manifest, which must be valid (manifest.schema.json)."""
    manifest = json.loads((bundle / "manifest.json").read_text())
    VALIDATOR.validate({k: v for k, v in manifest.items() if k != "futureField"})
    return manifest


def with_lyrics(bundle: Path, doc: dict) -> None:
    (bundle / "lyrics.json").write_text(json.dumps(doc))
    assets = manifest_of(bundle)["assets"]
    edit_manifest(
        bundle, assets=assets | {"lyrics": describe(bundle, "lyrics.json", "application/json")}
    )


def run(capsys: pytest.CaptureFixture[str], *args: str | Path) -> tuple[int, list[str]]:
    code = main([str(arg) for arg in args])
    return code, capsys.readouterr().out.splitlines()


def level(path: Path) -> float:
    return float(np.sqrt(np.mean(decode(path) ** 2)))


def test_writes_three_opus_stems(
    bundle: Path, separator: type[FakeSeparator], capsys: pytest.CaptureFixture[str]
) -> None:
    assert run(capsys, bundle.parent) == (0, ["a.ksong: 3 stems"])
    manifest = manifest_of(bundle)
    assert manifest["capabilities"]["hasThreeStems"] is True
    assert manifest["capabilities"]["hasTwoStems"] is False
    assert manifest["assets"].keys() == {"baseAudio", *STEMS}
    assert "warnings" not in manifest
    for role in STEMS:
        stem = bundle / f"stems/{role}.opus"
        assert manifest["assets"][role] == {
            "path": f"stems/{role}.opus",
            "mimeType": "audio/ogg",
            "sizeBytes": stem.stat().st_size,
            "sha256": hashlib.sha256(stem.read_bytes()).hexdigest(),
        }
        probe = ["ffprobe", "-v", "error", "-show_entries", "stream=codec_name,sample_rate"]
        out = subprocess.check_output([*probe, "-of", "csv=p=0", stem], text=True)
        assert out.strip() == "opus,48000"
    # Pass 1 keeps 0.6 as instrumental; pass 2 splits the 0.4 of vocals into 0.4 lead, 0.6 backing.
    mix = level(bundle / "a.wav")
    for role, gain in {"instrumental": 0.6, "lead": 0.16, "backing": 0.24}.items():
        assert level(bundle / f"stems/{role}.opus") == pytest.approx(gain * mix, rel=0.05)
    assert sorted(p.name for p in bundle.iterdir()) == ["a.wav", "manifest.json", "stems"]


def test_falls_back_to_two_stems(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr(separator, "fail_on", KARAOKE_MODEL)
    assert run(capsys, bundle) == (0, [f"{bundle}: 2 stems ({TWO_STEMS})"])
    manifest = manifest_of(bundle)
    assert manifest["capabilities"]["hasThreeStems"] is False
    assert manifest["capabilities"]["hasTwoStems"] is True
    assert manifest["assets"].keys() == {"baseAudio", "instrumental", "lead"}
    assert manifest["warnings"] == [TWO_STEMS]
    assert level(bundle / "stems/lead.opus") == pytest.approx(
        0.4 * level(bundle / "a.wav"), rel=0.05
    )


def test_fails_when_vocals_cannot_be_split(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    before = (bundle / "manifest.json").read_text()
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    code, out = run(capsys, bundle.parent)
    assert (code, out) == (1, [f"a.ksong: failed: could not load {VOCALS_MODEL}, see the log"])
    assert (bundle / "manifest.json").read_text() == before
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
    write_manifest(bundle, base_audio)
    code, out = run(capsys, bundle.parent)
    assert code == 1
    assert len(out) == 1
    assert out[0].startswith(f"a.ksong: failed: {error}")


def test_word_syncs_line_timed_lyrics(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    edit_manifest(bundle, reviewed=True)
    assert run(capsys, bundle.parent) == (0, ["a.ksong: 3 stems, 2 of 3 lines word-synced"])
    stems = [bundle / "stems/lead.opus", bundle / "stems/backing.opus"]
    source, models = bundle / SOURCE, bundle.parent.parent / "models"
    assert aligned == [(source, LINE_TIMED, stems, models, 0, bundle / ALIGNED)]
    assert json.loads(source.read_text()) == LINE_TIMED  # the line timing stays beside it
    assert (bundle / "lyrics.json").read_text() == WORD
    assert not (bundle / ALIGNED).exists()
    manifest = manifest_of(bundle)
    assert manifest["capabilities"]["hasWordSync"] is True
    assert manifest["assets"]["lyrics"] == {
        "path": "lyrics.json",
        "mimeType": "application/json",
        "sizeBytes": 29,
        "sha256": hashlib.sha256(WORD.encode()).hexdigest(),
    }
    assert manifest["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": 0}
    assert "reviewed" not in manifest  # the user reviewed other lyrics
    assert "warnings" not in manifest


def test_reports_lyrics_an_earlier_run_word_timed(
    bundle: Path, separator: type[FakeSeparator], capsys: pytest.CaptureFixture[str]
) -> None:
    with_lyrics(bundle, json.loads(WORD))
    code, _ = run(capsys, bundle)  # the real align, never called: nothing to align from
    assert code == 0
    manifest = manifest_of(bundle)
    assert manifest["capabilities"]["hasWordSync"] is True
    assert manifest["assets"]["lyrics"]["sha256"] == hashlib.sha256(WORD.encode()).hexdigest()
    assert "alignment" not in manifest
    assert "warnings" not in manifest
    assert not (bundle / SOURCE).exists()  # word timing (LRCLIB's own) stays


def test_skips_a_bundle_that_is_done(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    run(capsys, bundle.parent)
    done = (bundle / "manifest.json").read_text()
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)  # separating again would fail
    assert run(capsys, bundle.parent) == (0, ["a.ksong: skipped, done"])
    assert len(aligned) == 1
    assert (bundle / "manifest.json").read_text() == done


def test_a_second_run_reuses_the_stems_and_aligns_lyrics_still_line_timed(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    monkeypatch.setattr("ai_separator.cli.align", lambda *_, **__: None)  # no line matched
    assert run(capsys, bundle.parent) == (0, [f"a.ksong: 3 stems ({NO_LINE})"])
    first = manifest_of(bundle)["assets"]
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    aligned = []

    def align(source: Path, *_: object, out: Path, **__: object) -> dict[str, int]:
        aligned.append(source)
        out.write_text(WORD)
        return {"lines": 1, "aligned": 1}

    monkeypatch.setattr("ai_separator.cli.align", align)
    assert run(capsys, bundle.parent) == (0, ["a.ksong: 3 stems, 1 of 1 lines word-synced"])
    assert aligned == [bundle / SOURCE]
    manifest = manifest_of(bundle)
    assert {role: manifest["assets"][role] for role in STEMS} == {r: first[r] for r in STEMS}
    assert "warnings" not in manifest


def test_resync_reuses_the_stems_and_aligns_from_the_source(
    bundle: Path,
    separator: type[FakeSeparator],
    aligned: list[tuple],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    run(capsys, bundle.parent)
    first = manifest_of(bundle)["assets"]
    stems = {role: (bundle / f"stems/{role}.opus").read_bytes() for role in STEMS}
    edit_manifest(bundle, lyricOffsetMs=-1500)  # the user's nudge
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)  # separating again would fail
    assert run(capsys, "--resync", bundle.parent) == (
        0,
        ["a.ksong: 3 stems, 2 of 3 lines word-synced"],
    )
    manifest = manifest_of(bundle)
    assert {role: manifest["assets"][role] for role in STEMS} == {r: first[r] for r in STEMS}
    assert {role: (bundle / f"stems/{role}.opus").read_bytes() for role in STEMS} == stems
    # From the line timing, not the word-timed lyrics.json of the first run, moved by the nudge.
    source, doc, _, _, offset, out = aligned[1]
    assert (source, doc, offset, out) == (bundle / SOURCE, LINE_TIMED, -1500, bundle / ALIGNED)
    assert manifest["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": -1500}
    assert manifest["lyricOffsetMs"] == 0


@pytest.mark.parametrize("damage", ["changed", "missing"])
def test_resync_separates_again_when_a_stem_is_not_as_listed(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    damage: str,
) -> None:
    run(capsys, bundle.parent)
    backing = bundle / "stems/backing.opus"
    if damage == "changed":
        backing.write_bytes(b"other")
    else:
        backing.unlink()
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    code, out = run(capsys, "--resync", bundle.parent)
    assert (code, out) == (1, [f"a.ksong: failed: could not load {VOCALS_MODEL}, see the log"])


def test_resync_reuses_two_stems_and_still_warns(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr(separator, "fail_on", KARAOKE_MODEL)
    run(capsys, bundle.parent)
    first = manifest_of(bundle)
    monkeypatch.setattr(separator, "fail_on", VOCALS_MODEL)
    assert run(capsys, bundle.parent) == (0, ["a.ksong: skipped, done"])
    assert run(capsys, "--resync", bundle.parent) == (0, [f"a.ksong: 2 stems ({TWO_STEMS})"])
    manifest = manifest_of(bundle)
    assert manifest["assets"] == first["assets"]
    assert manifest["capabilities"] == first["capabilities"]
    assert manifest["warnings"] == [TWO_STEMS]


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
    run(capsys, bundle.parent)
    assert not aligned  # a run without --resync leaves word timing as it is
    assert run(capsys, "--resync", bundle.parent) == (
        0,
        ["a.ksong: 3 stems, 2 of 3 lines word-synced"],
    )
    expected = LINE_TIMED | {"lines": [line | {"startMs": 900, "endMs": 1900}]}
    assert aligned[0][:2] == (bundle / SOURCE, expected)
    assert json.loads((bundle / SOURCE).read_text()) == expected
    assert manifest_of(bundle)["alignment"] == {"lines": 3, "aligned": 2, "shiftMs": 0}


# Alignment that breaks, or that leaves the file as it was (no line kept), keeps the lyrics as
# they were and says why.
@pytest.mark.parametrize(
    ("fake_align", "warning"),
    [
        (lambda *_, **__: 1 / 0, "Word sync failed: division by zero"),
        (lambda *_, **__: None, NO_LINE),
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
    edit_manifest(bundle, lyricOffsetMs=300, warnings=["From an earlier run."])
    monkeypatch.setattr("ai_separator.cli.align", fake_align)
    assert run(capsys, bundle.parent) == (0, [f"a.ksong: 3 stems ({warning})"])
    manifest = manifest_of(bundle)
    assert manifest["assets"].keys() == {"baseAudio", "lyrics", *STEMS}
    assert manifest["capabilities"]["hasThreeStems"] is True
    assert manifest["capabilities"]["hasWordSync"] is False
    assert "alignment" not in manifest
    assert manifest["warnings"] == [warning]
    assert manifest["lyricOffsetMs"] == 300
    assert json.loads((bundle / "lyrics.json").read_text()) == LINE_TIMED
    assert json.loads((bundle / SOURCE).read_text()) == LINE_TIMED
    assert not (bundle / ALIGNED).exists()


def test_keeps_lyrics_the_app_replaced_during_the_run(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    with_lyrics(bundle, LINE_TIMED)
    edit_manifest(bundle, lyricOffsetMs=-1500)
    other = LINE_TIMED | {"lines": [LINE_TIMED["lines"][0] | {"text": "zo brell"}]}

    def align(source: Path, *_: object, out: Path, **__: object) -> dict[str, int]:
        out.write_text(WORD)
        # Try other lyrics, meanwhile: Encore writes both files and the manifest.
        (bundle / SOURCE).write_text(json.dumps(other))
        with_lyrics(bundle, other)
        return {"lines": 1, "aligned": 1}

    monkeypatch.setattr("ai_separator.cli.align", align)
    assert run(capsys, bundle.parent) == (0, [f"a.ksong: 3 stems ({CHANGED})"])
    manifest = manifest_of(bundle)
    assert manifest["assets"].keys() == {"baseAudio", "lyrics", *STEMS}
    assert manifest["assets"]["lyrics"] == describe(bundle, "lyrics.json", "application/json")
    assert manifest["capabilities"]["hasWordSync"] is False
    assert "alignment" not in manifest
    assert manifest["lyricOffsetMs"] == -1500
    assert manifest["warnings"] == [CHANGED]
    assert json.loads((bundle / "lyrics.json").read_text()) == other
    assert json.loads((bundle / SOURCE).read_text()) == other
    assert not (bundle / ALIGNED).exists()


# Source lyrics with a field this tool does not know, and them moved by -1500 ms, clamped at 0.
SOURCE_LINES = [
    {"id": "l1", "startMs": 1000, "endMs": 3000, "text": "tin roofs", "futureField": 1},
    {"id": "l2", "startMs": 4000, "endMs": 5000, "text": "hum"},
]
NUDGED_LINES = [
    {"id": "l1", "startMs": 0, "endMs": 1500, "text": "tin roofs", "futureField": 1},
    {"id": "l2", "startMs": 2500, "endMs": 3500, "text": "hum"},
]


def test_resync_clears_the_nudge(
    bundle: Path,
    separator: type[FakeSeparator],
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    offsets: list[int] = []
    alignment: dict[str, int] | None = {"lines": 2, "aligned": 2, "shiftMs": -200}
    nudge_meanwhile: int | None = None

    def align(*_: object, offset_ms: int, out: Path, **__: object) -> dict[str, int] | None:
        offsets.append(offset_ms)
        if nudge_meanwhile is not None:
            edit_manifest(bundle, lyricOffsetMs=nudge_meanwhile)
        if alignment:
            out.write_text(WORD)
        return alignment

    def source() -> list[dict]:
        return json.loads((bundle / SOURCE).read_text())["lines"]

    monkeypatch.setattr("ai_separator.cli.align", align)
    with_lyrics(bundle, LINE_TIMED)
    assert run(capsys, bundle.parent)[0] == 0
    assert offsets == [0]  # a split without a nudge
    # The source the run aligns from, timed as LRCLIB has it, and the user's nudge.
    (bundle / SOURCE).write_text(json.dumps(LINE_TIMED | {"lines": SOURCE_LINES}))
    edit_manifest(bundle, lyricOffsetMs=-1500)
    assert run(capsys, "--resync", bundle.parent)[0] == 0
    assert offsets[1] == -1500
    manifest = manifest_of(bundle)
    assert manifest["lyricOffsetMs"] == 0
    assert manifest["alignment"] == {"lines": 2, "aligned": 2, "shiftMs": -200}
    assert source() == NUDGED_LINES  # the nudge cleared is in the source, for the next re-sync

    alignment = None  # no line aligned: the nudge stays
    edit_manifest(bundle, lyricOffsetMs=700)
    assert run(capsys, "--resync", bundle.parent) == (0, [f"a.ksong: 3 stems ({NO_LINE})"])
    assert manifest_of(bundle)["lyricOffsetMs"] == 700
    assert source() == NUDGED_LINES

    # A nudge made during the run is what is left once the one baked in comes off.
    alignment, nudge_meanwhile = {"lines": 2, "aligned": 1, "shiftMs": 700}, 900
    assert run(capsys, "--resync", bundle.parent)[0] == 0
    assert offsets[3] == 700
    assert manifest_of(bundle)["lyricOffsetMs"] == 200
    assert [(line["startMs"], line["endMs"]) for line in source()] == [(700, 2200), (3200, 4200)]


def write_stems(bundle: Path, roles: tuple[str, ...] = STEMS) -> dict[str, dict]:
    """Stem files holding their role, and their manifest assets."""
    (bundle / "stems").mkdir(exist_ok=True)
    for role in roles:
        (bundle / f"stems/{role}.opus").write_text(role)
    return {role: describe(bundle, f"stems/{role}.opus", "audio/ogg") for role in roles}


def test_merge(bundle: Path) -> None:
    """A run's result merged over a manifest with old stems and lyrics, then a two-stem result
    over the three stems it left, before and after that result wrote over them."""
    old = {
        "path": "stems/backing.opus",
        "mimeType": "audio/ogg",
        "sizeBytes": 3,
        "sha256": "a" * 64,
    }
    assets = manifest_of(bundle)["assets"] | {"backing": old}
    edit_manifest(bundle, assets=assets, reviewed=True, futureField={"kept": [1, 2]})
    with_lyrics(bundle, LINE_TIMED)
    (bundle / "lyrics.json").write_text(WORD)
    done = {
        "assets": write_stems(bundle)
        | {"lyrics": describe(bundle, "lyrics.json", "application/json")},
        "capabilities": {"hasThreeStems": True, "hasTwoStems": False, "hasWordSync": True},
        "alignment": {"lines": 34, "aligned": 31, "shiftMs": -1400},
        "warnings": [],
    }
    assert merge(bundle, done) == manifest_of(bundle)
    manifest = manifest_of(bundle)
    assert manifest["assets"] == {"baseAudio": assets["baseAudio"]} | done["assets"]
    assert manifest["capabilities"] == {
        "hasThreeStems": True,
        "hasTwoStems": False,
        "hasWordSync": True,
        "hasPitchMap": False,
        "hasVideo": False,
        "videoHasBurnedLyrics": False,
    }
    assert manifest["alignment"] == done["alignment"]
    assert "warnings" not in manifest
    assert "reviewed" not in manifest  # cleared by the new lyrics
    assert manifest["futureField"] == {"kept": [1, 2]}
    assert manifest["lyricOffsetMs"] == 0

    two = {
        "assets": {role: done["assets"][role] for role in ("instrumental", "lead")},
        "capabilities": {"hasThreeStems": False, "hasTwoStems": True},
        "warnings": [TWO_STEMS],
    }
    merge(bundle, two)  # over three intact stems: they stay
    manifest = manifest_of(bundle)
    assert manifest["assets"] == {"baseAudio": assets["baseAudio"]} | done["assets"]
    assert manifest["capabilities"]["hasThreeStems"] is True
    assert manifest["capabilities"]["hasTwoStems"] is False
    assert manifest["warnings"] == [KEPT_STEMS]

    (bundle / "stems/lead.opus").write_text("all vocals")  # written over: two stems replace them
    merge(bundle, two)
    manifest = manifest_of(bundle)
    assert manifest["assets"].keys() == {"baseAudio", "instrumental", "lead", "lyrics"}
    assert manifest["capabilities"]["hasThreeStems"] is False
    assert manifest["capabilities"]["hasTwoStems"] is True
    assert manifest["warnings"] == [TWO_STEMS]
    assert manifest["futureField"] == {"kept": [1, 2]}


def test_merge_keeps_reviewed_lyrics(bundle: Path) -> None:
    with_lyrics(bundle, json.loads(WORD))
    edit_manifest(bundle, reviewed=True)
    lyrics = manifest_of(bundle)["assets"]["lyrics"]
    merge(bundle, {"assets": {"lyrics": lyrics}, "capabilities": {}, "warnings": []})
    assert manifest_of(bundle)["reviewed"] is True


# A run reuses the stems only with both it aligns against; either alone means a full split.
@pytest.mark.parametrize(
    ("roles", "kept"),
    [
        ((), False),
        (("instrumental",), False),
        (("lead",), False),
        (("instrumental", "backing"), False),
        (("instrumental", "lead"), True),
        (STEMS, True),
    ],
)
def test_kept_stems(bundle: Path, roles: tuple[str, ...], kept: bool) -> None:
    stems = write_stems(bundle, roles)
    edit_manifest(bundle, assets=manifest_of(bundle)["assets"] | stems)
    assert kept_stems(Bundle(bundle)) == (stems if kept else None)


def test_finds_only_folder_bundles(bundle: Path) -> None:
    library = bundle.parent
    for folder in ("Artist/b.KSONG", ".encore-trash/old.ksong", ".saving-1/new.ksong"):
        (library / folder).mkdir(parents=True)
    (library / "Artist/b.KSONG/inner.ksong").mkdir()  # inside a bundle: not searched
    (library / "Zip.ksong").write_bytes(b"PK")
    (library / "Loose.mp3").write_bytes(b"audio")
    (library / "linked.ksong").symlink_to(bundle)  # the same bundle, once
    assert find([library, bundle]) == (
        [(bundle, "a.ksong"), (library / "Artist/b.KSONG", "Artist/b.KSONG")],
        [f"Zip.ksong: {SKIPPED}"],
    )
    loose, zip_bundle = library / "Loose.mp3", library / "Zip.ksong"
    assert find([loose, zip_bundle, library / ".encore-trash"]) == (
        [(library / ".encore-trash/old.ksong", "old.ksong")],
        [f"{loose}: {SKIPPED}", f"{zip_bundle}: {SKIPPED}"],
    )


def test_runs_every_bundle_and_says_which_failed(
    bundle: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    library = bundle.parent
    (library / "b.ksong").mkdir()
    (library / "Zip.ksong").write_bytes(b"PK")
    calls = []

    def upgrade(path: Path, resync: bool) -> str:
        calls.append((path, resync))
        if path.name == "a.ksong":
            raise RuntimeError("Out of memory.")
        return "3 stems"

    monkeypatch.setattr("ai_separator.cli.upgrade", upgrade)
    assert run(capsys, "--resync", library) == (
        1,
        [f"Zip.ksong: {SKIPPED}", "a.ksong: failed: Out of memory.", "b.ksong: 3 stems"],
    )
    assert calls == [(bundle, True), (library / "b.ksong", True)]
    assert run(capsys, library / "b.ksong") == (0, [f"{library / 'b.ksong'}: 3 stems"])


def test_needs_a_bundle(
    bundle: Path,
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    monkeypatch.setattr("ai_separator.cli.upgrade", lambda *_: pytest.fail("ran"))
    (tmp_path / "empty").mkdir()
    (tmp_path / "Loose.mp3").write_bytes(b"audio")
    assert main([str(tmp_path / "empty")]) == 2
    out = capsys.readouterr()
    assert out.out == ""
    assert "found no .ksong folder bundle" in out.err
    assert run(capsys, tmp_path / "Loose.mp3") == (2, [f"{tmp_path / 'Loose.mp3'}: {SKIPPED}"])
    with pytest.raises(SystemExit, match="2"):
        main([str(bundle), str(tmp_path / "gone.ksong")])
    assert f"no such file or folder: {tmp_path / 'gone.ksong'}" in capsys.readouterr().err
