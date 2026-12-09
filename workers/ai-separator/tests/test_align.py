import json
from pathlib import Path

import numpy as np
import pytest

from ai_separator import align
from ai_separator.align import BLANK, LABELS, RATE, STAR, backing, ctc_align, words
from ai_separator.separate import ffmpeg

KANA = {"君": "kimi", "が": "ga", "好": "su", "き": "ki", "キ": "ki", "ャ": "ya"}
SONG_MS = 10_000
# What the fake singer sings when, as (start ms, end ms, letters); None mumbles.
SUNG: list[tuple[int, int, str | None]] = [
    (700, 1100, "velko"),  # 300 ms before its stamp, as LRCLIB stamps run late
    (1100, 1400, "tamsu"),
    (1500, 2400, "drim"),
    (3100, 3500, "kimi"),
    (3500, 3700, "ga"),
    (3800, 4000, "su"),
    (4000, 4600, "ki"),
    (5500, 6500, None),
    (8700, 8900, "too"),  # 1.2 s after its stamp: too far to trust
    (8900, 9200, "late"),
]
LINES = [
    ("l1", 1000, 2900, "Velko tamsu drim"),
    ("l2", 3000, 5000, "君が好き、"),
    ("l3", 5500, 7000, "fen dorbish"),
    ("l4", 7500, 9000, "too late"),
    ("l5", 9500, 10_000, "♪"),  # no letters: not tried, so not counted
]


def romanize(text: str) -> str:
    return "".join(KANA.get(c, c) for c in text)


def letters(word: str) -> list[int]:
    return [LABELS.index(c) for c in word]


