"""`ksong get` and `ksong uploads`: songs fetched as `.ksong` bundles, as Encore's catalog did it.

For a song it takes LRCLIB's synced records, grouped by recording, and for each recording in turn
ranks two YouTube searches against its length (rank.py); the first recording with a match wins.
It downloads the best upload (the next two when a download fails) and saves it with the lyrics of
its recording that suit it (Cluster.for_upload) into the folder, as a bundle Encore picks up.
"""

import contextlib
import logging
import re
import sys
import tempfile
import time
from collections.abc import Callable
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from ksong import youtube
from ksong.bundle import Bundle, find
from ksong.lrclib import LRCLIB, Cluster, NoSyncedLyrics, Record
from ksong.lyrics import clean_title
from ksong.rank import altered, rank_uploads
from ksong.save import NewSong, copy_cover, save_bundle
from ksong.youtube import Upload, explain

NO_LYRICS = "LRCLIB has no synced lyrics for this song."
NO_UPLOAD = "No upload of the original recording matches the length of its synced lyrics."
NO_OTHER = "No other upload of the original recording matches the length of its synced lyrics."
MAX_TRIES = 3  # how many ranked uploads a fetch downloads before it gives up
FETCH_GAP_S = 1.0  # between fetches: LRCLIB asks clients to go easy on batch lookups
MANIFEST_ID = re.compile(
    r"[0-9A-HJKMNP-TV-Z]{26}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
)

log = logging.getLogger(__name__)


class Failed(Exception):
    """A fetch that found nothing or broke: its message is one sentence for the user, its cause
    the error for the log."""


@dataclass
class Song:
    """A song to get: by name, from a pack, from one LRCLIB record, or from one upload."""

    title: str = ""
    artist: str = ""
    year: int = 0
    genres: list[str] = field(default_factory=list)
    duet: bool = False
    lrclib_id: str = ""  # the record to try first
    video: str = ""  # the upload to save, instead of searching

    @property
    def name(self) -> str:
        return f"{self.artist} - {self.title}" if self.title else f"LRCLIB {self.lrclib_id}"


@dataclass
class Saved:
    """A folder bundle in the target folder, with its manifest."""

    path: Path
    manifest: dict[str, Any]


def parse_song(text: str) -> Song:
    """`Artist - Title`, split at the first " - "."""
    artist, _, title = text.partition(" - ")
    if not artist.strip() or not title.strip():
        raise ValueError(f'give a song as "Artist - Title", not {text!r}')
    return Song(title.strip(), artist.strip())


def saved_bundles(folder: Path) -> list[Saved]:
    """The folder bundles in `folder` and its subfolders that Encore could read."""
    saved = []
    for path, _ in find([folder])[0]:
        try:
            saved.append(Saved(path, Bundle(path).manifest()))
        except OSError, ValueError, TypeError:  # Encore skips it too
            log.warning("%s has no readable manifest.json, skipped", path)
    return saved


def text_field(manifest: dict[str, Any], *keys: str) -> str:
    """The text at `keys` in a manifest, "" when any step is missing or of another type."""
    value: Any = manifest
    for key in keys:
        value = value.get(key) if isinstance(value, dict) else None
    return value if isinstance(value, str) else ""


def song_key(title: str, artist: str) -> tuple[str, str]:
    """What a saved bundle and a song must share to be the same song."""
    return (clean_title(title) or title).lower(), (clean_title(artist) or artist).lower()


def same_song(manifest: dict[str, Any], song: Song) -> bool:
    """Whether a bundle holds the song: saved from an online upload, without video, of the same
    title and artist, and neither title marks another recording (a live pick is not the studio
    save), so a karaoke MP3 in the folder does not stop the original from being fetched."""
    title, artist = text_field(manifest, "title"), text_field(manifest, "artist")
    assets = manifest.get("assets")
    return (
        text_field(manifest, "source", "type") == "external_adapter"
        and not (isinstance(assets, dict) and "video" in assets)
        and song_key(title, artist) == song_key(song.title, song.artist)
        and not altered(title, song.title)
        and not altered(song.title, title)
    )


def existing(saved: list[Saved], song: Song) -> Saved | None:
    """The bundle among `saved` that holds the song, if any."""
    return next((s for s in saved if same_song(s.manifest, song)), None)


def upload_of(manifest: dict[str, Any]) -> str | None:
    return youtube.id_from_url(text_field(manifest, "source", "reference"))


def record_title(r: Record) -> str:
    """An LRCLIB record's song name as titled, cleaned of what video titles add ("(Official
    Video)") unless that marks another recording ("(Live)"), without a leading artist the record
    credits already ("Artist - Title")."""
    title = r.track_name
    if (clean := clean_title(title)) and not altered(title, clean):
        title = clean
    artist, sep, rest = title.partition(" - ")
    if sep and rest and artist.strip().casefold() == r.artist_name.strip().casefold():
        return rest
    return title


