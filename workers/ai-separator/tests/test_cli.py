import hashlib
import io
import json
import re
import subprocess
import sys
from pathlib import Path
from types import ModuleType

import numpy as np
import pytest

from ai_separator.cli import main
from ai_separator.separate import KARAOKE_MODEL, VOCALS_MODEL, decode, ffmpeg

SONG_ID = "01JF8Z5Q4N2V7XK3M9T6R8W0YC"
MANIFEST = Path(__file__).resolve().parents[3] / "packages/protocol/schemas/manifest.schema.json"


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


def write_manifest(bundle: Path, base_audio: str) -> None:
    manifest = {"assets": {"baseAudio": {"path": base_audio}}}
    (bundle / "manifest.json").write_text(json.dumps(manifest))


def run(bundle: Path, capsys: pytest.CaptureFixture[str]) -> tuple[int, dict]:
    request = bundle.parent / "request.json"
    request.write_text(json.dumps({"id": "job-1", "songId": SONG_ID, "bundlePath": str(bundle)}))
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


def test_rejects_invalid_request_from_stdin(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("sys.stdin", io.StringIO('{"id": "job-1"}'))
    assert main(["-"]) == 2
    out = capsys.readouterr()
    assert out.out == ""
    assert "invalid job request: songId" in out.err
