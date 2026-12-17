"""Lyrics documents (lyrics.schema.json) from LRC and LRCLIB's lyricsfiles, and the name helpers
that tell songs apart: CleanTitle and SplitArtists, as Encore's core had them.

A document is a dict in the schema's shape, keys in the order Encore wrote them: lines are
`{"id", "startMs", "endMs", "singer", "lane", "text", "tokens"?}`, tokens `{"text", "startMs",
"endMs"}`.
"""

import re
from typing import Any

import yaml

# Go's RE2 reads \d, \s and \b as ASCII; re.ASCII keeps these ports matching the same text.
TIME_TAG = re.compile(r"^\[(\d+):(\d{1,2})(?:[.:](\d{1,3}))?\]", re.ASCII)
WORD_TAG = re.compile(r"<(\d+):(\d{1,2})(?:[.:](\d{1,3}))?>", re.ASCII)
MS_PER_CHAR = 120  # lines sung back to back run about 95 to 120 ms per character
BRACKETED = re.compile(r"\([^)]*\)|\[[^\]]*\]|【[^】]*】")
AFTER_BAR = re.compile(r"\s*[|\uff5c].*$", re.ASCII)  # a bar, or its full-width form
# What joins the artists of a credit, as whole words.
ARTIST_JOINS = re.compile(
    r"\s*[,&]\s*|\s+[(\[]?(?:feat\.?|ft\.?|featuring|with|x)\s+", re.ASCII | re.IGNORECASE
)

type Lyrics = dict[str, Any]
type Token = dict[str, Any]


def stamp_ms(minutes: str, seconds: str, frac: str | None) -> int:
    return (int(minutes) * 60 + int(seconds)) * 1000 + int(((frac or "") + "00")[:3])


def sing_ms(text: str) -> int:
    """How long a line takes to sing, estimated: a CJK character is a syllable, so counts three."""
    return sum(3 if ord(c) >= 0x2E80 else 1 for c in text) * MS_PER_CHAR


def timed_line(n: int, start: int, end: int, text: str, tokens: list[Token]) -> dict[str, Any]:
    line = {"id": f"l{n + 1}", "startMs": start, "endMs": end, "singer": "A", "lane": 0}
    line["text"] = text
    if tokens:
        line["tokens"] = tokens
    return line


def parse_lrc(text: str, duration_ms: int) -> Lyrics | None:
    """Reads LRC (`[mm:ss.xx]text`, several stamps per line allowed) and enhanced LRC's word
    stamps (`<mm:ss.xx>word`) into tokens. Plain LRC stamps only line starts, so a line ends after
    its estimated singing time, or at the next stamp if that comes first: the gap to the next stamp
    often holds an instrumental break. Empty stamped lines only end the one before. None when the
    text has no timed lines."""
    stamped: list[tuple[int, str, list[Token]]] = []
    for raw in text.split("\n"):
        rest = raw.strip()
        times = []
        while m := TIME_TAG.match(rest):
            times.append(stamp_ms(*m.groups()))
            rest = rest[m.end() :]
        if not times:
            continue
        tokens = word_tokens(rest, times[0])
        line = " ".join(WORD_TAG.sub("", rest).split())
        for ms in times:  # a repeated line's word stamps belong to its first stamp: move them along
            shift = ms - times[0]
            moved = [
                t | {"startMs": t["startMs"] + shift, "endMs": t["endMs"] + shift} for t in tokens
            ]
            stamped.append((ms, line, moved))
    stamped.sort(key=lambda s: s[0])

    lines = []
    words = True
    for i, (ms, sung, tokens) in enumerate(stamped):
        if not sung:
            continue
        start, end = ms, ms + sing_ms(sung)
        if tokens:
            start, end = min(start, tokens[0]["startMs"]), tokens[-1]["endMs"]
        if i + 1 < len(stamped):
            end = min(end, stamped[i + 1][0])
        elif duration_ms > start:
            end = min(end, duration_ms)
        end = max(end, start)
        for t in tokens:
            t["endMs"] = max(min(t["endMs"], end), t["startMs"])
        words = words and bool(tokens)
        lines.append(timed_line(len(lines), start, end, sung, tokens))
    if not lines:
        return None
    return {"formatVersion": 1, "timingGranularity": "word" if words else "line", "lines": lines}


