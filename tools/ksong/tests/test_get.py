import json
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator

from ksong.cli import main
from ksong.get import NO_LYRICS, NO_OTHER, NO_UPLOAD
from ksong.lrclib import Cluster, NoSyncedLyrics, Record
from ksong.save import song_id
from ksong.youtube import Upload, watch_url

PROTOCOL = Path(__file__).resolve().parents[3] / "packages/protocol/schemas"
MANIFEST = Draft202012Validator(json.loads((PROTOCOL / "manifest.schema.json").read_text()))
LYRICS = Draft202012Validator(json.loads((PROTOCOL / "lyrics.schema.json").read_text()))
SYNCED = "[00:10.00]Tin roofs hum\n[00:12.00]under copper rain"  # invented, as all lyrics here
WORDS = {
    "formatVersion": 1,
    "timingGranularity": "word",
    "lines": [
        {
            "id": "l1",
            "startMs": 10000,
            "endMs": 12000,
            "singer": "A",
            "lane": 0,
            "text": "Tin roofs",
            "tokens": [
                {"text": "Tin ", "startMs": 10000, "endMs": 11000},
                {"text": "roofs", "startMs": 11000, "endMs": 12000},
            ],
        }
    ],
}


def rec(id_: str, ms: int, words: bool = False, **fields: str) -> Record:
    return Record(
        id_, duration_ms=ms, synced=SYNCED, lines=2, words=WORDS if words else None, **fields
    )


class FakeLRCLIB:
    """Answers clusters by title and records by id, and logs what it was asked."""

    def __init__(self) -> None:
        self.clusters_of: dict[str, list[Cluster]] = {}
        self.records: dict[str, Record] = {}
        self.asked: list[str] = []

    def clusters(self, title: str, _: str) -> list[Cluster]:
        self.asked.append(title)
        if title not in self.clusters_of:
            raise NoSyncedLyrics("lrclib: no synced lyrics")
        return self.clusters_of[title]

    def record(self, id_: str) -> Record:
        self.asked.append(id_)
        if id_ not in self.records:
            raise NoSyncedLyrics("lrclib: 404 Not Found")
        return self.records[id_]


class FakeYouTube:
    """Answers searches from `found`, lookups from `info`, and downloads any upload but those in
    `fail`, as a few bytes of audio and, but for those in `bare`, of a thumbnail."""

    def __init__(self) -> None:
        self.found: dict[str, list[Upload]] = {}
        self.info: dict[str, Upload] = {}
        self.fail: dict[str, str] = {}
        self.bare: set[str] = set()
        self.searched: list[str] = []
        self.downloaded: list[str] = []

    def search(self, query: str) -> list[Upload]:
        self.searched.append(query)
        return self.found.get(query, [])

    def lookup(self, video: str) -> Upload:
        if video not in self.info:
            raise RuntimeError(f"ERROR: [youtube] {video}: Video unavailable")
        return self.info[video]

    def audio(self, video: str, into: Path) -> Path:
        self.downloaded.append(video)
        if video in self.fail:
            raise RuntimeError(self.fail[video])
        print("[download] 100%")  # a library printing to stdout must not mix with the summaries
        (into / f"{video}.m4a").write_bytes(f"m4a audio of {video}".encode())
        self.thumbnail(video, into)
        return into / f"{video}.m4a"

    def thumbnail(self, video: str, into: Path) -> None:
        if video in self.fail:
            raise RuntimeError(self.fail[video])
        if video not in self.bare:
            (into / f"{video}.webp").write_bytes(f"cover of {video}".encode())


@pytest.fixture
def lrclib(monkeypatch: pytest.MonkeyPatch) -> FakeLRCLIB:
    fake = FakeLRCLIB()
    monkeypatch.setattr("ksong.get.LRCLIB", lambda: fake)
    return fake


@pytest.fixture
def yt(monkeypatch: pytest.MonkeyPatch) -> FakeYouTube:
    fake = FakeYouTube()
    monkeypatch.setattr("ksong.youtube.search", fake.search)
    monkeypatch.setattr("ksong.youtube.info", fake.lookup)
    monkeypatch.setattr("ksong.youtube.audio", fake.audio)
    monkeypatch.setattr("ksong.youtube.thumbnail", fake.thumbnail)
    return fake


