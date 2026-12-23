"""Saving a fetched song as a `.ksong` folder bundle, in the layout Encore's SaveBundle wrote.

A bundle is written under a hidden `.saving-*` name in the target folder and renamed once
complete, so Encore's scan (which skips hidden folders, and sweeps stale `.saving-*` ones) never
sees half a bundle.
"""

import hashlib
import json
import math
import re
import shutil
import subprocess
import tempfile
import time
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from ksong.lyrics import Lyrics
from ksong.separate import describe
from ksong.youtube import IMAGE_TYPES

AUDIO_TYPES = {
    ".mp3": "audio/mpeg",
    ".m4a": "audio/mp4",
    ".aac": "audio/aac",
    ".flac": "audio/flac",
    ".ogg": "audio/ogg",
    ".opus": "audio/ogg",
    ".wav": "audio/wav",
}
LINE_LYRICS = "lyrics.line.json"  # the line-timed source `ksong separate` aligns words from
TARGET_LUFS = -14  # the party loudness every song is normalized to (TARGET_LUFS in audio-web)
MAX_BOOST_DB = 10  # past it, a boost for a quiet song mostly raises the noise floor
INTEGRATED_LUFS = re.compile(r"I:\s+(-?[\d.]+) LUFS", re.ASCII)
UNSAFE_NAME = re.compile(r'[<>:"/\\|?*\x00-\x1f]+')  # what file systems refuse (Windows' list)
TRASH = ".encore-trash"  # Encore's own trash in a music folder: hidden, so its scan skips it


@dataclass
class NewSong:
    """A song to save: its facts, the audio to copy in and its lyrics."""

    title: str
    artist: str
    duration_ms: int
    source: str  # the upload's URL; the song's id derives from it, unless `id` is set
    audio: Path
    cover: Path | None = None
    lyrics: Lyrics | None = None
    lyrics_source: tuple[str, str] | None = None  # (provider, id), e.g. ("lrclib", "123")
    duet: bool = False
    album: str = ""
    year: int = 0
    genres: list[str] = field(default_factory=list)
    id: str = ""  # the id of the bundle it replaces, which it keeps


def save_bundle(folder: Path, name: str, song: NewSong, replaces: Path | None = None) -> Path:
    """Writes `song` into `folder` as the bundle folder `<name>.ksong` and returns its path; a
    bundle already at that path is kept as it is. With `replaces`, that bundle moves into the
    folder's `.encore-trash` right before the new one takes its place."""
    folder = folder.absolute()
    final = folder / f"{safe_name(name)}.ksong"
    if final.exists() and final != replaces:
        return final
    mime = AUDIO_TYPES.get(song.audio.suffix.lower())
    if mime is None:
        raise ValueError(f"{song.audio} is not an audio file")
    tmp = Path(tempfile.mkdtemp(prefix=".saving-", dir=folder))  # hidden: scans skip it
    try:
        tmp.chmod(0o755)  # readable like the rest of the music folder
        audio = "audio" + song.audio.suffix.lower()
        shutil.copyfile(song.audio, tmp / audio)
        manifest = {"schemaVersion": 1, "id": song.id or song_id(song.source)}
        manifest |= {"title": song.title, "artist": song.artist}
        if song.album:
            manifest["album"] = song.album
        if year := year_of(song.year):
            manifest |= {"year": year, "decade": f"{year // 10}0s"}
        if song.genres:
            manifest["genres"] = song.genres
        manifest["durationMs"] = song.duration_ms
        if (gain := loudness_gain_db(song.audio)) is not None:  # unmeasured plays unnormalized
            manifest["lufsGainDb"] = gain
        singers = [{"id": "A", "label": "Singer A", "colorSlot": 0}]
        if song.duet:
            singers.append({"id": "B", "label": "Singer B", "colorSlot": 1})
        caps = dict.fromkeys(
            ("hasThreeStems", "hasTwoStems", "hasWordSync", "hasPitchMap", "hasVideo"), False
        )
        caps["videoHasBurnedLyrics"] = False
        assets = {"baseAudio": describe(tmp, audio, mime)}
        if song.cover:
            assets["cover"] = copy_cover(song.cover, tmp)
        if song.lyrics is not None:
            doc = json.dumps(song.lyrics, ensure_ascii=False, separators=(",", ":")).encode()
            (tmp / "lyrics.json").write_bytes(doc)
            # `ksong separate` aligns from this copy, so rewriting lyrics.json never loses it.
            if song.lyrics["timingGranularity"] == "line":
                (tmp / LINE_LYRICS).write_bytes(doc)
            assets["lyrics"] = describe(tmp, "lyrics.json", "application/json")
            caps["hasWordSync"] = song.lyrics["timingGranularity"] == "word"
        source: dict[str, Any] = {"type": "external_adapter", "reference": song.source}
        if song.lyrics_source:
            source["lyrics"] = dict(zip(("provider", "id"), song.lyrics_source, strict=True))
        source["importedAt"] = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
        manifest |= {"lyricOffsetMs": 0, "duetMode": "duet" if song.duet else "solo"}
        manifest |= {"singers": singers, "capabilities": caps, "assets": assets, "source": source}
        (tmp / "manifest.json").write_text(json.dumps(manifest, indent=2, ensure_ascii=False))
        trashed = trash(replaces) if replaces is not None and replaces.exists() else None
        try:
            tmp.rename(final)
        except OSError:
            if trashed is not None:  # the replaced bundle goes back where it was
                trashed.rename(replaces)
            elif final.exists():
                return final  # saved meanwhile by another run
            raise
        return final
    finally:
        shutil.rmtree(tmp, ignore_errors=True)  # gone already once renamed


