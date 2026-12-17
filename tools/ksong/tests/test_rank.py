import json
import threading
import time
import unicodedata
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

import pytest

from ksong import pack, youtube
from ksong.get import Failed, pick_upload
from ksong.lrclib import LRCLIB, Cluster
from ksong.rank import REJECTED, rank_uploads, slug, words
from ksong.youtube import Upload

MS = 296000
RESOLVES = Path(__file__).parent / "fixtures/resolves.json"


def up(id_: str, title: str, channel: str = "", ms: int = 0) -> Upload:
    return Upload(id_, title, channel, ms)


@pytest.mark.parametrize(
    ("title", "artist", "uploads", "want"),
    [
        pytest.param("Africa", "Toto", [
            up("lyrics", "Toto - Africa (Lyrics)", "7clouds", MS),
            up("topic", "Africa", "Toto - Topic", MS + 1000),
            up("vevo", "Toto - Africa", "TotoVEVO", MS),
        ], ["topic", "vevo", "lyrics"], id="official channel first"),
        pytest.param("Africa", "Toto", [
            up("fan", "Toto - Africa", "Fan Uploads", MS),
            up("vevo", "Toto - Africa", "TotoVEVO", MS + 2000),
        ], ["vevo", "fan"], id="artist channel and VEVO"),
        pytest.param("Islands in the Stream", "Kenny Rogers & Dolly Parton", [
            up("lyrics", "Islands In the Stream (Lyrics)", "7clouds Rock", MS),
            up("dolly", "Islands In the Stream (Official Audio)", "Dolly Parton", MS),
        ], ["dolly"], id="any credited artist's channel"),
        pytest.param("Paper Moons", "Invented Band feat. Someone Else", [
            up("featured", "Paper Moons", "Someone Else - Topic", MS),
            up("title", "Invented Band - Paper Moons ft. Someone Else", "uploads", MS),
            up("primary", "Paper Moons", "InventedBandVEVO", MS),
            up("other", "Paper Moons", "Different Artist", MS),
        ], ["featured", "primary", "title"], id="feat. credits"),
        pytest.param("Africa", "Toto", [
            up("far", "Toto - Africa", "a", MS - 1500),
            up("near", "Toto - Africa", "b", MS + 200),
        ], ["near", "far"], id="closest length breaks ties"),
        pytest.param("Africa", "Toto", [
            up("rosanna", "Rosanna", "Toto - Topic", MS),
            up("vevo", "Toto - Africa (Official HD Video)", "TotoVEVO", MS + 900),
        ], ["vevo"], id="wrong-title Topic upload loses to the right VEVO one"),
        pytest.param("Africa", "Toto", [
            up("other", "Africa", "Someone Else - Topic", MS),
        ], [], id="another artist's song of that name"),
        pytest.param("Africa", "Toto", [
            up("performed", "Africa (Originally Performed by Toto)", "The Toto Tribute Crew - Topic", MS),
            up("style", "Toto - Africa (In the Style of Toto)", "Toto Tributes", MS),
            up("famous", "Toto - Africa (Made Famous by Toto)", "Toto Hits", MS),
            up("tribute", "Toto - Africa - Tribute", "Toto Tribute Band", MS),
            up("alike", "Toto - Africa (Soundalike)", "Toto Sounds", MS),
        ], [], id="soundalike covers rejected"),
        pytest.param("Africa", "Toto", [
            up("rerec", "Africa (Re-Recorded)", "Toto - Topic", MS),
            up("rerec2", "Africa (Rerecorded 2024)", "Toto - Topic", MS),
            up("official", "Toto - Africa (Official Audio)", "Toto", MS + 1500),
        ], ["official"], id="Re-Recorded loses to the official upload"),
        pytest.param("Africa", "Toto", [
            up("karaoke", "Toto - Africa (Karaoke Version)", "Toto - Topic", MS),
            up("live", "Toto – Africa (LIVE in Amsterdam)", "Toto - Topic", MS),  # noqa: RUF001
            up("sped", "africa - sped up", "Toto - Topic", MS),
            up("8bit", "Africa 8-Bit", "Toto - Topic", MS),
            up("8d", "Africa (8D Audio)", "Toto - Topic", MS),
            up("ok", "Africa (Remastered)", "Toto", MS),
        ], ["ok"], id="altered versions rejected"),
        pytest.param("Africa", "Toto", [
            up("tv", "Africa (Taylor's Version)", "Toto", MS),
            up("rerec", "Toto - Africa (Re-Record)", "Toto", MS),
            up("session", "Toto - Africa (Sessions @ AOL 2004)", "Toto", MS),
            up("performs", "Toto Performs 'Africa' at the Stadium", "Stadium", MS),
            up("band", "Toto - Africa performed by The Rock Show", "Rock Show", MS),
            up("alt", "Toto - Africa (Alternative Version)", "Toto", MS),
            up("alt2", "Toto - Africa (Alternate Version)", "Toto", MS),
            up("bts", "africa - video (behind the scenes sneak peek)", "Toto", MS),
            up("totp", "Toto - Africa [Top Of The Pops 1983]", "Toto", MS),
            up("toppop", "Toto - Africa (1983) • TopPop", "TopPop", MS),
            up("hz", "Toto Africa 432hz", "Toto", MS),
            up("reverse", "Toto - Africa (reverse)", "Toto", MS),
            up("mashup", "Toto - Africa (Mashup)", "Toto", MS),
            up("ok", "Toto - Africa (Official Audio)", "Fan Uploads", MS),
        ], ["ok"], id="re-recordings, sessions, TV and other versions rejected"),
        pytest.param("Africa", "Toto", [
            up("with", "Toto - Africa (with Someone Else) [Audio]", "Toto - Topic", MS),
            up("ft", "Toto - Africa ft. Someone Else", "Toto", MS),
            up("plain", "Toto - Africa (Vertical Video)", "Fan Uploads", MS + 1000),
        ], ["plain", "with", "ft"], id="an uncredited guest comes last"),
        pytest.param("Paper Moons", "Invented Band & Glim Torva", [
            up("other", "Glim Torva & Zorp Quill - Paper Moons", "uploads", MS),
            up("and", "Invented Band and Glim Torva - Paper Moons", "uploads", MS + 500),
            up("one", "Glim Torva: Paper Moons", "uploads", MS + 900),
        ], ["and", "one"], id="another duet of the song"),
        pytest.param("Y.M.C.A.", "Village People", [
            up("tv", "Village People - Y.M.C.A. (1978) Tv", "Disco", MS + 2000),
            up("plain", "Village People - YMCA (Original Version 1978)", "Hits", MS),
        ], ["plain", "tv"], id="letters with or without dots"),
        pytest.param("Bohemian Rhapsody - Remastered 2011", "Queen", [
            up("official", "Queen – Bohemian Rhapsody (Official Video Remastered)", "Queen Official", MS),  # noqa: RUF001
            up("topic", "Bohemian Rhapsody", "Queen - Topic", MS),
        ], ["topic", "official"], id="what LRCLIB adds to a title"),
        pytest.param("Paper Moons feat. Glim Torva", "Invented Band", [
            up("topic", "Paper Moons", "Invented Band - Topic", MS),
        ], ["topic"], id="a credit LRCLIB adds to a title"),
        pytest.param("Live Forever", "Oasis", [
            up("song", "Oasis - Live Forever", "Oasis - Topic", MS),
        ], ["song"], id="a word the song's title has is fine"),
        pytest.param("Africa", "Toto", [
            up("song", "Toto - Africa (Delivered remaster)", "x", MS),
            up("part", "Toto - Africana", "Toto - Topic", MS),
        ], ["song"], id="only whole words count"),
        pytest.param("Africa", "Toto", [
            up("video", "Toto - Africa (Official Video)", "Toto - Topic", MS + 2001),
            up("unknown", "Toto - Africa", "Toto - Topic"),
        ], [], id="too far off in length"),
    ],
)  # fmt: skip
def test_rank_uploads(title: str, artist: str, uploads: list[Upload], want: list[str]) -> None:
    assert [u.id for u in rank_uploads(uploads, title, artist, MS)] == want