@pytest.fixture
def sleeps(monkeypatch: pytest.MonkeyPatch) -> list[float]:
    slept: list[float] = []
    monkeypatch.setattr("ksong.get.time.sleep", slept.append)
    return slept


@pytest.fixture
def library(tmp_path: Path) -> Path:
    folder = tmp_path / "library"
    folder.mkdir()
    return folder


def run(capsys: pytest.CaptureFixture[str], *args: str | Path) -> tuple[int, list[str]]:
    code = main([str(arg) for arg in args])
    return code, capsys.readouterr().out.splitlines()


def manifest_of(bundle: Path) -> dict:
    """The bundle's manifest and lyrics, which must be valid."""
    manifest = json.loads((bundle / "manifest.json").read_text())
    MANIFEST.validate(manifest)
    LYRICS.validate(json.loads((bundle / "lyrics.json").read_text()))
    return manifest


def bundles(folder: Path) -> dict[str, dict]:
    return {p.name: manifest_of(p) for p in folder.glob("*.ksong")}


def test_gets_songs(
    library: Path,
    tmp_path: Path,
    lrclib: FakeLRCLIB,
    yt: FakeYouTube,
    sleeps: list[float],
    capsys: pytest.CaptureFixture[str],
) -> None:
    lrclib.clusters_of = {
        "Africa": [
            Cluster(228000, 8, [rec("1", 228000)]),
            # The best record is another edit, 1.6 s longer than the upload: its own is saved.
            Cluster(225000, 7, [rec("9", 227000, True), rec("2", 225000, True), rec("3", 225000)]),
        ],
        "Dancing Queen": [Cluster(231000, 3, [rec("4", 231000, album="Arrival")])],
        "Sweet Caroline": [Cluster(203000, 2, [rec("5", 203000, True)])],
        "Shallow": [Cluster(216000, 4, [rec("6", 216000)])],
        "Livin' on a Prayer": [Cluster(250000, 4, [rec("7", 250000)])],
        "Wonderwall": [Cluster(258000, 4, [rec("8", 258000)])],
    }
    yt.found = {
        # Only the second recording, three seconds shorter, has an upload.
        "Toto Africa audio": [Upload("BBBBBBBBBBB", "Africa", "Toto - Topic", 225400)],
        "ABBA - Dancing Queen": [
            Upload("CCCCCCCCCCC", "Dancing Queen", "ABBA - Topic", 231000),
            Upload("EEEEEEEEEEE", "ABBA - Dancing Queen (Official Lyric Video)", "ABBA", 231000),
        ],
        "Neil Diamond - Sweet Caroline": [
            Upload("DDDDDDDDDDD", "Sweet Caroline", "Neil Diamond - Topic", 204500)
        ],
        "Lady Gaga & Bradley Cooper - Shallow": [
            Upload("FFFFFFFFFFF", "Shallow", "Lady Gaga - Topic", 216000)
        ],
        # What a yt-dlp that YouTube changed under returns: results without lengths.
        "Bon Jovi - Livin' on a Prayer": [Upload("GGGGGGGGGGG", "Livin' on a Prayer", "Bon Jovi")],
        "Oasis - Wonderwall": [Upload("HHHHHHHHHHH", "Wonderwall", "Oasis - Topic", 300000)],
    }
    yt.fail["CCCCCCCCCCC"] = "ERROR: [youtube] CCCCCCCCCCC: Video unavailable"
    pack = tmp_path / "party.json"
    pack.write_text(
        json.dumps(
            {
                "title": "Party",
                "songs": [
                    {"title": "Shallow", "artist": "Lady Gaga & Bradley Cooper", "duet": True},
                    {"title": "Dancing Queen", "artist": "ABBA", "year": 1976, "genres": ["Pop"]},
                ],
            }
        )
    )
    code, out = run(
        capsys,
        "get",
        "--into",
        library,
        "Toto - Africa",
        "Neil Diamond - Sweet Caroline",
        "Queen - Bohemian Rhapsody",
        "Bon Jovi - Livin' on a Prayer",
        "Oasis - Wonderwall",
        "--pack",
        pack,
    )
    assert code == 1
    assert out == [
        "Toto - Africa: saved Toto - Africa [BBBBBBBBBBB].ksong, word-timed lyrics (LRCLIB 2)",
        # The word record is 1.5 s off: its LRC.
        (
            "Neil Diamond - Sweet Caroline: saved Neil Diamond - Sweet Caroline [DDDDDDDDDDD].ksong, "
            "line-timed lyrics (LRCLIB 5)"
        ),
        f"Queen - Bohemian Rhapsody: failed: {NO_LYRICS}",
        (
            "Bon Jovi - Livin' on a Prayer: failed: yt-dlp returned no usable results; it may need "
            "updating."
        ),
        f"Oasis - Wonderwall: failed: {NO_UPLOAD}",
        (
            "Lady Gaga & Bradley Cooper - Shallow: saved Lady Gaga & Bradley Cooper - Shallow "
            "[FFFFFFFFFFF].ksong, line-timed lyrics (LRCLIB 6)"
        ),
        # The first upload's download fails: the next one is saved.
        (
            "ABBA - Dancing Queen: saved ABBA - Dancing Queen [EEEEEEEEEEE].ksong, line-timed lyrics "
            "(LRCLIB 4)"
        ),
    ]
    assert sleeps == [1.0] * 6  # one song a second
    assert yt.searched[:2] == ["Toto - Africa", "Toto Africa audio"]
    assert yt.downloaded == [
        "BBBBBBBBBBB",
        "DDDDDDDDDDD",
        "FFFFFFFFFFF",
        "CCCCCCCCCCC",
        "EEEEEEEEEEE",
    ]
    saved = bundles(library)
    africa = saved["Toto - Africa [BBBBBBBBBBB].ksong"]
    assert africa["id"] == song_id(watch_url("BBBBBBBBBBB"))
    assert africa["durationMs"] == 225400
    assert africa["capabilities"]["hasWordSync"] is True
    assert africa["assets"]["cover"]["path"] == "cover.webp"
    assert africa["source"]["reference"] == watch_url("BBBBBBBBBBB")
    assert africa["source"]["lyrics"] == {"provider": "lrclib", "id": "2"}
    assert not (library / "Toto - Africa [BBBBBBBBBBB].ksong/lyrics.line.json").exists()
    shallow = saved["Lady Gaga & Bradley Cooper - Shallow [FFFFFFFFFFF].ksong"]
    assert (shallow["duetMode"], len(shallow["singers"])) == ("duet", 2)
    queen = saved["ABBA - Dancing Queen [EEEEEEEEEEE].ksong"]
    assert (queen["year"], queen["decade"], queen["genres"], queen["album"]) == (
        1976,
        "1970s",
        ["Pop"],
        "Arrival",
    )
    assert (library / "ABBA - Dancing Queen [EEEEEEEEEEE].ksong/lyrics.line.json").is_file()
    assert sorted(p.name for p in library.iterdir() if p.name.startswith(".")) == []