def copy_cover(cover: Path, bundle: Path) -> dict[str, object]:
    """Copies a picture into the bundle as its cover and returns its manifest asset."""
    name = "cover" + cover.suffix.lower()
    shutil.copyfile(cover, bundle / name)
    return describe(bundle, name, IMAGE_TYPES[cover.suffix.lower()])


def trash(bundle: Path) -> Path:
    """Moves a bundle into `.encore-trash` in its folder, as `<name>-<unix ns>.ksong`, as Encore's
    Remove from library does: hidden, so scans skip it, and moving it back restores it."""
    bin_ = bundle.parent / TRASH
    bin_.mkdir(mode=0o750, exist_ok=True)
    return bundle.rename(bin_ / f"{bundle.stem}-{time.time_ns()}{bundle.suffix}")


def safe_name(name: str) -> str:
    """A song name usable as a file name on any system."""
    name = " ".join(UNSAFE_NAME.sub(" ", name).split())
    if len(name.encode()) > 120:
        name = name.encode()[:120].decode(errors="ignore")
    return name.strip(". ") or "Song"


def song_id(source: str) -> str:
    """A stable lowercase UUID (version 8) derived from the song's source, as Encore derives a
    song's id from its path."""
    b = bytearray(hashlib.sha256(source.encode()).digest()[:16])
    b[6] = b[6] & 0x0F | 0x80
    b[8] = b[8] & 0x3F | 0x80
    h = b.hex()
    return f"{h[:8]}-{h[8:12]}-{h[12:16]}-{h[16:20]}-{h[20:]}"


def year_of(year: int) -> int:
    """The year a date starts with, as Encore reads a date tag: 0 unless it has four digits."""
    m = re.match(r"\s*(\d{4})", str(year), re.ASCII)
    return int(m[1]) if m else 0


def loudness_gain_db(audio: Path) -> float | None:
    """The gain that brings the file to -14 LUFS (EBU R128, measured with ffmpeg), rounded to
    0.1 dB; None for silence, which has no loudness, or when ffmpeg cannot measure it."""
    if not shutil.which("ffmpeg"):
        return None
    measure = ["-af", "ebur128=framelog=quiet", "-f", "null", "-"]
    run = subprocess.run(
        [
            "ffmpeg",
            "-nostdin",
            "-hide_banner",
            "-nostats",
            "-i",
            str(audio),
            "-map",
            "0:a:0",
            *measure,
        ],
        capture_output=True,
        text=True,
        errors="replace",
        check=False,
    )
    found = INTEGRATED_LUFS.findall(run.stdout + run.stderr)
    if run.returncode or not found:
        return None
    lufs = float(found[-1])
    if lufs <= -70:  # -70 LUFS is the gate: nothing louder was heard
        return None
    gain = min(TARGET_LUFS - lufs, MAX_BOOST_DB) * 10
    return math.copysign(math.floor(abs(gain) + 0.5), gain) / 10  # Go's math.Round
