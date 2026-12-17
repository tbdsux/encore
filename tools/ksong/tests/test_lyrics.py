import json
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator

from ksong.lyrics import MS_PER_CHAR, clean_title, parse_lrc, parse_lyricsfile, split_artists

SCHEMA = Path(__file__).resolve().parents[3] / "packages/protocol/schemas/lyrics.schema.json"
LYRICS = Draft202012Validator(json.loads(SCHEMA.read_text()))

# All lyric text here is invented; stamps are synthetic.


def line(n: int, start: int, end: int, text: str, *tokens: tuple[str, int, int]) -> dict:
    out = {"id": f"l{n}", "startMs": start, "endMs": end, "singer": "A", "lane": 0, "text": text}
    if tokens:
        out["tokens"] = [{"text": t, "startMs": s, "endMs": e} for t, s, e in tokens]
    return out


def doc(granularity: str, *lines: dict) -> dict:
    return {"formatVersion": 1, "timingGranularity": granularity, "lines": list(lines)}


def test_parse_lrc() -> None:
    got = parse_lrc(
        "[ar:Toto]\n[ti:Africa]\n[00:01.5]Tin roofs hum\n"
        "[00:02.50][00:30.00]  humming   <00:04.50>pebbles\n[00:08.000]\n"
        "[00:10.00]Pip's tin kazoo\n[00:40.00]夜空\n",
        40500,
    )
    # A line ends after its estimated singing time (120 ms a character, CJK three) unless the
    # next stamp or the song's end comes first.
    assert got == doc(
        "line",
        line(1, 1500, 2500, "Tin roofs hum"),  # next stamp first
        # a word stamp; the last word gets its singing time
        line(2, 2500, 5340, "humming pebbles", ("humming ", 2500, 4500), ("pebbles", 4500, 5340)),
        line(3, 10000, 11800, "Pip's tin kazoo"),  # not held to 0:30
        # the second stamp moves the words along
        line(
            4,
            30000,
            32840,
            "humming pebbles",
            ("humming ", 30000, 32000),
            ("pebbles", 32000, 32840),
        ),
        line(5, 40000, 40500, "夜空"),  # 720 ms, the song ends first
    )
    LYRICS.validate(got)
    assert parse_lrc("plain words, no stamps", 0) is None
    assert parse_lrc("[00:01.00]last", 0)["lines"][0]["endMs"] == 1000 + 4 * MS_PER_CHAR


def test_parse_enhanced_lrc() -> None:
    got = parse_lrc(
        "[00:01.00]<00:01.00>Hel<00:01.30>lo <00:01.60>world<00:02.40>\n"
        "[00:03.00]Starts <00:03.50>late, <00:04.00>ends <00:04.20>open\n"
        "[00:06.00]<00:06.00>next",
        7000,
    )
    assert got == doc(
        "word",
        # syllables join; the bare last stamp ends the word
        line(1, 1000, 2400, "Hello world", ("Hel", 1000, 1300), ("lo ", 1300, 1600), ("world", 1600, 2400)),
        # text before the first stamp starts with the line
        line(2, 3000, 4680, "Starts late, ends open", ("Starts ", 3000, 3500), ("late, ", 3500, 4000),
             ("ends ", 4000, 4200), ("open", 4200, 4680)),
        line(3, 6000, 6480, "next", ("next", 6000, 6480)),
    )  # fmt: skip
    LYRICS.validate(got)


def test_parse_lyricsfile() -> None:
    got, language = parse_lyricsfile(
        """version: "1.0"
metadata:
  title: Glow
  artist: The Band
  duration_ms: 10000
  instrumental: false
  language: xx
lines:
  - text: "(Oh) la dee, da"
    start_ms: 1000
    end_ms: 3000
    singer: v1
    words:
      - {text: Oh, start_ms: 1000}
      - {text: la, start_ms: 1500}
      - {text: "dee,", start_ms: 2000}
      - {text: da, start_ms: 2500}
  - text: "loo-ba ba "
    start_ms: 4000
    end_ms: 6000
    words:
      - {text: "loo-", start_ms: 4000}
      - {text: "ba ", start_ms: 4500}
      - {text: ba, start_ms: 5000}
  - {text: "", start_ms: 6500, end_ms: 7000}
  - {text: no words here, start_ms: 7000, end_ms: 8000}
  - text: spelled other
    start_ms: 9000
    words:
      - {text: spelt, start_ms: 9000}
      - {text: differently, start_ms: 9400}
""",
        10000,
    )
    assert language == "xx"
    assert got == doc(
        "word",
        # the opening bracket rides with the first word
        line(1, 1000, 3000, "(Oh) la dee, da", ("(Oh) ", 1000, 1500), ("la ", 1500, 2000),
             ("dee, ", 2000, 2500), ("da", 2500, 3000)),
        # syllables join; spaces stay with the word before
        line(2, 4000, 6000, "loo-ba ba", ("loo-", 4000, 4500), ("ba ", 4500, 5000), ("ba", 5000, 6000)),
        line(3, 7000, 8000, "no words here", ("no words here", 7000, 8000)),
        # words that do not spell the line; no end: the song's
        line(4, 9000, 10000, "spelt differently", ("spelt ", 9000, 9400), ("differently", 9400, 10000)),
    )  # fmt: skip
    LYRICS.validate(got)
    with pytest.raises(ValueError, match="lyricsfile"):
        parse_lyricsfile("lines: [", 0)
    assert parse_lyricsfile("metadata: {language: xx, instrumental: true}\n", 0) == (None, "xx")


@pytest.mark.parametrize(
    ("title", "want"),
    [
        ("Toto - Africa (Official HD Video)", "Toto - Africa"),
        ("a-ha - Take On Me [Official Video] | 4K", "a-ha - Take On Me"),
        ("YOASOBI「アイドル」 Official Music Video", "YOASOBI「アイドル」 Official Music Video"),
        ("Queen – Bohemian Rhapsody (Remastered 2011)", "Queen – Bohemian Rhapsody"),  # noqa: RUF001
    ],
)
def test_clean_title(title: str, want: str) -> None:
    assert clean_title(title) == want


@pytest.mark.parametrize(
    ("credit", "want"),
    [
        ("Solo", ["Solo"]),
        (" Solo ", ["Solo"]),
        ("Main Act feat. Guest", ["Main Act", "Guest"]),
        ("Main Act FEAT Guest", ["Main Act", "Guest"]),
        ("Main Act ft. Guest & Two", ["Main Act", "Guest", "Two"]),
        ("Main Act Featuring Guest", ["Main Act", "Guest"]),
        ("Main Act (feat. Guest)", ["Main Act", "Guest"]),
        ("Main Act, Guest", ["Main Act", "Guest"]),
        ("Main Act x Guest", ["Main Act", "Guest"]),
        ("Main Act X Guest", ["Main Act", "Guest"]),
        ("Main Act with Guest", ["Main Act", "Guest"]),
        ("Daft Duo", ["Daft Duo"]),  # "ft" inside a word
        ("Bill Withers", ["Bill Withers"]),
        ("Malcolm X", ["Malcolm X"]),  # "x" between artists only
        ("", [""]),
    ],
)
def test_split_artists(credit: str, want: list[str]) -> None:
    assert split_artists(credit) == want
