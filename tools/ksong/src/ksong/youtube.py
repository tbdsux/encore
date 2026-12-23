"""YouTube through yt-dlp, as a library: flat searches, one upload's details, and its audio.

yt-dlp writes its errors to stderr itself and raises them, so they reach the log and the summary.
"""

import re
import urllib.parse
from dataclasses import dataclass
from pathlib import Path
from typing import Any

VIDEO_ID = re.compile(r"[A-Za-z0-9_-]{11}")
SEARCH_LIMIT = 10
IMAGE_TYPES = {
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".webp": "image/webp",
    ".png": "image/png",
}
# Known yt-dlp errors: a sentence for the user and the lower-case words of yt-dlp's message that
# mark it, checked in order.
EXPLANATIONS = (
    (
        "YouTube wants proof that yt-dlp is not a bot: update yt-dlp, or try again later.",
        ("not a bot",),
    ),
    (
        "YouTube is rate-limiting this network: try again later.",
        ("http error 429", "too many requests", "rate-limited"),
    ),
    ("This video is age-restricted.", ("confirm your age", "age-restricted", "age restricted")),
    ("This video is blocked in your country.", ("available in your country",)),
    (
        "This video was removed or is private.",
        ("private video", "video unavailable", "has been removed"),
    ),
    (
        (
            "yt-dlp needs updating: run `uv lock --upgrade-package yt-dlp` in tools/ksong, then "
            "`bun run ksong:install`."
        ),
        ("nsig", "signature", "unable to extract", "requested format is not available"),
    ),
)


@dataclass(frozen=True)
class Upload:
    """A YouTube upload: what a search or a lookup says about it."""

    id: str
    title: str
    channel: str = ""
    duration_ms: int = 0  # 0 when unknown

    @property
    def url(self) -> str:
        return watch_url(self.id)


def watch_url(video: str) -> str:
    return "https://www.youtube.com/watch?v=" + video


def id_from_url(raw: str) -> str | None:
    """The video id of a YouTube link (watch?v= or youtu.be), or None."""
    url = urllib.parse.urlsplit(raw)
    video = urllib.parse.parse_qs(url.query).get("v", [""])[0]
    if url.hostname == "youtu.be":
        video = url.path.removeprefix("/")
    return video if VIDEO_ID.fullmatch(video) else None


def explain(err: BaseException) -> str:
    """A yt-dlp error as one sentence for the user, or "" when it is not a known one."""
    if isinstance(err, ImportError):
        return "ksong cannot load yt-dlp: run `bun run ksong:install` again."
    message = str(err).lower()
    for sentence, marks in EXPLANATIONS:
        if any(mark in message for mark in marks):
            return sentence
    return ""


def ytdlp(**options: Any) -> Any:
    from yt_dlp import YoutubeDL  # imported once needed, so the rest of ksong loads without it

    return YoutubeDL({"quiet": True, "no_warnings": True, "noprogress": True} | options)


def search(query: str) -> list[Upload]:
    """A flat YouTube search: titles, channels and lengths, nothing resolved."""
    with ytdlp(extract_flat="in_playlist") as ydl:
        found = ydl.extract_info(f"ytsearch{SEARCH_LIMIT}:{query}", download=False)
    return parse_search(found)


def parse_search(found: dict[str, Any]) -> list[Upload]:
    uploads = []
    for entry in found.get("entries") or []:
        video, title = entry.get("id") or "", entry.get("title") or ""
        if not VIDEO_ID.fullmatch(video) or not title:
            continue
        channel = entry.get("channel") or entry.get("uploader") or ""
        uploads.append(Upload(video, title, channel, int((entry.get("duration") or 0) * 1000)))
    return uploads


def info(video: str) -> Upload:
    """One upload's details, without downloading it."""
    with ytdlp(noplaylist=True) as ydl:
        found = ydl.extract_info(watch_url(video), download=False)
    duration = int((found.get("duration") or 0) * 1000)
    return Upload(video, found.get("title") or "", found.get("channel") or "", duration)


def audio(video: str, into: Path) -> Path:
    """Downloads an upload's audio into the folder `into` as `<id>.m4a`, which every browser
    engine can decode (anything else is converted with ffmpeg), and returns its path. Its
    thumbnail lands beside it (`cover_in`), when it has one that downloads."""
    options = {
        "noplaylist": True,
        "writethumbnail": True,
        "format": "bestaudio[ext=m4a]/bestaudio",
        "outtmpl": str(into / f"{video}.%(ext)s"),
        "postprocessors": [{"key": "FFmpegExtractAudio", "preferredcodec": "m4a"}],
    }
    with ytdlp(**options) as ydl:
        ydl.download([watch_url(video)])
    path = into / f"{video}.m4a"
    if not path.is_file():
        raise OSError(f"yt-dlp wrote no .m4a for {video}")
    return path


def thumbnail(video: str, into: Path) -> None:
    """Downloads an upload's thumbnail alone into the folder `into`, for `cover_in`."""
    options = {
        "noplaylist": True,
        "skip_download": True,
        "writethumbnail": True,
        "outtmpl": str(into / f"{video}.%(ext)s"),
    }
    with ytdlp(**options) as ydl:
        ydl.download([watch_url(video)])


def cover_in(folder: Path, video: str) -> Path | None:
    """The thumbnail of an upload downloaded into `folder`, if there is one."""
    return next((p for t in IMAGE_TYPES if (p := folder / f"{video}{t}").is_file()), None)