def test_skips_what_the_folder_has(
    library: Path,
    lrclib: FakeLRCLIB,
    yt: FakeYouTube,
    sleeps: list[float],
    capsys: pytest.CaptureFixture[str],
) -> None:
    lrclib.clusters_of["Sweet Caroline"] = [Cluster(203000, 2, [rec("5", 203000)])]
    lrclib.clusters_of["Africa"] = [Cluster(296000, 2, [rec("1", 296000)])]
    yt.found["Neil Diamond - Sweet Caroline"] = [
        Upload("DDDDDDDDDDD", "Sweet Caroline", "Neil Diamond - Topic", 203000)
    ]
    yt.found["Toto - Africa"] = [Upload("BBBBBBBBBBB", "Africa", "Toto - Topic", 296000)]
    # Saved under YouTube's names (as Encore's Save offline did): the upload is the same.
    twin = library / "old/Sweet Caroline (Audio).ksong"
    twin.mkdir(parents=True)
    write_manifest(twin, "Sweet Caroline (Audio)", "NeilDiamondVEVO", watch_url("DDDDDDDDDDD"))
    # The user's own karaoke copy of a song, and a live save: not the recording a get means.
    own = library / "Toto - Africa (Karaoke).ksong"
    own.mkdir()
    write_manifest(own, "Africa (Karaoke)", "Toto", watch_url("KKKKKKKKKKK"))
    live = library / "Toto - Africa (Live).ksong"
    live.mkdir()
    write_manifest(live, "Africa", "Toto", "/music/africa.mp3", source="local_folder")
    code, out = run(
        capsys, "get", "--into", library, "Neil Diamond - Sweet Caroline", "Toto - Africa"
    )
    assert code == 0
    assert out == [
        (
            "Neil Diamond - Sweet Caroline: skipped, its upload is in the folder already as "
            "Sweet Caroline (Audio).ksong"
        ),
        "Toto - Africa: saved Toto - Africa [BBBBBBBBBBB].ksong, line-timed lyrics (LRCLIB 1)",
    ]
    asked = list(lrclib.asked)
    code, out = run(capsys, "get", "--into", library, "Toto - Africa", "toto - AFRICA")
    assert code == 0
    assert out == [
        "Toto - Africa: skipped, in the folder already as Toto - Africa [BBBBBBBBBBB].ksong",
        "toto - AFRICA: skipped, in the folder already as Toto - Africa [BBBBBBBBBBB].ksong",
    ]
    assert lrclib.asked == asked  # no lookup for a song the folder has
    assert yt.downloaded == ["BBBBBBBBBBB"]


