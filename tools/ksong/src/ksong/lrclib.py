"""LRCLIB (lrclib.net) synced lyrics: a song's records, grouped by the recording they were timed to.

LRCLIB holds a song once per album that carries it, live and edited versions too, so the length
most records share is the original recording's. Within a recording, records are ranked so the
best lyrics for an upload of it come first (Cluster.for_upload).
"""

import json
import math
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from importlib.metadata import version
from typing import Any

from ksong.lyrics import Lyrics, clean_title, parse_lrc, parse_lyricsfile, split_artists

BASE_URL = "https://lrclib.net"
CLUSTER_GAP_MS = 2000  # how far apart two records' lengths may be and still time one recording
# How far an upload's length may be from a word-timed record's for its word timing to be kept:
# `ksong separate` keeps word-timed lyrics as they are, without aligning them.
WORD_GAP_MS = 1000
CONSENSUS_LINES = 10  # how many first line stamps the timing consensus compares


class NoSyncedLyrics(LookupError):
    """LRCLIB has no synced lyrics for a song, or no such record."""


@dataclass
class Record:
    """One LRCLIB record with synced lyrics."""

    id: str  # LRCLIB's id, decimal
    track_name: str = ""
    artist_name: str = ""
    album: str = ""
    duration_ms: int = 0
    synced: str = ""  # LRC text
    words: Lyrics | None = None  # from its lyricsfile when hasWordSync
    language: str = ""  # the lyricsfile's metadata.language
    lines: int = 0  # synced lines with text


@dataclass
class Cluster:
    """The records of one recording: those within 2 s of its length, best first."""

    duration_ms: int
    votes: int
    records: list[Record] = field(default_factory=list)

    def for_upload(self, upload_ms: int) -> tuple[Record, Lyrics]:
        """The record whose lyrics suit an upload `upload_ms` long, and those lyrics: the best
        word-timed record within 1 s of it, else the best record within 1 s, else the best one, as
        line-timed lyrics. A cluster spans 4 s, so its best record may be another edit."""

        def near(r: Record) -> bool:
            return abs(r.duration_ms - upload_ms) <= WORD_GAP_MS

        for r in self.records:
            if r.words is not None and near(r):
                return r, r.words
        r = next((r for r in self.records if near(r)), self.records[0])
        lyrics = parse_lrc(r.synced, upload_ms)
        if lyrics is None:
            raise NoSyncedLyrics(f"LRCLIB record {r.id} has no synced lines")
        return r, lyrics