def test_pick_upload() -> None:
    clusters = [Cluster(228000, 8), Cluster(225000, 7)]
    found = {
        "Toto - Africa": [up("video", "Toto - Africa (Official Video)", "TotoVEVO", 260000)],
        "Toto Africa audio": [up("album", "Africa", "Toto - Topic", 225500)],
    }
    searched: list[str] = []

    def search(q: str) -> list[Upload]:
        searched.append(q)
        return found.get(q, [])

    i, ranked = pick_upload(clusters, "Africa", "Toto", search)
    assert (i, [u.id for u in ranked]) == (1, ["album"])  # the second recording's upload
    assert searched == ["Toto - Africa", "Toto Africa audio"]  # each search once
    with pytest.raises(Failed, match="No upload of the original recording matches"):
        pick_upload(clusters[:1], "Africa", "Toto", search)
    with pytest.raises(Failed, match=r"yt-dlp returned no usable results; it may need updating\."):
        pick_upload(clusters, "Rosanna", "Toto", lambda _: [up("x", "Rosanna")])

    def broken(_: str) -> list[Upload]:
        raise RuntimeError("ERROR: [youtube] HTTP Error 429: Too Many Requests")

    with pytest.raises(Failed, match="YouTube is rate-limiting this network"):
        pick_upload(clusters, "Africa", "Toto", broken)


