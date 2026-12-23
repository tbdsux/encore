import json
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator

from ksong.lyrics import parse_lrc
from ksong.save import NewSong, safe_name, save_bundle, song_id
from ksong.separate import ffmpeg

PROTOCOL = Path(__file__).resolve().parents[3] / "packages/protocol/schemas"
MANIFEST = Draft202012Validator(json.loads((PROTOCOL / "manifest.schema.json").read_text()))
LYRICS = Draft202012Validator(json.loads((PROTOCOL / "lyrics.schema.json").read_text()))
URL = "https://www.youtube.com/watch?v=FTQbiNvZqaY"


def song(audio: Path, **fields: object) -> NewSong:
    return NewSong(
        **{
            "title": "Africa",
            "artist": "Toto",
            "duration_ms": 295000,
            "source": URL,
            "audio": audio,
            "lyrics": parse_lrc("[00:01.00]zib zab zorble", 295000),
            "lyrics_source": ("lrclib", "4242"),
            "duet": True,
            "album": "Toto IV",
            "year": 1982,
            "genres": ["Rock"],
        }
        | fields
    )


def manifest_of(bundle: Path) -> dict:
    """The bundle's manifest, which must be valid (manifest.schema.json), as its lyrics."""
    manifest = json.loads((bundle / "manifest.json").read_text())
    MANIFEST.validate(manifest)
    if "lyrics" in manifest["assets"]:
        LYRICS.validate(json.loads((bundle / manifest["assets"]["lyrics"]["path"]).read_text()))
    return manifest


def test_saves_a_bundle(tmp_path: Path) -> None:
    folder, audio = tmp_path / "library", tmp_path / "FTQbiNvZqaY.m4a"
    folder.mkdir()
    audio.write_bytes(b"m4a audio")
    cover = tmp_path / "FTQbiNvZqaY.webp"
    cover.write_bytes(b"a picture")
    path = save_bundle(folder, "Toto - Africa: Live? [FTQbiNvZqaY]", song(audio, cover=cover))
    assert path == folder / "Toto - Africa Live [FTQbiNvZqaY].ksong"
    m = manifest_of(path)
    assert m["assets"]["baseAudio"] == {
        "path": "audio.m4a",
        "mimeType": "audio/mp4",
        "sizeBytes": 9,
        "sha256": "dee3d657f778e0de77572b0306daf54c6e5b8294f3e132011d78184cc22d184b",
    }
    assert m["assets"]["lyrics"]["path"] == "lyrics.json"
    assert (m["assets"]["cover"]["path"], m["assets"]["cover"]["mimeType"]) == (
        "cover.webp",
        "image/webp",
    )
    assert (path / "cover.webp").read_bytes() == b"a picture"
    assert (m["id"], m["title"], m["artist"], m["album"]) == (
        song_id(URL),
        "Africa",
        "Toto",
        "Toto IV",
    )
    assert (m["year"], m["decade"], m["genres"], m["durationMs"]) == (
        1982,
        "1980s",
        ["Rock"],
        295000,
    )
    assert m["duetMode"] == "duet"
    assert m["singers"][1] == {"id": "B", "label": "Singer B", "colorSlot": 1}
    assert m["source"]["type"] == "external_adapter"
    assert m["source"]["reference"] == URL
    assert m["source"]["lyrics"] == {"provider": "lrclib", "id": "4242"}
    assert m["capabilities"]["hasWordSync"] is False
    assert "lufsGainDb" not in m  # not audio ffmpeg reads: unmeasured
    assert m["lyricOffsetMs"] == 0
    # The line-timed source `ksong separate` aligns from, as saved.
    assert (path / "lyrics.line.json").read_bytes() == (path / "lyrics.json").read_bytes()
    assert json.loads((path / "lyrics.json").read_text())["lines"][0]["text"] == "zib zab zorble"
    assert (path.stat().st_mode & 0o777) == 0o755
    # A bundle at that path is kept as it is; nothing else is left in the folder.
    assert save_bundle(folder, "Toto - Africa: Live? [FTQbiNvZqaY]", song(audio)) == path
    assert [p.name for p in folder.iterdir()] == [path.name]


def test_measures_loudness_and_keeps_word_timing(tmp_path: Path) -> None:
    audio = tmp_path / "tone.wav"
    ffmpeg("-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", str(audio))
    words = parse_lrc("[00:00.10]<00:00.10>zib <00:00.40>zab", 1000)
    path = save_bundle(tmp_path, "Solo", song(audio, lyrics=words, duet=False, year=0, genres=[]))
    m = manifest_of(path)
    assert isinstance(m["lufsGainDb"], float)
    assert m["assets"]["baseAudio"]["mimeType"] == "audio/wav"
    assert m["capabilities"]["hasWordSync"] is True
    assert not (path / "lyrics.line.json").exists()  # word-timed lyrics are kept as they are
    assert (m["duetMode"], len(m["singers"])) == ("solo", 1)
    assert not {"year", "decade", "genres"} & m.keys()


def test_replaces_a_bundle_keeping_its_id(tmp_path: Path) -> None:
    audio = tmp_path / "a.m4a"
    audio.write_bytes(b"m4a audio")
    old = save_bundle(tmp_path, "Toto - Africa [AAAAAAAAAAA]", song(audio))
    (old / "stems").mkdir()
    new = save_bundle(
        tmp_path,
        "Toto - Africa [BBBBBBBBBBB]",
        song(audio, source="https://www.youtube.com/watch?v=BBBBBBBBBBB", id=song_id(URL)),
        replaces=old,
    )
    assert manifest_of(new)["id"] == song_id(URL)
    assert not old.exists()
    assert not (new / "stems").exists()
    trashed = list((tmp_path / ".encore-trash").iterdir())
    assert [p.name.startswith("Toto - Africa [AAAAAAAAAAA]-") for p in trashed] == [True]
    assert (trashed[0] / "stems").is_dir()  # moving it back restores it


def test_a_failed_save_leaves_nothing(tmp_path: Path) -> None:
    audio = tmp_path / "a.txt"
    audio.write_bytes(b"text")
    with pytest.raises(ValueError, match="not an audio file"):
        save_bundle(tmp_path, "Song", song(audio))
    gone = tmp_path / "gone.m4a"
    with pytest.raises(FileNotFoundError):
        save_bundle(tmp_path, "Song", song(gone))
    assert sorted(p.name for p in tmp_path.iterdir()) == ["a.txt"]  # no .saving-* left


@pytest.mark.parametrize(
    ("name", "want"),
    [
        ('Toto - Africa: Live? <"x"> / \\ | *', "Toto - Africa Live x"),
        ("  ...  ", "Song"),
        ("é" * 100, "é" * 60),  # 120 bytes
        ("a" + "é" * 100, "a" + "é" * 59),  # never half a character
    ],
)
def test_safe_name(name: str, want: str) -> None:
    assert safe_name(name) == want