class LRCLIB:
    """A client for LRCLIB's API, which asks clients to name themselves and go easy on it."""

    def __init__(self, base_url: str = BASE_URL, timeout: float = 10) -> None:
        self.base_url = base_url
        self.timeout = timeout
        self.user_agent = f"ksong/{version('ksong')} (Encore karaoke toolkit)"

    def get(self, path: str) -> Any:
        """The decoded answer to GET `path`. A 404 is NoSyncedLyrics; other errors say lrclib."""
        request = urllib.request.Request(
            self.base_url + path, headers={"User-Agent": self.user_agent}
        )
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as answer:
                return json.load(answer)
        except urllib.error.HTTPError as err:
            if err.code == 404:
                raise NoSyncedLyrics(f"lrclib: {err.code} {err.reason}") from err
            raise OSError(f"lrclib: {err.code} {err.reason}") from err
        except json.JSONDecodeError as err:
            raise OSError(f"lrclib: {err}") from err

    def search(self, query: dict[str, str]) -> list[dict[str, Any]]:
        found = self.get("/api/search?" + urllib.parse.urlencode(sorted(query.items())))
        if not isinstance(found, list):
            raise OSError("lrclib: a search answered with no list")
        return [r for r in found if isinstance(r, dict)]

    def clusters(self, title: str, artist: str) -> list[Cluster]:
        """A song's recordings, most voted first, or NoSyncedLyrics. The search also finds the
        artist's other songs named after this one ("Perfect Duet"), so only records of the very
        title count, when there are any, and none from karaoke compilations, which re-record the
        song to their own timing, when there are others. When the credit finds nothing, it retries
        with its primary artist, then with a free-text search."""
        artists = split_artists(artist)
        queries = [{"track_name": title, "artist_name": artist}]
        if len(artists) > 1:
            queries.append({"track_name": title, "artist_name": artists[0]})
        queries.append({"q": f"{title} {artists[0]}"})
        records: list[Record] = []
        for query in queries:
            if records := synced_records(self.search(query)):
                break
        if not records:
            raise NoSyncedLyrics("lrclib: no synced lyrics")
        want = clean_title(title).casefold()
        if same := [r for r in records if clean_title(r.track_name).casefold() == want]:
            records = same
        if own := [r for r in records if "karaoke" not in r.album.lower()]:
            records = own
        clusters = []
        while records:
            # The length most remaining records share is the next recording; taking its records
            # out before the next vote keeps one in between from counting twice.
            center, votes = 0, 0
            for i, r in enumerate(records):
                n = sum(abs(o.duration_ms - r.duration_ms) <= CLUSTER_GAP_MS for o in records)
                if n > votes:
                    center, votes = i, n
            ms = records[center].duration_ms
            inside = [r for r in records if abs(r.duration_ms - ms) <= CLUSTER_GAP_MS]
            records = [r for r in records if abs(r.duration_ms - ms) > CLUSTER_GAP_MS]
            clusters.append(Cluster(ms, len(inside), rank_records(inside)))
        return clusters

    def record(self, record_id: str) -> Record:
        """One record (GET /api/get/{id}), or NoSyncedLyrics when LRCLIB has no such record or it
        has no synced lyrics."""
        found = self.get("/api/get/" + urllib.parse.quote(record_id, safe=""))
        records = synced_records([found] if isinstance(found, dict) else [])
        if not records:
            raise NoSyncedLyrics(f"lrclib: record {record_id} has no synced lyrics")
        return records[0]


def rank_records(records: list[Record]) -> list[Record]:
    """One recording's records in order: word-timed first, then those closest to the consensus
    timing (the mean distance of their first line stamps from the median of all), then those with
    the most lines."""
    stamps = []
    for r in records:
        lrc = parse_lrc(r.synced, 0)
        lines = lrc["lines"] if lrc else []
        stamps.append([line["startMs"] for line in lines[: min(r.lines, CONSENSUS_LINES)]])
    median = []
    for n in range(CONSENSUS_LINES):
        at = sorted(s[n] for s in stamps if n < len(s))
        if not at:
            break
        median.append((at[(len(at) - 1) // 2] + at[len(at) // 2]) // 2)
    # A record with fewer lines compares on what it has; one with none sorts first, as Go's NaN.
    gaps = [
        sum(abs(ms - median[n]) for n, ms in enumerate(s)) / len(s) if s else -math.inf
        for s in stamps
    ]
    order = sorted(
        range(len(records)), key=lambda i: (records[i].words is None, gaps[i], -records[i].lines)
    )
    return [records[i] for i in order]


def synced_records(results: list[dict[str, Any]]) -> list[Record]:
    """The search results that hold synced lines and are not instrumental, as Records."""
    records = []
    for r in results:
        synced = r.get("syncedLyrics") or ""
        lrc = parse_lrc(synced, 0)
        if r.get("instrumental") or lrc is None:
            continue
        record = Record(
            id=str(r.get("id") or 0),
            track_name=r.get("trackName") or "",
            artist_name=r.get("artistName") or "",
            album=r.get("albumName") or "",
            duration_ms=math.floor(float(r.get("duration") or 0) * 1000 + 0.5),
            synced=synced,
            lines=len(lrc["lines"]),
        )
        if record.album == "null":  # as some uploads name an unknown album
            record.album = ""
        if lyricsfile := r.get("lyricsfile"):
            try:  # a broken word document still leaves the record's LRC usable
                words, record.language = parse_lyricsfile(lyricsfile, record.duration_ms)
            except ValueError:
                words = None
            if r.get("hasWordSync"):
                record.words = words
        records.append(record)
    return records
