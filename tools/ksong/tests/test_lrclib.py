import json
import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

import pytest

from ksong.lrclib import LRCLIB, Cluster, NoSyncedLyrics, Record

# All lyric text here is invented; stamps are synthetic.

WORD_DOC = """metadata: {language: en}
lines:
  - {text: la di, start_ms: 13000, end_ms: 14000, words: [{text: la, start_ms: 13000}, {text: di, start_ms: 13500}]}
"""


def synthetic_lrc(offset_ms: int, n: int) -> str:
    """n lines five seconds apart from 0:10, all offset_ms late."""
    out = []
    for i in range(n):
        ms = 10000 + i * 5000 + offset_ms
        out.append(f"[{ms // 60000:02d}:{ms // 1000 % 60:02d}.{ms % 1000 // 10:02d}]la di\n")
    return "".join(out)


def record(
    id_: int, title: str, album: str, seconds: float, offset_ms: int, lines: int
) -> dict[str, Any]:
    return {
        "id": id_,
        "trackName": title,
        "artistName": "The Band",
        "albumName": album,
        "duration": seconds,
        "syncedLyrics": synthetic_lrc(offset_ms, lines),
    }


class Fake:
    """A local LRCLIB: answers GETs from `answers`, by path and query, and logs them. A search it
    has no answer for finds nothing."""

    def __init__(self) -> None:
        self.answers: dict[str, Any] = {}
        self.asked: list[str] = []


@pytest.fixture
def fake() -> Iterator[tuple[LRCLIB, Fake]]:
    state = Fake()

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            state.asked.append(self.path)
            assert self.headers["User-Agent"].startswith("ksong/")
            if self.path not in state.answers and not self.path.startswith("/api/search?"):
                self.send_error(404)  # as LRCLIB answers an unknown record
                return
            body = json.dumps(state.answers.get(self.path, [])).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_: object) -> None:
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, args=(0.01,), daemon=True).start()
    yield LRCLIB(f"http://127.0.0.1:{server.server_address[1]}"), state
    server.shutdown()
    server.server_close()


def test_clusters(fake: tuple[LRCLIB, Fake]) -> None:
    lrclib, state = fake
    # Shaped like a real song: a 225 s recording on 7 records, a 228 s one on 8.
    results = [
        record(11 + i, "Glow", "Single", seconds, 0, 10)
        for i, seconds in enumerate([224.7, 225, 225.2, 224.8, 225.4, 224.9, 225.1])
    ]
    words = record(1, "Glow", "First Album", 228, 3000, 12) | {
        "hasWordSync": True,
        "lyricsfile": WORD_DOC,
    }  # word-timed, though timed late
    results += [
        words,
        record(2, "Glow", "null", 227.8, 100, 12),
        record(3, "Glow", "Hits", 228.3, 100, 2),  # few lines: compared on those
        record(4, "Glow", "Hits 2", 228.1, 0, 14),
        record(5, "Glow", "Hits 3", 227.9, 0, 12),  # as close as 4, fewer lines
        record(6, "Glow", "Hits 4", 228.4, 500, 12),
        record(7, "Glow", "Hits 5", 228.2, 200, 12),
        record(8, "Glow", "Hits 6", 228, 150, 12),
        # Not the song's recordings: none of these may make a cluster.
        record(20, "Glow", "Karaoke Classics", 240, 0, 10),
        record(21, "Glow Reprise", "First Album", 300, 0, 10),
        {"id": 22, "trackName": "Glow", "duration": 260, "instrumental": True},
        {"id": 23, "trackName": "Glow", "duration": 270, "plainLyrics": "no stamps"},
    ]
    state.answers["/api/search?artist_name=The+Band&track_name=Glow"] = results
    clusters = lrclib.clusters("Glow", "The Band")
    # Medians are 125 ms late on the first two lines and 150 ms on the next eight, so 8 is
    # closest, then 3 (on its two lines), 2, 7; 4 and 5 tie and 4 has more lines.
    assert [(c.duration_ms, c.votes, [r.id for r in c.records]) for c in clusters] == [
        (228000, 8, ["1", "8", "3", "2", "7", "4", "5", "6"]),
        (224700, 7, ["11", "12", "13", "14", "15", "16", "17"]),
    ]
    best = clusters[0].records[0]
    assert best.words is not None
    assert best.words["timingGranularity"] == "word"
    assert (best.language, best.lines, best.album) == ("en", 12, "First Album")
    second = clusters[0].records[3]
    assert (second.album, second.words, second.duration_ms) == ("", None, 227800)
    assert second.artist_name == "The Band"


def test_clusters_of_a_song_not_its_namesakes(fake: tuple[LRCLIB, Fake]) -> None:
    lrclib, state = fake
    # A live version first, a karaoke re-recording, then the album version on three
    # compilations, one a second off and timed late.
    state.answers["/api/search?artist_name=The+Band&track_name=Glow"] = [
        {"duration": 499, "syncedLyrics": "[00:03.85]la live", "albumName": "Live Somewhere"},
        {"duration": 296, "syncedLyrics": "[00:34.00]la dee", "albumName": "Karaoke Hits"},
        {"duration": 215, "instrumental": True},
        {"duration": 295.9, "syncedLyrics": "[00:31.60]la dee", "albumName": "First Album"},
        {"duration": 296, "syncedLyrics": "[00:31.60]la dee", "albumName": "null"},
        {"duration": 295, "syncedLyrics": "[00:33.00]la dee", "albumName": "Hits"},
        {"duration": 300, "plainLyrics": "plain only"},
    ]
    # The artist's other songs named after it outnumber it, and come first.
    state.answers["/api/search?artist_name=The+Band&track_name=Bright"] = [
        {
            "trackName": "Bright Duet (with Someone)",
            "duration": 259,
            "syncedLyrics": "[00:01.00]duet",
        },
        {"trackName": "Bright Symphony", "duration": 260, "syncedLyrics": "[00:01.00]symphony"},
        {"trackName": "bright", "duration": 263, "syncedLyrics": "[00:02.00]original"},
        {"trackName": "Bright", "duration": 263, "syncedLyrics": "[00:02.00]original"},
    ]
    best = lrclib.clusters("Glow", "The Band")[0].records[0]
    assert (best.synced, best.duration_ms, best.album) == (
        "[00:31.60]la dee",
        295900,
        "First Album",
    )
    best = lrclib.clusters("Bright", "The Band")[0].records[0]
    assert (best.synced, best.duration_ms) == ("[00:02.00]original", 263000)
    with pytest.raises(NoSyncedLyrics):
        lrclib.clusters("Missing", "The Band")


