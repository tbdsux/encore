import json
from pathlib import Path

import pytest

from ai_separator.bundle import Bundle


def bundle_with(tmp_path: Path, manifest: object) -> Bundle:
    path = tmp_path / "a.ksong"
    path.mkdir()
    (path / "manifest.json").write_text(json.dumps(manifest))
    return Bundle(path)


def test_reads_asset_paths(tmp_path: Path) -> None:
    bundle = bundle_with(tmp_path, {"assets": {"baseAudio": {"path": "audio/a.opus"}}})
    assert bundle.asset("baseAudio") == "audio/a.opus"
    assert bundle.asset("lyrics") is None
    assert bundle.base_audio() == tmp_path / "a.ksong/audio/a.opus"


def test_rejects_a_manifest_that_is_not_an_object(tmp_path: Path) -> None:
    with pytest.raises(TypeError, match=r"manifest\.json is not an object"):
        bundle_with(tmp_path, []).asset("lyrics")


@pytest.mark.parametrize(
    ("manifest", "error"),
    [
        ({}, "manifest.json has no assets.baseAudio.path"),
        ({"assets": []}, "manifest.json has no assets.baseAudio.path"),
        ({"assets": {"baseAudio": {}}}, "manifest.json has no assets.baseAudio.path"),
        ({"assets": {"baseAudio": {"path": 42}}}, "manifest.json has no assets.baseAudio.path"),
        ({"assets": {}}, "manifest.json has no assets.baseAudio.path"),
        ({"assets": {"baseAudio": {"path": "../b.opus"}}}, "baseAudio is outside the bundle"),
        ({"assets": {"baseAudio": {"path": "/etc/passwd"}}}, "baseAudio is outside the bundle"),
    ],
)
def test_rejects_a_bad_base_audio(tmp_path: Path, manifest: object, error: str) -> None:
    with pytest.raises(ValueError, match=error):
        bundle_with(tmp_path, manifest).base_audio()


def test_rejects_a_link_out_of_the_bundle(tmp_path: Path) -> None:
    bundle = bundle_with(tmp_path, {"assets": {"lead": {"path": "lead.opus"}}})
    (tmp_path / "elsewhere.opus").touch()
    (bundle.path / "lead.opus").symlink_to(tmp_path / "elsewhere.opus")
    with pytest.raises(ValueError, match="lead is outside the bundle"):
        bundle.asset("lead")
