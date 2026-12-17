"""Which YouTube uploads are the original recording of a song, best first, and the text folding
that compares song names, as Encore's catalog did it."""

import hashlib
import re
from collections.abc import Iterable

from ksong.lyrics import clean_title, split_artists
from ksong.youtube import Upload

MAX_GAP_MS = 2000  # how far an upload's length may be from the synced lyrics' before they drift
# A penalty above every bonus, for an upload crediting a guest the song does not: another version
# of the song, fetched only when there is no other.
UNCREDITED = 10
# Words in an upload's title that mark another recording than the original one. "medley" is not
# one: it would reject every upload of Bill Medley's songs.
REJECTED = (
    "karaoke", "instrumental", "cover", "live", "remix", "sped up", "slowed", "nightcore", "8d",
    "reverb", "acoustic", "piano version", "extended", "8-bit", "originally performed",
    "in the style of", "made famous", "tribute", "re-recorded", "rerecorded", "re-record",
    "soundalike", "taylor's version", "session", "sessions", "performs", "performed by",
    "alternative version", "alternate version", "behind the scenes", "sneak peek",
    "top of the pops", "toppop", "432hz", "432 hz", "reverse", "mashup",
)  # fmt: skip
# What LRCLIB adds after some song names ("Song - Remastered 2011", "Song feat. X"), which
# uploads of the song need not have. Dashes are a hyphen, an en dash or an em dash.
TITLE_EXTRA = re.compile(
    r"\s+(?:[-\u2013\u2014]|feat\.?|ft\.?|featuring)\s.*$", re.ASCII | re.IGNORECASE
)
# The artists an upload's title adds as guests: "(with X)", "feat. X", "ft. X".
GUESTS = re.compile(
    r"[(\[]with\s+([^)\]]+)|\b(?:feat\.?|ft\.?|featuring)\s+([^()\[\]|]+)",
    re.ASCII | re.IGNORECASE,
)
CREDIT_END = re.compile(
    r"\s[-\u2013\u2014]\s|:", re.ASCII
)  # ends the artists before the song: "A - Song"
# The plain letter of each lower-case Latin-1 letter from U+00E0 on, as NFKD minus its marks
# spells it; "-" marks those with none (æ, ð, ø, þ, and the ÷ sign).
LATIN1 = "aaaaaa-ceeeeiiii-nooooo--uuuuy-y"


def fold(c: str) -> str:
    """A character lower-cased, a Latin-1 letter without its accent (É: e).
    shortcut: Latin-1 accents only (other letters fall to slug's hash), as Encore's core did."""
    c = c.lower()[:1]  # "İ" lower-cases to two characters; Go's ToLower keeps the first
    if 0xE0 <= ord(c) <= 0xFF and LATIN1[ord(c) - 0xE0] != "-":
        return LATIN1[ord(c) - 0xE0]
    return c


def alnum(c: str) -> bool:
    return c.isalpha() or c.isdecimal()


def words(s: str) -> str:
    """`s` folded into its words, each between spaces (" don t stop "), so `in` on two of them
    matches whole words only. A run of single letters is one word, as "Y.M.C.A." is "YMCA"."""
    found = "".join(c if alnum(c) else " " for c in map(fold, s)).split()
    joined: list[str] = []
    single = False  # the last word is a single letter
    for w in found:
        one = len(w) == 1 and w.isalpha()
        if one and single:
            joined[-1] += w
        else:
            joined.append(w)
            single = one
    return f" {' '.join(joined)} "


def compact(s: str) -> str:
    """`s` folded to its letters and digits ("Guns N' Roses": gunsnroses), to compare names that
    channels spell without spaces."""
    return "".join(c for c in map(fold, s) if alnum(c))


def slug(artist: str, title: str) -> str:
    """A song's id: artist and title lower-cased, accents dropped and every run of other
    characters made one "-". Names it cannot spell in ASCII get a short hash too, so they stay
    apart."""
    out: list[str] = []
    lost = gap = False
    for c in map(fold, f"{artist} {title}"):
        if c in "'\u2019":  # don't: dont, and with a typographic apostrophe
            continue
        if "a" <= c <= "z" or "0" <= c <= "9":
            if gap and out:
                out.append("-")
            out.append(c)
            gap = False
        else:
            lost = lost or alnum(c)
            gap = True
    if lost:
        out += ["-"] if out else []
        out.append(hashlib.sha256(f"{artist}\x00{title}".encode()).hexdigest()[:6])
    return "".join(out)


def altered(upload: str, title: str) -> bool:
    """Whether an upload's title marks another recording than the song's: it has a rejected word
    the song's own title lacks."""
    upload, song = words(upload), words(title)
    return any((w := words(r)) in upload and w not in song for r in REJECTED)


def credits(upload: str) -> list[str]:
    """The artists an upload's title names before its song ("A & B - Song"), none when it has no
    such part."""
    if at := CREDIT_END.search(upload):
        return split_artists(upload[: at.start()])
    return []


def rank_uploads(
    uploads: Iterable[Upload], title: str, artist: str, duration_ms: int
) -> list[Upload]:
    """The uploads of a song's original recording among search results, best first. Each must have
    every word of the song's title, be by a credited artist (on their channel, or named first in
    its title with no other artist), be as long as the synced lyrics (±2 s), and not be a karaoke,
    cover, live or otherwise altered version. Official channels come first, then the closest in
    length; those adding a guest the song does not credit come last."""
    name = clean_title(title) or title
    song = words(title)
    need = words(TITLE_EXTRA.sub("", name) or name).split()
    names = split_artists(artist)  # "Kenny Rogers & Dolly Parton" has two channels

    def credited(a: str) -> bool:
        """Whether an artist an upload names is one the song credits (or part of its title):
        "Kenny Rogers and Dolly Parton" holds both of them."""
        c = compact(a)
        return (
            not c
            or words(a) in song
            or any((n := compact(x)) and (n in c or c in n) for x in names)
        )

    found = []
    for u in uploads:
        gap = abs(u.duration_ms - duration_ms)
        upload = words(u.title)
        if gap > MAX_GAP_MS or altered(u.title, title) or any(f" {w} " not in upload for w in need):
            continue
        score, channel = 0, u.channel
        if channel.endswith(" - Topic"):
            score, channel = score + 4, channel.removesuffix(" - Topic")
        if channel.endswith("VEVO"):
            score, channel = score + 1, channel.removesuffix("VEVO")
        if any((n := compact(x)) and n in compact(channel) for x in names):
            score += 2
        elif not any(upload.startswith(words(x)) for x in names) or not all(
            map(credited, credits(u.title))
        ):
            continue  # another artist's song of that name, a cover, or another duet of it
        if song in upload:
            score += 1
        for m in GUESTS.finditer(u.title):
            if not all(map(credited, split_artists((m[1] or "") + (m[2] or "")))):
                score -= UNCREDITED
                break
        found.append((score, gap, u))
    found.sort(key=lambda f: (-f[0], f[1]))
    return [u for _, _, u in found]