@pytest.mark.parametrize(
    ("artist", "title", "want"),
    [
        ("Céline Dion", "My Heart Will Go On", "celine-dion-my-heart-will-go-on"),
        ("Journey", "Don't Stop Believin’", "journey-dont-stop-believin"),  # noqa: RUF001
        ("Britney Spears", "...Baby One More Time", "britney-spears-baby-one-more-time"),
        ("Mötley Crüe", "Kickstart My Heart", "motley-crue-kickstart-my-heart"),
        ("AC/DC", "Back in Black", "ac-dc-back-in-black"),
        ("PSY", "강남스타일", "psy-f85f58"),
        ("PSY", "젠틀맨", "psy-6069fa"),
        ("Ærosmith", "Ça", "rosmith-ca-916a59"),
    ],
)
def test_slug(artist: str, title: str, want: str) -> None:
    assert slug(artist, title) == want


def test_words() -> None:
    assert words("Don't Stop!") == " don t stop "
    assert words("Y.M.C.A. (1978)") == " ymca 1978 "
    assert words("Ça İs") == " ca is "


# The words of upload titles the recorded searches keep besides their song's artist and title:
# those rank_uploads reads (rejected marks, guest credits) and the usual labels.
KEPT_WORDS = words(
    " ".join(REJECTED) + " with feat ft featuring x official video audio lyrics lyric music hd"
)


def redact_lyrics(upload: str, title: str, artist: str) -> str:
    """An upload title with every word that is not its song's artist or title, a kept word or a
    single letter replaced by "redacted": some uploads quote lyrics, of their song or of another,
    and the fixture keeps none. What rank_uploads decides on the title stays the same."""
    keep = words(f"{artist} {title}") + KEPT_WORDS
    out, last, start = [], 0, -1
    for i, c in enumerate(upload + " "):
        if c.isalpha() or c.isdecimal():
            start = i if start < 0 else start
            continue
        w = upload[max(start, 0) : i]
        # A lone Latin letter carries nothing, but one Hangul or Han character can be a word.
        lone = len(w) == 1 and not (w.isalpha() and not unicodedata.name(w, "").startswith("LATIN"))
        if start >= 0 and not lone and words(w) not in keep:
            out.append(upload[last:start] + "redacted")
            last = i
        start = -1
    return "".join(out) + upload[last:]


@pytest.mark.parametrize(
    ("upload", "want"),
    [
        ("Invented Band - Fen Dravo (Lyrics) zorp blent quiv",
         "Invented Band - Fen Dravo (Lyrics) redacted redacted redacted"),
        ('Invented Band - Fen Dravo "Blent Quiv Mallow"',
         'Invented Band - Fen Dravo "redacted redacted redacted"'),
        ("Invented Band - Fen Dravo (Live) [Official Video]",
         "Invented Band - Fen Dravo (Live) [Official Video]"),
        ("Invented Band & Glim Torva - Fen Dravo (feat. Glim Torva) 1999",
         "Invented Band & redacted redacted - Fen Dravo (feat. redacted redacted) redacted"),
        ("Invented Band - F.E.N. Dravo (Taylor's Version)",
         "Invented Band - F.E.N. Dravo (Taylor's Version)"),
        ("Invented Band - Fen Dravo 한 글 Part 2",
         "Invented Band - Fen Dravo redacted redacted redacted 2"),
    ],
)  # fmt: skip
def test_redact_lyrics(upload: str, want: str) -> None:
    assert redact_lyrics(upload, "Fen Dravo", "Invented Band") == want


