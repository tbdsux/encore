import io
import json
from pathlib import Path

import pytest

from ai_separator.cli import main

REQUEST = {"id": "job-1", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC", "bundlePath": "/library/a.ksong"}


@pytest.fixture
def models(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    directory = tmp_path / "models"
    monkeypatch.setenv("ENCORE_MODELS_DIR", str(directory))
    return directory


def run(capsys: pytest.CaptureFixture[str], tmp_path: Path) -> tuple[int, dict[str, object]]:
    request = tmp_path / "request.json"
    request.write_text(json.dumps(REQUEST))
    code = main([str(request)])
    return code, json.loads(capsys.readouterr().out)


def test_reports_no_models_installed(
    models: Path, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    code, job = run(capsys, tmp_path)
    assert code == 1
    assert job == {
        "id": "job-1",
        "type": "ai_upgrade",
        "status": "failed",
        "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
        "error": f"no models installed in {models}",
    }


def test_installed_models_are_not_run_yet(
    models: Path, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    (models / "bs_roformer").mkdir(parents=True)
    (models / "bs_roformer/model.ckpt").touch()
    code, job = run(capsys, tmp_path)
    assert code == 1
    assert job["error"] == "model inference is not implemented yet"


def test_rejects_invalid_request_from_stdin(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("sys.stdin", io.StringIO('{"id": "job-1"}'))
    assert main(["-"]) == 2
    out = capsys.readouterr()
    assert out.out == ""
    assert "invalid job request: songId" in out.err