def word_tokens(rest: str, line_ms: int) -> list[Token]:
    """Splits a line with enhanced LRC word stamps into tokens. Each stamp starts a word; a stamp
    with nothing after it ends the last one, which otherwise gets its estimated singing time. Text
    before the first stamp starts at the line's stamp. Spaces stay with the word before."""
    stamps = list(WORD_TAG.finditer(rest))
    if not stamps:
        return []
    parts = [(line_ms, rest[: stamps[0].start()])]
    for i, m in enumerate(stamps):
        end = stamps[i + 1].start() if i + 1 < len(stamps) else len(rest)
        parts.append((stamp_ms(m[1], m[2], m[3]), rest[m.end() : end]))
    tokens: list[Token] = []
    for i, (ms, text) in enumerate(parts):
        word = " ".join(text.split())
        if tokens and text != text.lstrip(" \t") and not tokens[-1]["text"].endswith(" "):
            tokens[-1]["text"] += " "
        if not word:
            continue
        if text != text.rstrip(" \t"):
            word += " "
        end = parts[i + 1][0] if i + 1 < len(parts) else ms + sing_ms(word)
        tokens.append({"text": word, "startMs": ms, "endMs": end})
    if tokens:
        tokens[-1]["text"] = tokens[-1]["text"].rstrip(" ")
    return tokens


def parse_lyricsfile(doc: str, duration_ms: int) -> tuple[Lyrics | None, str]:
    """An LRCLIB lyricsfile (YAML) as word-timed lyrics, and its language. A word ends where the
    next one starts, the last where its line ends; a line without words is one word. The lyrics are
    None when the document has no sung lines; a broken document is a ValueError."""
    try:
        return _lyricsfile(yaml.safe_load(doc) or {}, duration_ms)
    except (yaml.YAMLError, AttributeError, KeyError, TypeError, ValueError) as err:
        raise ValueError(f"lyricsfile: {err}") from err


def _lyricsfile(f: dict[str, Any], duration_ms: int) -> tuple[Lyrics | None, str]:
    language = str((f.get("metadata") or {}).get("language") or "")
    raw = f.get("lines") or []
    lines = []
    for i, line in enumerate(raw):
        text = str(line.get("text") or "").strip()
        if not text:
            continue
        start, end = int(line.get("start_ms") or 0), int(line.get("end_ms") or 0)
        if end <= start:  # no end: the next line's start, else the song's
            end = int(raw[i + 1].get("start_ms") or 0) if i + 1 < len(raw) else duration_ms
            end = max(end, start)
        words = [w for w in line.get("words") or [] if str(w.get("text") or "").strip()]
        # A word runs from where it starts in the line to where the next one does, so tokens keep
        # their trailing space and punctuation, as the aligner's do, and join back into the line.
        cuts, at = [], 0
        for w in words:
            word = str(w["text"]).strip()
            n = text.find(word, at)
            if n < 0:
                break
            cuts.append(n)
            at = n + len(word)
        if len(cuts) < len(words):
            # The words do not spell the line: split at whitespace, and show the line they spell.
            cuts, text = [], ""
            for w in words:
                cuts.append(len(text))
                text += str(w["text"]).strip() + " "
            text = text.strip()
        tokens = []
        for j, w in enumerate(words):
            begin = 0 if j == 0 else cuts[j]  # the first word takes what comes before it, as "("
            stop, word_end = len(text), end
            if j + 1 < len(words):
                stop, word_end = cuts[j + 1], int(words[j + 1].get("start_ms") or 0)
            word_start = int(w.get("start_ms") or 0)
            tokens.append(
                {
                    "text": text[begin:stop],
                    "startMs": word_start,
                    "endMs": max(word_end, word_start),
                }
            )
        if not tokens:
            tokens = [{"text": text, "startMs": start, "endMs": end}]
        lines.append(timed_line(len(lines), start, end, text, tokens))
    if not lines:
        return None, language
    return {"formatVersion": 1, "timingGranularity": "word", "lines": lines}, language


def clean_title(title: str) -> str:
    """A title without what video titles add around a song name ("(Official Video)", "[Lyrics]",
    "| Remastered")."""
    return " ".join(AFTER_BAR.sub("", BRACKETED.sub(" ", title)).split())


def split_artists(artist: str) -> list[str]:
    """A credit such as "A feat. B" split into its artists, primary first; one artist comes back
    whole."""
    artists = [a.strip(" ()[]") for a in ARTIST_JOINS.split(artist)]
    return [a for a in artists if a] or [artist.strip()]