def fake_emissions(audio: np.ndarray) -> np.ndarray:
    """Stands in for MMS_FA. The fake lead stem is a ramp, so each sample tells its own time.

    Like any CTC model it is peaky: each letter spikes on one frame, as its share of the word
    starts, and the frames between are blank.
    """
    frames = (len(audio) - 400) // 320 + 1  # wav2vec2's frame count
    out = np.full((frames, len(LABELS)), np.log(0.01))
    out[:, BLANK] = np.log(0.99)
    rng = np.random.default_rng(len(audio))  # a mumble sounds different in every window
    for f in range(frames):
        ms = round(audio[f * 320] * 1000)
        for s, e, word in SUNG:
            if s <= ms < e and word is None:
                out[f] = rng.normal(size=len(LABELS)) * 3
                out[f] -= np.log(np.exp(out[f]).sum())
            elif s <= ms < e:
                share = (e - s) / len(word)
                k = int((ms - s) // share)
                if ms - (s + k * share) < 20:
                    out[f, LABELS.index(word[k])], out[f, BLANK] = np.log(0.9), np.log(0.01)
    out[:, STAR] = 0  # MMS_FA's star column, as torchaudio appends it
    return out


RAMP = np.arange(SONG_MS * RATE // 1000, dtype="<f4") / RATE


def wav(path: Path, samples: np.ndarray) -> Path:
    pcm = ["-f", "f32le", "-ar", str(RATE), "-ac", "1"]
    ffmpeg(*pcm, "-i", "-", "-c:a", "pcm_f32le", str(path), stdin=samples.tobytes())  # lossless
    return path


@pytest.fixture
def song(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> tuple[Path, Path]:
    monkeypatch.setattr(align, "load_model", lambda _: fake_emissions)
    monkeypatch.setattr(align, "romanizer", lambda: romanize)
    lead = wav(tmp_path / "lead.wav", RAMP)
    lyrics = tmp_path / "lyrics.json"
    lines = [
        {"id": i, "startMs": s, "endMs": e, "singer": "A", "lane": 0, "text": t}
        for i, s, e, t in LINES
    ]
    lyrics.write_text(json.dumps({"formatVersion": 1, "timingGranularity": "line", "lines": lines}))
    return lyrics, lead


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("Velko tamsu, drim", [("Velko ", "velko"), ("tamsu, ", "tamsu"), ("drim", "drim")]),
        ("drim 1999 you", [("drim 1999 ", "drim"), ("you", "you")]),  # no letters to align
        ("♪ (Ooh) yeah", [("♪ (Ooh) ", "ooh"), ("yeah", "yeah")]),
        (
            "君が好き、キャ",
            [("君", "kimi"), ("が", "ga"), ("好", "su"), ("き、", "ki"), ("キャ", "kiya")],
        ),
        ("I love 君 so", [("I ", "i"), ("love ", "love"), ("君 ", "kimi"), ("so", "so")]),
        ("♪", []),
    ],
)
def test_splits_words_and_cjk_characters(text: str, expected: list[tuple[str, str]]) -> None:
    assert words(text, romanize) == [(t, letters(w)) for t, w in expected]


@pytest.mark.parametrize(
    ("text", "expected"),
    [
        ("come home (come (back) home) again (now", [0, 0, 1, 1, 1, 0, 1]),
        ("come home ( again )", [0, 0, 1]),  # the spaced "(" rides with "home" but opens "again"
        ("君が好き\uff08好き\uff09", [0, 0, 0, 0, 1, 1]),  # full-width, riding with き
    ],
)
def test_marks_the_words_in_parentheses(text: str, expected: list[int]) -> None:
    assert backing(words(text, romanize)) == [bool(e) for e in expected]


def test_ctc_align_finds_each_letter() -> None:
    a, b = LABELS.index("a"), LABELS.index("b")
    log_probs = np.log(np.full((7, len(LABELS)), 0.01))
    for frame, label in enumerate([BLANK, a, a, BLANK, a, b, BLANK]):
        log_probs[frame, label] = np.log(0.9)
    # The repeated `a` needs the blank between them; the second `a` is a new letter.
    assert ctc_align(log_probs, [a, a, b]).tolist() == [-1, 0, 0, -1, 1, 2, -1]
    with pytest.raises(ValueError, match="too short"):
        ctc_align(log_probs[:2], [a, a, b])


# The lines that align in wide windows (l1 300 ms early, l2 100 ms and l4 1.2 s late) agree that
# the stamps run 100 ms early, so every stamp moves 100 ms later.
SHIFT = 100


@pytest.mark.parametrize("late", [0, 2500])  # as written, and timed to a master with a longer intro
def test_aligns_words_to_the_singing(song: tuple[Path, Path], tmp_path: Path, late: int) -> None:
    lyrics, lead = song
    doc = json.loads(lyrics.read_text())
    for line in doc["lines"]:
        line["startMs"] += late
        line["endMs"] += late
    lyrics.write_text(json.dumps(doc))
    expected = {"lines": 4, "aligned": 2, "shiftMs": SHIFT - late}
    assert align.align(lyrics, [lead], tmp_path) == expected
    doc = json.loads(lyrics.read_text())
    assert doc["timingGranularity"] == "word"
    assert [line["timing"] for line in doc["lines"]] == ["word", "word", "line", "line", "line"]
    l1, l2, l3, l4, l5 = doc["lines"]

    def timed(line: dict) -> list[tuple[str, int, int]]:
        return [(t["text"], t["startMs"], t["endMs"]) for t in line["tokens"]]

    # Each word starts on its first letter, ends after its last, and stays inside its singing.
    # A line starts at its moved stamp or its first word, whichever comes first, and ends with
    # its last.
    for line, stamp, expected in [
        (l1, 1000, [("Velko ", 700, 1100), ("tamsu ", 1100, 1400), ("drim", 1500, 2400)]),
        (
            l2,
            3000,
            [("君", 3100, 3500), ("が", 3500, 3700), ("好", 3800, 4000), ("き、", 4000, 4600)],
        ),
    ]:
        got = timed(line)
        assert [t for t, _, _ in got] == [t for t, _, _ in expected]
        for (_, start, end), (_, sung_start, sung_end) in zip(got, expected, strict=True):
            assert start == sung_start
            assert sung_start < end <= sung_end
        assert (line["startMs"], line["endMs"]) == (min(stamp + SHIFT, got[0][1]), got[-1][2])
    # Mumbled, and sung too far from its stamp: both keep their moved stamps and even sweep, as
    # does the ♪ line, which ends with the song.
    assert timed(l3) == [("fen dorbish", 5500 + SHIFT, 7000 + SHIFT)]
    assert timed(l4) == [("too late", 7500 + SHIFT, 9000 + SHIFT)]
    assert timed(l5) == [("♪", 9500 + SHIFT, SONG_MS)]
    assert not lyrics.with_name("lyrics.json.partial").exists()


def test_moves_the_stamps_by_the_nudge_first(
    song: tuple[Path, Path], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    # No whole-record move, as when too few lines agree: what the user nudges is all that moves.
    monkeypatch.setattr(align, "MIN_VOTES", 99)
    lyrics, lead = song
    source = json.loads(lyrics.read_text())
    for line in source["lines"]:  # timed to a longer intro, and nudged back by the user
        line["startMs"] += 2500
        line["endMs"] += 2500
    lyrics.write_text(json.dumps(source))
    out = tmp_path / "out.json"
    got = align.align(lyrics, [lead], tmp_path, offset_ms=-2500, out=out)
    assert got == {"lines": 4, "aligned": 2, "shiftMs": -2500}
    assert json.loads(lyrics.read_text()) == source  # the source stays as it was: core/ai moves it
    l3 = json.loads(out.read_text())["lines"][2]
    assert (l3["startMs"], l3["endMs"], l3["timing"]) == (5500, 7000, "line")


@pytest.mark.parametrize(
    ("setting", "value"),
    [
        ("MIN_VOTES", 4),  # only l1, l2 and l4 align in wide windows
        ("MAX_SCATTER_MS", 399),  # their offsets lie 400 ms from their median
    ],
)
def test_keeps_the_stamps_when_too_few_lines_agree(
    song: tuple[Path, Path],
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    setting: str,
    value: int,
) -> None:
    lyrics, lead = song
    monkeypatch.setattr(align, setting, value)
    assert align.align(lyrics, [lead], tmp_path) == {"lines": 4, "aligned": 2, "shiftMs": 0}
    l3 = json.loads(lyrics.read_text())["lines"][2]
    assert (l3["startMs"], l3["endMs"]) == (5500, 7000)


def test_aligns_the_last_line_sung_at_the_end_of_a_late_record(
    song: tuple[Path, Path], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    lyrics, lead = song
    sung = [s for s in SUNG if s[2] not in ("too", "late")] + [
        (7400, 7700, "too"),
        (7700, 8000, "late"),
    ]
    monkeypatch.setitem(globals(), "SUNG", sung)  # l4 on its stamp, and no ♪ line after it
    doc = json.loads(lyrics.read_text())
    doc["lines"] = doc["lines"][:4]
    for line in doc["lines"]:
        line["startMs"] += 2500  # l4's stamp is the song's end: the record's master runs longer
        line["endMs"] += 2500
    lyrics.write_text(json.dumps(doc))
    assert align.align(lyrics, [lead], tmp_path) == {"lines": 4, "aligned": 3, "shiftMs": -2600}
    l4 = json.loads(lyrics.read_text())["lines"][3]
    assert [(t["text"], t["startMs"]) for t in l4["tokens"]] == [("too ", 7400), ("late", 7700)]


def test_aligns_lines_the_backing_stem_sings(song: tuple[Path, Path], tmp_path: Path) -> None:
    lyrics, _ = song
    l2 = slice(3000 * RATE // 1000, 5000 * RATE // 1000)  # l2 is in the backing stem alone
    lead, backing_stem = RAMP.copy(), np.zeros_like(RAMP)
    lead[l2], backing_stem[l2] = 0, RAMP[l2]
    vocals = [wav(tmp_path / "gap.wav", lead), wav(tmp_path / "backing.wav", backing_stem)]
    before = lyrics.read_text()
    assert align.align(lyrics, vocals, tmp_path) == {"lines": 4, "aligned": 2, "shiftMs": SHIFT}
    lyrics.write_text(before)
    assert align.align(lyrics, vocals[:1], tmp_path) == {"lines": 4, "aligned": 1, "shiftMs": 0}


def test_falls_back_to_the_lead_stem_for_a_line_the_backing_drowns(
    song: tuple[Path, Path], tmp_path: Path
) -> None:
    lyrics, lead = song
    l1 = slice(500 * RATE // 1000, 2900 * RATE // 1000)
    noise = np.zeros_like(RAMP)
    noise[l1] = 5.0  # summed, l1's singing sounds like the mumble at 5.5-6.5 s
    vocals = [lead, wav(tmp_path / "loud.wav", noise)]
    assert align.align(lyrics, vocals, tmp_path) == {"lines": 4, "aligned": 2, "shiftMs": 0}
    l1_tokens = json.loads(lyrics.read_text())["lines"][0]["tokens"]
    assert [t["startMs"] for t in l1_tokens] == [700, 1100, 1500]


@pytest.mark.parametrize(
    ("text", "aligned"),
    [("hello there (again)", 2), ("(hello there again)", 2), ("hello there again", 1)],
)
def test_lets_a_backing_echo_run_into_the_next_line(
    song: tuple[Path, Path],
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    text: str,
    aligned: int,
) -> None:
    lyrics, lead = song
    sung = [(1000, 1400, "hello"), (1400, 1800, "there"), (2300, 2700, "again")]
    monkeypatch.setitem(globals(), "SUNG", [*sung, (3000, 3400, "come"), (3400, 3800, "home")])
    lines = [(1000, 2200, text), (2200, 4000, "come home")]  # "again" comes after l2's stamp
    doc = {
        "timingGranularity": "line",
        "lines": [
            {"id": f"l{i}", "startMs": s, "endMs": e, "singer": "A", "lane": 0, "text": t}
            for i, (s, e, t) in enumerate(lines, 1)
        ],
    }
    lyrics.write_text(json.dumps(doc))
    assert align.align(lyrics, [lead], tmp_path) == {"lines": 2, "aligned": aligned, "shiftMs": 0}


def test_leaves_a_line_past_the_audio_unaligned(song: tuple[Path, Path], tmp_path: Path) -> None:
    lyrics, lead = song
    doc = json.loads(lyrics.read_text())
    doc["lines"].append(
        {"id": "l6", "startMs": 10_500, "endMs": 11_000, "singer": "A", "lane": 0, "text": "drim"}
    )
    lyrics.write_text(json.dumps(doc))
    assert align.align(lyrics, [lead], tmp_path) == {"lines": 5, "aligned": 2, "shiftMs": 0}
    l6 = json.loads(lyrics.read_text())["lines"][5]
    assert l6["tokens"] == [{"text": "drim", "startMs": SONG_MS, "endMs": SONG_MS}]


@pytest.mark.parametrize("granularity", ["plain", "word"])
def test_leaves_untimed_and_word_timed_lyrics(
    song: tuple[Path, Path], tmp_path: Path, monkeypatch: pytest.MonkeyPatch, granularity: str
) -> None:
    lyrics, lead = song
    doc = json.loads(lyrics.read_text()) | {"timingGranularity": granularity}
    lyrics.write_text(json.dumps(doc))
    monkeypatch.setattr(align, "load_model", pytest.fail)  # never loads the model
    assert not align.align(lyrics, [lead], tmp_path)
    assert json.loads(lyrics.read_text()) == doc


def test_leaves_lyrics_when_no_line_aligns(
    song: tuple[Path, Path], tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    lyrics, lead = song
    before = lyrics.read_text()
    monkeypatch.setitem(globals(), "SUNG", [(0, SONG_MS, None)])  # mumbles the whole song
    assert not align.align(lyrics, [lead], tmp_path)
    assert lyrics.read_text() == before