def recorded() -> list[dict[str, Any]]:
    return json.loads(RESOLVES.read_text()) if RESOLVES.is_file() else []


@pytest.mark.skipif(not RESOLVES.is_file(), reason="no fixture: pytest -m network records it")
def test_pick_upload_on_recorded_searches() -> None:
    """Every song the network test resolved still picks the same upload from the same searches."""
    for r in recorded():
        if not r.get("pick"):
            continue
        clusters = [Cluster(c["durationMs"], c["votes"]) for c in r["clusters"]]

        def search(q: str, r: dict[str, Any] = r) -> list[Upload]:
            return [
                Upload(c["id"], c["title"], c.get("channel", ""), c.get("durationMs", 0))
                for c in r["searches"][q]
            ]

        i, ranked = pick_upload(clusters, r["title"], r["artist"], search)
        assert (ranked[0].id, i) == (r["pick"], r.get("cluster", 0)), r["id"]


class Throttled(LRCLIB):
    """LRCLIB at one request a second, whatever the threads do: it asks clients to go easy."""

    lock = threading.Lock()
    last = 0.0

    def get(self, path: str) -> Any:
        with self.lock:
            time.sleep(max(0.0, Throttled.last + 1 - time.monotonic()))
            Throttled.last = time.monotonic()
        return super().get(path)


def resolve(lrclib: LRCLIB, r: dict[str, Any]) -> None:
    """Runs what a fetch runs before it downloads, for one song, and records it in `r`."""
    try:
        clusters = lrclib.clusters(r["title"], r["artist"])
    except (LookupError, OSError) as err:
        r["reason"] = str(err)
        return
    r["clusters"] = [
        {
            "durationMs": c.duration_ms,
            "votes": c.votes,
            "records": [
                {"id": x.id, "durationMs": x.duration_ms, "lines": x.lines}
                | ({"wordSync": True} if x.words else {})
                for x in c.records
            ],
        }
        for c in clusters
    ]
    r["searches"] = {}

    def search(q: str) -> list[Upload]:
        found = youtube.search(q)
        r["searches"][q] = [
            {
                "id": u.id,
                "url": "",
                "title": redact_lyrics(u.title, r["title"], r["artist"]),
                "channel": u.channel,
                "durationMs": u.duration_ms,
            }
            for u in found
        ]
        return found

    try:
        i, ranked = pick_upload(clusters, r["title"], r["artist"], search)
    except Failed as err:
        r["reason"] = str(err)
        return
    r |= {"pick": ranked[0].id, "channel": ranked[0].channel}
    r |= {"gapMs": ranked[0].duration_ms - clusters[i].duration_ms, "cluster": i}


@pytest.mark.network
def test_resolves() -> None:
    """How every curated song resolves against the live LRCLIB and YouTube, without downloading
    anything, written to fixtures/resolves.json (metadata only), which
    test_pick_upload_on_recorded_searches replays: `uv run pytest -m network` (about 15 minutes)."""
    songs: dict[str, dict[str, Any]] = {}
    for curated in pack.curated():
        for s in curated["songs"]:
            songs.setdefault(
                slug(s["artist"], s["title"]),
                {"id": slug(s["artist"], s["title"]), "title": s["title"], "artist": s["artist"]},
            )
    lrclib = Throttled(timeout=30)
    with ThreadPoolExecutor(4) as pool:  # YouTube searches run side by side
        list(pool.map(lambda r: resolve(lrclib, r), songs.values()))
    # Empty fields are left out, as the Go recorder did; the replay reads a missing cluster as 0.
    found = [{k: v for k, v in r.items() if v not in (None, "", 0)} for r in songs.values()]
    RESOLVES.write_text(json.dumps(found, indent=2, ensure_ascii=False) + "\n")
    resolved = sum(1 for r in found if r.get("pick"))
    assert resolved >= len(found) * 0.9, f"resolved {resolved} of {len(found)}"