@pytest.mark.parametrize(
    ("title", "artist", "asked", "found"),
    [
        (
            "Glow",
            "Main Act feat. Guest",
            [
                "artist_name=Main+Act+feat.+Guest&track_name=Glow",
                "artist_name=Main+Act&track_name=Glow",
            ],
            True,
        ),
        (
            "Spark",
            "Main Act & Guest",
            [
                "artist_name=Main+Act+%26+Guest&track_name=Spark",
                "artist_name=Main+Act&track_name=Spark",
                "q=Spark+Main+Act",
            ],
            True,
        ),
        ("Glow", "Solo", ["artist_name=Solo&track_name=Glow"], True),
        ("Hum", "Solo", ["artist_name=Solo&track_name=Hum", "q=Hum+Solo"], False),
    ],
)
def test_clusters_retries(
    fake: tuple[LRCLIB, Fake], title: str, artist: str, asked: list[str], found: bool
) -> None:
    lrclib, state = fake
    one = [record(1, "Glow", "First Album", 228, 0, 3)]
    state.answers = {
        "/api/search?artist_name=Main+Act&track_name=Glow": one,  # the primary artist alone
        "/api/search?q=Spark+Main+Act": one,  # free text
        "/api/search?artist_name=Solo&track_name=Glow": one,  # a one-artist credit
        "/api/search?artist_name=Main+Act+%26+Guest&track_name=Spark": [
            {"id": 9, "duration": 228, "instrumental": True}  # nothing synced
        ],
    }
    if found:
        assert lrclib.clusters(title, artist)[0].records[0].id == "1"
    else:
        with pytest.raises(NoSyncedLyrics):
            lrclib.clusters(title, artist)
    assert [a.removeprefix("/api/search?") for a in state.asked] == asked


@pytest.mark.parametrize(
    ("names", "upload", "want", "kind"),
    [
        (
            ["edge", "line", "exact"],
            295000,
            "exact",
            "word",
        ),  # the best is 3 s off: the upload's own
        (["edge", "line"], 295000, "line", "line"),  # no word record that long: the one that long
        (["edge", "line"], 292400, "edge", "word"),
        (["edge", "line"], 290500, "edge", "line"),  # none within 1 s: the best, line-timed
    ],
)
def test_cluster_for_upload(names: list[str], upload: int, want: str, kind: str) -> None:
    def words(id_: str) -> dict[str, Any]:
        return {"timingGranularity": "word", "lines": [{"id": id_}]}

    records = {
        "edge": Record("edge", duration_ms=292000, synced=synthetic_lrc(0, 2), words=words("edge")),
        "line": Record("line", duration_ms=294500, synced=synthetic_lrc(0, 2)),
        "exact": Record(
            "exact", duration_ms=295000, synced=synthetic_lrc(0, 2), words=words("exact")
        ),
    }
    r, lyrics = Cluster(294000, 3, [records[n] for n in names]).for_upload(upload)
    assert r.id == want
    assert lyrics["timingGranularity"] == kind
    if kind == "word":
        assert lyrics is r.words


def test_record(fake: tuple[LRCLIB, Fake]) -> None:
    lrclib, state = fake
    words = record(42, "Glow", "First Album", 228, 0, 3) | {
        "hasWordSync": True,
        "lyricsfile": WORD_DOC,
    }
    state.answers = {
        "/api/get/42": words,
        "/api/get/43": {"id": 43, "duration": 200, "instrumental": True},
    }
    got = lrclib.record("42")
    assert (got.id, got.track_name, got.duration_ms, got.lines) == ("42", "Glow", 228000, 3)
    assert (got.language, got.synced) == ("en", synthetic_lrc(0, 3))
    assert got.words is not None
    for missing in ("43", "44"):  # instrumental; unknown
        with pytest.raises(NoSyncedLyrics):
            lrclib.record(missing)


def test_a_broken_word_document_keeps_the_lrc(fake: tuple[LRCLIB, Fake]) -> None:
    lrclib, state = fake
    state.answers["/api/get/7"] = record(7, "Glow", "A", 228, 0, 3) | {
        "hasWordSync": True,
        "lyricsfile": "lines: [",
    }
    got = lrclib.record("7")
    assert (got.words, got.lines) == (None, 3)


def test_lrclib_errors(fake: tuple[LRCLIB, Fake]) -> None:
    lrclib, state = fake
    state.answers["/api/search?artist_name=The+Band&track_name=Glow"] = {"not": "a list"}
    with pytest.raises(OSError, match="lrclib"):
        lrclib.clusters("Glow", "The Band")
    with pytest.raises(OSError, match="refused"):  # nothing listens there
        LRCLIB("http://127.0.0.1:9", timeout=2).clusters("Glow", "The Band")