def write_manifest(
    bundle: Path, title: str, artist: str, reference: str, source: str = "external_adapter"
) -> None:
    (bundle / "a.m4a").write_bytes(b"audio")
    asset = {"path": "a.m4a", "mimeType": "audio/mp4", "sizeBytes": 5, "sha256": "0" * 64}
    manifest = {
        "schemaVersion": 1,
        "id": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
        "title": title,
        "artist": artist,
        "durationMs": 1000,
        "lyricOffsetMs": 0,
        "duetMode": "solo",
        "singers": [{"id": "A", "label": "Singer", "colorSlot": 0}],
        "capabilities": {},
        "assets": {"baseAudio": asset},
        "source": {"type": source, "reference": reference},
    }
    (bundle / "manifest.json").write_text(json.dumps(manifest))


def test_adds_covers(
    library: Path, yt: FakeYouTube, sleeps: list[float], capsys: pytest.CaptureFixture[str]
) -> None:
    def bundle(name: str, video: str | None) -> Path:
        path = library / f"{name}.ksong"
        path.mkdir()
        write_manifest(path, name, "Toto", watch_url(video) if video else "/music/a.mp3")
        return path

    africa = bundle("Africa", "AAAAAAAAAAA")
    bundle("Bare", "BBBBBBBBBBB")
    bundle("Gone", "CCCCCCCCCCC")
    bundle("Local", None)
    yt.bare.add("BBBBBBBBBBB")
    yt.fail["CCCCCCCCCCC"] = "ERROR: [youtube] CCCCCCCCCCC: Video unavailable"
    before = json.loads((africa / "manifest.json").read_text())
    assert run(capsys, "covers", library) == (
        1,
        [
            "Africa.ksong: added its cover",
            "Bare.ksong: failed: Its upload has no thumbnail that downloads.",
            "Gone.ksong: failed: This video was removed or is private.",
            "Local.ksong: skipped, not from a YouTube upload",
        ],
    )
    assert len(sleeps) == 3  # after each fetch, whether it worked or not
    manifest = json.loads((africa / "manifest.json").read_text())
    cover = manifest["assets"].pop("cover")
    assert manifest == before  # nothing else changes
    assert (cover["path"], cover["mimeType"]) == ("cover.webp", "image/webp")
    assert (africa / "cover.webp").read_bytes() == b"cover of AAAAAAAAAAA"
    assert not yt.downloaded  # the song's audio is not fetched again
    assert run(capsys, "covers", africa) == (0, [f"{africa}: skipped, has a cover"])
    with pytest.raises(SystemExit) as err:
        run(capsys, "covers", library / "nowhere")
    assert err.value.code == 2