def from_record(lrclib: LRCLIB, song: Song) -> None:
    """Names a song given by its LRCLIB record after that record."""
    try:
        r = lrclib.record(song.lrclib_id)
    except NoSyncedLyrics as err:
        raise Failed("LRCLIB has no record with synced lyrics by that id.") from err
    except OSError as err:
        raise Failed("Could not reach LRCLIB for the lyrics.") from err
    song.title, song.artist = record_title(r), r.artist_name.strip()
    if not song.title or not song.artist:
        raise Failed("That LRCLIB record names no song or artist.")


def clusters_of(lrclib: LRCLIB, song: Song) -> list[Cluster]:
    """The song's LRCLIB recordings in the order to try them: the record it was given first, then
    its recordings, most voted first."""
    try:
        picked = []
        if song.lrclib_id:
            r = lrclib.record(song.lrclib_id)
            picked = [Cluster(r.duration_ms, 1, [r])]
        try:
            return picked + lrclib.clusters(song.title, song.artist)
        except NoSyncedLyrics:
            if picked:
                return picked
            raise
    except NoSyncedLyrics as err:
        raise Failed(NO_LYRICS) from err
    except OSError as err:
        raise Failed("Could not reach LRCLIB for the lyrics.") from err


def pick_upload(
    clusters: list[Cluster], title: str, artist: str, search: Callable[[str], list[Upload]]
) -> tuple[int, list[Upload]]:
    """The uploads to fetch for a song: for each recording in order, the results of its searches
    (each run once) ranked against that recording's length. The first recording with any wins:
    its index and its ranked uploads, best first."""
    found: dict[str, list[Upload]] = {}
    lengths = False
    for i, cluster in enumerate(clusters):
        for query in (f"{artist} - {title}", f"{artist} {title} audio"):
            if query not in found:
                try:
                    found[query] = search(query)
                except Exception as err:  # yt-dlp's errors, the network's
                    raise Failed(explain(err) or "Online search failed.") from err
                lengths = lengths or any(u.duration_ms > 0 for u in found[query])
            if ranked := rank_uploads(found[query], title, artist, cluster.duration_ms):
                return i, ranked
    if not lengths:  # YouTube always has uploads of a song, with lengths: yt-dlp broke
        raise Failed("yt-dlp returned no usable results; it may need updating.")
    raise Failed(NO_UPLOAD)


def picked_upload(video: str) -> Upload:
    """The upload the user picked, as the only one to fetch."""
    try:
        upload = youtube.info(video)
    except Exception as err:
        raise Failed(explain(err) or "Could not look up the upload you picked.") from err
    if upload.duration_ms <= 0:
        raise Failed("The upload you picked has no length: live streams can't be saved.")
    return upload


def ranked_uploads(lrclib: LRCLIB, song: Song) -> tuple[list[Cluster], int, list[Upload]]:
    """The song's recordings, the index of the one to save, and the uploads to try, best first."""
    clusters = clusters_of(lrclib, song)
    if not song.video:
        i, ranked = pick_upload(clusters, song.title, song.artist, youtube.search)
        return clusters, i, ranked
    upload = picked_upload(song.video)
    # The recording closest in length to the user's pick.
    i = min(range(len(clusters)), key=lambda j: abs(clusters[j].duration_ms - upload.duration_ms))
    return clusters, i, [upload]


def fetch(lrclib: LRCLIB, song: Song, folder: Path, saved: list[Saved], replace: bool) -> str:
    """Fetches a song into `folder` as a bundle and says what it did. A song the folder has is
    skipped, or with `replace` saved again from another upload in place of its bundle, keeping its
    id. `saved` is the folder's bundles, kept up to date."""
    if song.lrclib_id and not song.title:
        from_record(lrclib, song)
    old = existing(saved, song)
    if old and not replace:
        return f"skipped, in the folder already as {old.path.name}"
    clusters, i, ranked = ranked_uploads(lrclib, song)
    if old and not song.video:  # another upload than the one it has
        ranked = [u for u in ranked if u.id != upload_of(old.manifest)]
        if not ranked:
            raise Failed(NO_OTHER)
    error = Failed("Could not fetch this song's audio.")
    for pick in ranked[:MAX_TRIES]:
        # An upload saved already is not saved again: a second bundle would share its song id.
        if twin := next((s for s in saved if upload_of(s.manifest) == pick.id), None):
            return f"skipped, its upload is in the folder already as {twin.path.name}"
        with tempfile.TemporaryDirectory(prefix="ksong-") as tmp:  # the bundle holds its own copy
            try:
                audio = youtube.audio(pick.id, Path(tmp))
            # yt-dlp's errors (which it logs itself), ffmpeg's, the network's: e.g. blocked in this
            # country, and the next upload may play. The last one is the song's.
            except Exception as err:  # noqa: BLE001
                error = Failed(explain(err) or "Could not fetch this song's audio.")
                error.__cause__ = err
                continue
            record, lyrics = clusters[i].for_upload(pick.duration_ms)
            keep = text_field(old.manifest, "id") if old else ""
            new = NewSong(
                title=song.title,
                artist=song.artist,
                duration_ms=pick.duration_ms,
                source=pick.url,
                audio=audio,
                cover=youtube.cover_in(Path(tmp), pick.id),
                lyrics=lyrics,
                lyrics_source=("lrclib", record.id),
                duet=song.duet,
                album=record.album,
                year=song.year,
                genres=song.genres,
                id=keep if MANIFEST_ID.fullmatch(keep) else "",
            )
            name = f"{song.artist} - {song.title} [{pick.id}]"
            try:
                path = save_bundle(folder, name, new, replaces=old.path if old else None)
            except OSError as err:
                raise Failed("Could not save this song into the folder.") from err
        if old:
            saved.remove(old)
        saved.append(Saved(path, Bundle(path).manifest()))
        what = f"saved {path.name} in place of {old.path.name}" if old else f"saved {path.name}"
        return f"{what}, {lyrics['timingGranularity']}-timed lyrics (LRCLIB {record.id})"
    raise error


