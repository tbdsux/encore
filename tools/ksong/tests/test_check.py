import json
from pathlib import Path
from types import SimpleNamespace

import pytest

from ksong.check import MODELS, MODULES
from ksong.cli import main

YT_DLP = SimpleNamespace(__version__="2026.12.12")  # what every fake import returns


@pytest.fixture
def models(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """A full models folder, a torch on MPS and modules that all import: fakes, no torch."""
    models = tmp_path / "models"
    models.mkdir()
    for name in MODELS:
        (models / name).touch()
    monkeypatch.setenv("ENCORE_MODELS_DIR", str(models))
    monkeypatch.setattr("ksong.check.import_module", lambda _: YT_DLP)
    monkeypatch.setattr("ksong.check.torch_device", lambda: "mps")
    return models


def run(capsys: pytest.CaptureFixture[str], *args: str) -> tuple[int, dict]:
    code = main(["check", *args])
    out = capsys.readouterr().out
    assert out.count("\n") == 1  # one JSON line, whatever the probes print
    return code, json.loads(out)


def fake_ffmpeg(tmp_path: Path, monkeypatch: pytest.MonkeyPatch, encoders: str) -> None:
    tools = tmp_path / "bin"
    tools.mkdir()
    (tools / "ffmpeg").write_text(f"#!/bin/sh\necho '{encoders}'\n")
    (tools / "ffmpeg").chmod(0o755)
    monkeypatch.setenv("PATH", str(tools))


def test_ok(models: Path, capsys: pytest.CaptureFixture[str]) -> None:
    assert run(capsys) == (
        0,
        {"ok": True, "device": "mps", "modelsMissing": False, "ytDlp": "2026.12.12"},
    )


@pytest.mark.parametrize("module", MODULES)
def test_fails_when_a_module_does_not_import(
    models: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], module: str
) -> None:
    def import_module(name: str) -> SimpleNamespace:
        if name.partition(".")[0] == module.partition(".")[0]:
            raise ImportError(f"No module named '{module}'")
        return YT_DLP

    monkeypatch.setattr("ksong.check.import_module", import_module)
    code, report = run(capsys)
    assert code == 1
    assert report == {
        "ok": False,
        "device": "cpu",
        "modelsMissing": False,
        "ytDlp": None if module == "yt_dlp" else "2026.12.12",
        "error": f"ksong cannot load {module.partition('.')[0]}: No module named '{module}'.",
    }


@pytest.mark.parametrize(
    ("encoders", "error"),
    [
        (None, "ffmpeg is not installed"),
        (" A....D aac  AAC (Advanced Audio Coding)", "This ffmpeg cannot write Opus"),
    ],
    ids=["no-ffmpeg", "no-libopus"],
)
def test_fails_without_ffmpeg_and_libopus(
    models: Path,
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    encoders: str | None,
    error: str,
) -> None:
    if encoders is None:
        monkeypatch.setenv("PATH", str(tmp_path))
    else:
        fake_ffmpeg(tmp_path, monkeypatch, encoders)
    code, report = run(capsys)
    assert code == 1
    assert report["ok"] is False
    assert report["error"].startswith(error)


def test_reports_missing_models_without_failing(
    models: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    (models / MODELS[-1]).unlink()
    monkeypatch.setattr("ksong.check.download", lambda _: pytest.fail("downloaded"))
    assert run(capsys) == (
        0,
        {"ok": True, "device": "mps", "modelsMissing": True, "ytDlp": "2026.12.12"},
    )


def test_downloads_missing_models(
    models: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    for name in MODELS:
        (models / name).unlink()
    calls = []

    def download(to: Path) -> None:
        calls.append(to)
        print("progress")  # a library printing to stdout must not break the JSON line
        for name in MODELS:
            (to / name).touch()

    monkeypatch.setattr("ksong.check.download", download)
    assert run(capsys, "--download") == (
        0,
        {"ok": True, "device": "mps", "modelsMissing": False, "ytDlp": "2026.12.12"},
    )
    assert calls == [models]


def test_fails_when_the_download_fails(
    models: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    (models / MODELS[0]).unlink()

    def download(_: Path) -> None:
        raise RuntimeError("response code: 503")

    monkeypatch.setattr("ksong.check.download", download)
    assert run(capsys, "--download") == (
        1,
        {
            "ok": False,
            "device": "mps",
            "modelsMissing": True,
            "ytDlp": "2026.12.12",
            "error": "Could not download the AI models: response code: 503.",
        },
    )


def test_needs_a_command(capsys: pytest.CaptureFixture[str]) -> None:
    with pytest.raises(SystemExit, match="2"):
        main([])
    assert "the following arguments are required: COMMAND" in capsys.readouterr().err
    with pytest.raises(SystemExit, match="2"):
        main(["separate"])
    assert "the following arguments are required: PATH" in capsys.readouterr().err
