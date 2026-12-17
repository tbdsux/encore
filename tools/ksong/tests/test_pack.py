import json
from pathlib import Path

import pytest

from ksong import pack
from ksong.cli import main

SONG = '{"title": "Glass Rivers", "artist": "Invented Band", "genres": [], "duet": false}'


def packed(*songs: str) -> str:
    return '{"title": "Bad", "songs": [' + ",".join(songs) + "]}"


def test_curated_packs() -> None:
    found = pack.curated()
    assert [(p["id"], len(p["songs"])) for p in found] == [
        ("classics", 39),
        ("duets", 25),
        ("80s", 40),
        ("90s", 37),
        ("2000s", 38),
        ("2010s", 38),
    ]
    duets = pack.find("duets")
    assert duets["title"] == "Duets"
    assert all(s["duet"] for s in duets["songs"])


def test_reads_a_pack_file(tmp_path: Path) -> None:
    file = tmp_path / "mixed.json"
    file.write_text(
        '{"title": " Mixed ", "songs": ['
        '{"title": "Bohemian Rhapsody", "artist": "Queen", "year": 1999, "genres": ["Polka"], '
        '"duet": false},'
        '{"title": " Paper Moons ", "artist": "Invented Band", "genres": [], "duet": true}]}'
    )
    got = pack.find(str(file))
    assert (got["id"], got["title"], got["description"]) == ("mixed", "Mixed", "")
    assert [(s["title"], s["artist"], s.get("year"), s["duet"]) for s in got["songs"]] == [
        ("Bohemian Rhapsody", "Queen", 1999, False),
        ("Paper Moons", "Invented Band", None, True),
    ]
    # The file a curated pack is, as Encore's Export wrote them, reads back as it is.
    file.write_text(json.dumps(pack.find("80s")))
    assert pack.find(str(file)) == pack.find("80s")


@pytest.mark.parametrize(
    ("file", "why"),
    [
        ("not json", "not a pack"),
        ('{"title": "Bad", "songs": [], "x": 1}', 'unknown field "x"'),
        (packed(SONG) + packed(SONG), "more than one pack"),
        ('{"title": " ", "songs": [' + SONG + "]}", "1 to 60 characters"),
        ('{"title": "Bad", "songs": "many"}', '"songs" of the pack is not list'),
        (packed(), "no songs"),
        (packed(*[f'{{"title": "Song {i}", "artist": "A"}}' for i in range(1001)]), "at most 1000"),
        (packed(SONG, '{"title": "", "artist": "A", "genres": [], "duet": false}'), "Song 2"),
        (
            packed('{"title": "!!", "artist": "?", "genres": [], "duet": false}'),
            "a letter or a digit",
        ),
        (packed('{"title": "T", "artist": "A", "year": 1850}'), "year must be from 1900"),
        (packed('{"title": "T", "artist": "A", "year": true}'), '"year" of song 1 is not int'),
        (packed('{"title": "T", "artist": "A", "language": "EN"}'), "two-letter code"),
        (packed('{"title": "T", "artist": "A", "genres": [" "]}'), "up to 10 genres"),
        (packed('{"title": "T", "artist": "A", "genres": [1]}'), "not all text"),
        (packed('{"title": "' + "t" * 201 + '", "artist": "A"}'), "at most 200 characters"),
        (packed(SONG, SONG), "in the pack twice"),
    ],
)
def test_rejects_a_bad_pack(file: str, why: str) -> None:
    with pytest.raises(pack.BadPack, match=why.replace("(", r"\(")):
        pack.read(file)


def test_packs_command(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["packs"]) == 0
    assert capsys.readouterr().out.splitlines()[2] == "80s\t80s Hits\t40 songs"
    assert main(["packs", "duets"]) == 0
    assert "Kenny Rogers & Dolly Parton - Islands in the Stream (1983), duet" in (
        capsys.readouterr().out.splitlines()
    )
    for name in ("nope", str(tmp_path / "nope.json")):
        with pytest.raises(SystemExit, match="2"):
            main(["packs", name])
        assert "No pack is named" in capsys.readouterr().err
    (tmp_path / "bad.json").write_text(packed())
    with pytest.raises(SystemExit, match="2"):
        main(["packs", str(tmp_path / "bad.json")])
    assert "The pack has no songs." in capsys.readouterr().err