def test_replaces_a_song(
    library: Path,
    lrclib: FakeLRCLIB,
    yt: FakeYouTube,
    sleeps: list[float],
    capsys: pytest.CaptureFixture[str],
) -> None:
    lrclib.clusters_of["Africa"] = [Cluster(228000, 3, [rec("1", 228000)])]
    lrclib.clusters_of["Dancing Queen"] = [
        Cluster(231000, 3, [rec("4", 231000)]),
        Cluster(240000, 1, [rec("5", 240000)]),
    ]
    yt.found["Toto - Africa"] = [
        Upload("AAAAAAAAAAA", "Toto - Africa (Karaoke Version)", "Sing King", 228000),
        Upload("BBBBBBBBBBB", "Africa", "Toto - Topic", 228000),
        Upload("CCCCCCCCCCC", "Toto - Africa (Official HD Video)", "TotoVEVO", 228500),
    ]
    # Only an upload far longer than either recording.
    yt.found["ABBA - Dancing Queen"] = [
        Upload("XXXXXXXXXXX", "Dancing Queen", "ABBA - Topic", 300000)
    ]
    yt.info = {
        "CCCCCCCCCCC": Upload(
            "CCCCCCCCCCC", "Toto - Africa (Official HD Video)", "TotoVEVO", 228500
        ),
        "DDDDDDDDDDD": Upload("DDDDDDDDDDD", "Dancing Queen (fan upload)", "Somebody", 239500),
        "EEEEEEEEEEE": Upload("EEEEEEEEEEE", "Dancing Queen live stream", "Somebody"),
    }
    assert run(capsys, "get", "--into", library, "Toto - Africa")[0] == 0
    first = library / "Toto - Africa [BBBBBBBBBBB].ksong"
    (first / "stems").mkdir()
    original = manifest_of(first)["id"]

    # Another upload than the one it has, in place of its bundle, keeping its id.
    code, out = run(capsys, "get", "--into", library, "--replace", "Toto - Africa")
    assert (code, out) == (
        0,
        [
            (
                "Toto - Africa: saved Toto - Africa [CCCCCCCCCCC].ksong in place of "
                "Toto - Africa [BBBBBBBBBBB].ksong, line-timed lyrics (LRCLIB 1)"
            )
        ],
    )
    second = library / "Toto - Africa [CCCCCCCCCCC].ksong"
    m = manifest_of(second)
    assert (m["id"], m["source"]["reference"]) == (original, watch_url("CCCCCCCCCCC"))
    assert not first.exists()
    assert not (second / "stems").exists()  # the audio changed
    assert len(list((library / ".encore-trash").iterdir())) == 1
    assert [p.name for p in library.glob("*.ksong")] == [second.name]

    # No other upload left: the song stays as it is.
    yt.found["Toto - Africa"] = yt.found["Toto - Africa"][2:]
    assert run(capsys, "get", "--into", library, "--replace", "Toto - Africa") == (
        1,
        [f"Toto - Africa: failed: {NO_OTHER}"],
    )
    # The upload it has, picked again: no twin.
    assert run(
        capsys,
        "get",
        "--into",
        library,
        "--replace",
        "--youtube",
        "https://youtu.be/CCCCCCCCCCC",
        "Toto - Africa",
    ) == (
        0,
        [
            (
                "Toto - Africa: skipped, its upload is in the folder already as "
                "Toto - Africa [CCCCCCCCCCC].ksong"
            )
        ],
    )
    # A pasted link without --replace leaves a song the folder has alone.
    url = watch_url("DDDDDDDDDDD")
    assert run(capsys, "get", "--into", library, "--youtube", url, "Toto - Africa")[1] == [
        "Toto - Africa: skipped, in the folder already as Toto - Africa [CCCCCCCCCCC].ksong"
    ]

    # A pasted link rescues a song with no matching upload, with the lyrics of the recording of
    # its length.
    assert run(capsys, "get", "--into", library, "ABBA - Dancing Queen") == (
        1,
        [f"ABBA - Dancing Queen: failed: {NO_UPLOAD}"],
    )
    assert run(capsys, "get", "--into", library, "--youtube", url, "ABBA - Dancing Queen") == (
        0,
        [
            (
                "ABBA - Dancing Queen: saved ABBA - Dancing Queen [DDDDDDDDDDD].ksong, line-timed "
                "lyrics (LRCLIB 5)"
            )
        ],
    )
    # A pick that can't be fetched leaves the song as it is.
    for video, why in [
        ("EEEEEEEEEEE", "The upload you picked has no length: live streams can't be saved."),
        ("ZZZZZZZZZZZ", "This video was removed or is private."),
    ]:
        code, out = run(
            capsys,
            "get",
            "--into",
            library,
            "--replace",
            "--youtube",
            watch_url(video),
            "ABBA - Dancing Queen",
        )
        assert (code, out) == (1, [f"ABBA - Dancing Queen: failed: {why}"])
    assert (library / "ABBA - Dancing Queen [DDDDDDDDDDD].ksong").is_dir()