def get(folder: Path, songs: list[Song], replace: bool) -> int:
    """Fetches each song into `folder`, one a second, and prints one line for each. Songs the
    folder has already are skipped, unless `replace`. 0 when none failed, 1 otherwise."""
    lrclib, saved = LRCLIB(), saved_bundles(folder)
    failed = fetched = False
    for song in songs:
        if song.title and (old := existing(saved, song)) and not replace:
            summary = f"skipped, in the folder already as {old.path.name}"
        else:
            if fetched:
                time.sleep(FETCH_GAP_S)
            fetched = True
            log.info("%s", song.name)
            try:
                with contextlib.redirect_stdout(sys.stderr):  # stdout carries the summary lines
                    summary = fetch(lrclib, song, folder, saved, replace)
            except Failed as err:
                if err.__cause__:
                    log.warning("%s: %s", song.name, err.__cause__)
                summary, failed = f"failed: {err}", True
            except Exception as err:  # whatever broke, say why and go on with the next song
                log.exception("%s failed", song.name)
                summary, failed = f"failed: {str(err) or type(err).__name__}", True
        print(f"{song.name}: {' '.join(summary.split())}", flush=True)
    return 1 if failed else 0


def add_cover(path: Path) -> str:
    """Adds the thumbnail of the upload a folder bundle was saved from as its cover, and says what
    it did."""
    bundle = Bundle(path)
    manifest = bundle.manifest()
    if "cover" in manifest["assets"]:
        return "skipped, has a cover"
    if not (video := upload_of(manifest)):
        return "skipped, not from a YouTube upload"
    with tempfile.TemporaryDirectory(prefix="ksong-") as tmp:
        try:
            youtube.thumbnail(video, Path(tmp))
        except Exception as err:
            raise Failed(explain(err) or "Could not fetch this song's cover.") from err
        if not (cover := youtube.cover_in(Path(tmp), video)):
            raise Failed("Its upload has no thumbnail that downloads.")
        asset = copy_cover(cover, path)
    manifest = bundle.manifest()  # read again: the app may have changed it meanwhile
    manifest["assets"]["cover"] = asset
    bundle.write(manifest)
    return "added its cover"


def covers(paths: list[Path]) -> int:
    """Runs `add_cover` on every folder bundle at or under `paths`, a fetch a second, printing one
    line for each. 0 when none failed, 1 otherwise, 2 when there is no bundle."""
    bundles, notes = find(paths)
    for note in notes:
        print(note, flush=True)
    if not bundles:
        print("ksong: found no .ksong folder bundle", file=sys.stderr)
        return 2
    failed = fetched = False
    for path, name in bundles:
        if fetched:
            time.sleep(FETCH_GAP_S)
        try:
            with contextlib.redirect_stdout(sys.stderr):  # stdout carries the summary lines
                summary = add_cover(path)
            fetched = not summary.startswith("skipped")
        except Failed as err:
            log.warning("%s: %s", name, err.__cause__ or err)
            summary, failed, fetched = f"failed: {err}", True, True
        except Exception as err:  # whatever broke, say why and go on with the next bundle
            log.exception("%s failed", name)
            summary, failed = f"failed: {str(err) or type(err).__name__}", True
        print(f"{name}: {' '.join(summary.split())}", flush=True)
    return 1 if failed else 0


def uploads(song: Song) -> int:
    """Prints the uploads a fetch of the song would try, best first: URL, title, channel and
    length, tab-separated. 0 when it found any, 1 otherwise."""
    try:
        with contextlib.redirect_stdout(sys.stderr):
            ranked = ranked_uploads(LRCLIB(), song)[2]
    except Failed as err:
        if err.__cause__:
            log.warning("%s", err.__cause__)
        print(f"ksong: {err}", file=sys.stderr)
        return 1
    for u in ranked:
        length = f"{u.duration_ms // 60000}:{u.duration_ms // 1000 % 60:02d}"
        print(f"{u.url}\t{u.title}\t{u.channel}\t{length}", flush=True)
    return 0
