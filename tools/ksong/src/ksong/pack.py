"""Song packs: the curated ones shipped in `ksong/packs/*.json` (package data), and pack files of the same shape,
as Encore's pack Export wrote them: a title and songs, each with a title and an artist and, if
known, a year, genres, a two-letter language code and whether it is a duet."""

import json
import re
from datetime import date
from importlib.resources import files
from pathlib import Path
from typing import Any

from ksong.rank import slug

MAX_SONGS = 1000  # the most songs a pack file may have
LANGUAGE = re.compile(r"[a-z]{2}")  # ISO 639-1
PACK_FIELDS = {"id": str, "title": str, "description": str, "songs": list}
SONG_FIELDS = {
    "title": str,
    "artist": str,
    "year": int,
    "genres": list,
    "language": str,
    "duet": bool,
}

type Pack = dict[str, Any]


class BadPack(ValueError):
    """Why a file cannot be read as a pack, in a sentence for the user."""


def curated() -> list[Pack]:
    """The curated packs, in file name order."""
    found = sorted(
        (f for f in files("ksong").joinpath("packs").iterdir() if f.name.endswith(".json")),
        key=lambda f: f.name,
    )
    return [read(f.read_text(encoding="utf-8")) for f in found]


def find(name: str) -> Pack:
    """The curated pack with this id (`80s`), or the pack file at this path."""
    for pack in curated():
        if pack["id"] == name:
            return pack
    path = Path(name)
    if not path.is_file():
        ids = ", ".join(p["id"] for p in curated())
        raise BadPack(f"No pack is named {name!r}, and no such file: the curated packs are {ids}.")
    try:
        return read(path.read_text(encoding="utf-8"))
    except UnicodeDecodeError as err:
        raise BadPack(f"This file is not a pack: {err}.") from err


def read(text: str) -> Pack:
    """A pack file, checked all or nothing as Encore's Import pack did, titles and artists trimmed:
    a file with anything wrong is a BadPack."""
    try:
        doc, end = json.JSONDecoder().raw_decode(text.lstrip())
    except json.JSONDecodeError as err:
        raise BadPack(f"This file is not a pack: {err}.") from err
    if text.lstrip()[end:].strip():
        raise BadPack("This file holds more than one pack.")
    typed(doc, PACK_FIELDS, "the pack")
    for i, song in enumerate(doc.get("songs") or []):
        typed(song, SONG_FIELDS, f"song {i + 1}")
        if not all(isinstance(g, str) for g in song.get("genres") or []):
            raise BadPack(f"This file is not a pack: the genres of song {i + 1} are not all text.")
    title, songs = (doc.get("title") or "").strip(), doc.get("songs") or []
    if not 0 < len(title) <= 60:
        raise BadPack("The pack's title must be 1 to 60 characters.")
    if not songs:
        raise BadPack("The pack has no songs.")
    if len(songs) > MAX_SONGS:
        raise BadPack(f"The pack has {len(songs)} songs; at most {MAX_SONGS} can be imported.")
    seen = set()
    for i, song in enumerate(songs):
        song["title"] = (song.get("title") or "").strip()
        song["artist"] = (song.get("artist") or "").strip()
        why = problem(song, date.today().year)
        if not why and slug(song["artist"], song["title"]) in seen:
            why = "it is in the pack twice"
        if why:
            raise BadPack(f'Song {i + 1} ("{song["title"]}" by "{song["artist"]}"): {why}.')
        seen.add(slug(song["artist"], song["title"]))
    return {
        "id": doc.get("id") or slug("", title) or "pack",
        "title": title,
        "description": doc.get("description") or "",
        "songs": songs,
    }


def typed(doc: object, fields: dict[str, type], what: str) -> None:
    """Checks that `doc` is an object with only these fields, each of its type or null."""
    if not isinstance(doc, dict):
        raise BadPack(f"This file is not a pack: {what} is not an object.")
    for key, value in doc.items():
        if key not in fields:
            raise BadPack(f'This file is not a pack: unknown field "{key}".')
        kind = fields[key]
        # bool is an int to isinstance: a year of true is no year.
        if value is not None and (
            not isinstance(value, kind) or (kind is int and isinstance(value, bool))
        ):
            raise BadPack(f'This file is not a pack: "{key}" of {what} is not {kind.__name__}.')


def problem(song: dict[str, Any], max_year: int) -> str:
    """What is wrong with a song of a pack, or "" when nothing is. Year, genres and language may
    be left out: songs added from LRCLIB have none."""
    title, artist, year = song["title"], song["artist"], song.get("year") or 0
    language, genres = song.get("language") or "", song.get("genres") or []
    if not title or not artist:
        return "it needs a title and an artist"
    if len(title) > 200 or len(artist) > 200:
        return "its title and artist must be at most 200 characters each"
    if not slug(artist, title):
        return "its title and artist need a letter or a digit"
    if year and not 1900 <= year <= max_year:
        return f"its year must be from 1900 to {max_year}"
    if language and not LANGUAGE.fullmatch(language):
        return 'its language must be a two-letter code in lower case, like "en"'
    if len(genres) > 10 or any(not g.strip() or len(g) > 40 for g in genres):
        return "it may have up to 10 genres, each a name of at most 40 characters"
    return ""