def test_gets_an_lrclib_record(
    library: Path,
    lrclib: FakeLRCLIB,
    yt: FakeYouTube,
    sleeps: list[float],
    capsys: pytest.CaptureFixture[str],
) -> None:
    # Free-text records are often titled as videos are; the picked record is tried first.
    lrclib.records["77"] = rec(
        "77", 225000, track_name="Toto - Africa (Official Video)", artist_name="Toto"
    )
    lrclib.records["78"] = rec(
        "78", 200000, track_name="Paper Moons (Live)", artist_name="Invented Band"
    )
    yt.found["Toto - Africa"] = [Upload("BBBBBBBBBBB", "Africa", "Toto - Topic", 225000)]
    yt.found["Invented Band - Paper Moons (Live)"] = [
        Upload("PPPPPPPPPPP", "Paper Moons (Live)", "Invented Band - Topic", 200000)
    ]
    code, out = run(capsys, "get", "--into", library, "--lrclib", "77", "78", "79")
    assert code == 1
    assert out == [
        "Toto - Africa: saved Toto - Africa [BBBBBBBBBBB].ksong, line-timed lyrics (LRCLIB 77)",
        # What marks another recording stays in the title.
        (
            "Invented Band - Paper Moons (Live): saved Invented Band - Paper Moons (Live) "
            "[PPPPPPPPPPP].ksong, line-timed lyrics (LRCLIB 78)"
        ),
        "LRCLIB 79: failed: LRCLIB has no record with synced lyrics by that id.",
    ]
    assert lrclib.asked[:3] == ["77", "77", "Africa"]
    assert run(capsys, "get", "--into", library, "--lrclib", "77")[1] == [
        "Toto - Africa: skipped, in the folder already as Toto - Africa [BBBBBBBBBBB].ksong"
    ]


def test_uploads(lrclib: FakeLRCLIB, yt: FakeYouTube, capsys: pytest.CaptureFixture[str]) -> None:
    lrclib.clusters_of["Africa"] = [Cluster(228000, 3, [rec("1", 228000)])]
    yt.found["Toto - Africa"] = [
        Upload("AAAAAAAAAAA", "Toto - Africa (Karaoke Version)", "Sing King", 228000),
        Upload("CCCCCCCCCCC", "Toto - Africa (Official HD Video)", "TotoVEVO", 228500),
        Upload("BBBBBBBBBBB", "Africa", "Toto - Topic", 228000),
    ]
    assert run(capsys, "uploads", "Toto - Africa") == (
        0,
        [
            f"{watch_url('BBBBBBBBBBB')}\tAfrica\tToto - Topic\t3:48",
            f"{watch_url('CCCCCCCCCCC')}\tToto - Africa (Official HD Video)\tTotoVEVO\t3:48",
        ],
    )
    assert main(["uploads", "Queen - Bohemian Rhapsody"]) == 1
    out = capsys.readouterr()
    assert (out.out, out.err.splitlines()[-1]) == ("", f"ksong: {NO_LYRICS}")


@pytest.mark.parametrize(
    ("args", "why"),
    [
        ([], "give a song"),
        (["Toto Africa"], 'give a song as "Artist - Title"'),
        (["--youtube", "https://youtu.be/BBBBBBBBBBB"], "--youtube takes exactly one SONG"),
        (["--youtube", "https://youtu.be/BBBBBBBBBBB", "A - B", "C - D"], "exactly one SONG"),
        (["--youtube", "https://example.com/x", "A - B"], "a YouTube video link"),
        (["--lrclib", "abc"], "an LRCLIB record id"),
        (["--pack", "nope"], "No pack is named 'nope'"),
    ],
)
def test_bad_arguments(
    library: Path, args: list[str], why: str, capsys: pytest.CaptureFixture[str]
) -> None:
    with pytest.raises(SystemExit, match="2"):
        main(["get", "--into", str(library), *args])
    assert why in capsys.readouterr().err


def test_needs_a_folder(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    for args in (["get", "A - B"], ["get", "--into", str(tmp_path / "unplugged"), "A - B"]):
        with pytest.raises(SystemExit, match="2"):
            main(args)
    assert "no such folder" in capsys.readouterr().err
    with pytest.raises(SystemExit, match="2"):
        main(["uploads", "no dash"])
