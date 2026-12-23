"""`ksong`: fetches and prepares `.ksong` song bundles for Encore.

- `ksong get --into DIR SONG...` fetches songs ("Artist - Title"), a pack (`--pack`), LRCLIB
  records (`--lrclib`) or one upload (`--youtube`) as bundles into DIR (get.py).
- `ksong uploads SONG` lists the uploads a get would try; `ksong packs [NAME]` the curated packs.
- `ksong separate [--resync] PATH...` adds stems and word-synced lyrics to `.ksong` folder bundles:
  each PATH is a bundle, or a folder searched for them. Bundles run one at a time, each written in
  place with its `manifest.json` updated, which Encore picks up on its next folder rescan.
- `ksong covers PATH...` adds covers to folder bundles saved before get saved them.
- `ksong check [--download]` prints whether this install can run (check.py) as one JSON line.

Every command prints one summary line per song or bundle on stdout, logs and progress on stderr.
Exit codes: 0 all succeeded or were skipped, 1 one failed (the others still ran), 2 bad arguments
(or, for separate and covers, no bundle found).
"""

import argparse
import contextlib
import json
import logging
import os
import sys
from pathlib import Path
from typing import Any

from ksong import pack
from ksong.align import align, save
from ksong.bundle import Bundle, find
from ksong.check import check
from ksong.get import Song, covers, get, parse_song, uploads
from ksong.separate import describe, separate
from ksong.youtube import id_from_url

log = logging.getLogger("ksong")

STEMS = ("instrumental", "backing", "lead")  # the manifest asset roles of the separated stems
CAPABILITIES = ("hasThreeStems", "hasTwoStems", "hasWordSync")  # the flags a run sets
SPLIT_FAILED = "The lead and backing split failed"
TWO_STEMS = f"{SPLIT_FAILED}; this song has two stems."
KEPT_STEMS = f"{SPLIT_FAILED}; the song kept its earlier three stems."
NO_LINE = "Word sync failed: no line matched the singing."
CHANGED = "The lyrics changed during the run; run --resync again."
SOURCE = "lyrics.line.json"  # the line-timed lyrics every run aligns from, beside lyrics.json
ALIGNED = ".lyrics.aligned.json"  # what align writes, until it replaces lyrics.json


def models_dir() -> Path:
    """Where models are downloaded at runtime; never baked into the image or committed."""
    return Path(os.environ.get("ENCORE_MODELS_DIR") or Path.home() / ".cache/encore/models")


def unchanged(bundle: Bundle, asset: Any) -> bool:
    """Whether a manifest asset's file is in the bundle with its sha256."""
    try:
        path = bundle.path / asset["path"]
        if not path.resolve().is_relative_to(bundle.path.resolve()) or not path.is_file():
            return False
        return describe(bundle.path, asset["path"], "audio/ogg")["sha256"] == asset["sha256"]
    except KeyError, TypeError, OSError:
        return False


def kept_stems(bundle: Bundle) -> dict[str, Any] | None:
    """The stem assets the bundle's manifest lists, when instrumental and lead are among them and
    every one is still in the bundle with its sha256: a run reuses them instead of separating."""
    assets = bundle.manifest()["assets"]
    stems = {role: assets[role] for role in STEMS if role in assets}
    if {"instrumental", "lead"} <= stems.keys() and all(
        unchanged(bundle, a) for a in stems.values()
    ):
        return stems
    return None


def intact(bundle: Bundle, assets: dict[str, Any]) -> bool:
    """Whether `assets` hold all three stems and each file still has its sha256."""
    return all(role in assets and unchanged(bundle, assets[role]) for role in STEMS)


def granularity(lyrics: Path) -> object:
    return json.loads(lyrics.read_text()).get("timingGranularity")


def source_lyrics(bundle: Path, lyrics: Path, resync: bool) -> Path | None:
    """The bundle's line-timed source lyrics, made from `lyrics` (what the player reads) when the
    bundle has none yet: a copy of line-timed lyrics, or on a re-sync the line stamps of word-timed
    ones. Without --resync word-timed lyrics (LRCLIB's own) stay as they are; plain ones have no
    stamps."""
    source = bundle / SOURCE
    if source.exists():
        return source
    doc = json.loads(lyrics.read_text())
    if doc.get("timingGranularity") == "word" and resync:
        doc["timingGranularity"] = "line"
        for line in doc["lines"]:
            line.pop("tokens", None)
            line.pop("timing", None)
    elif doc.get("timingGranularity") != "line":
        return None
    save(source, doc)
    return source


def section(manifest: dict[str, Any], key: str) -> dict[str, Any]:
    """The object `manifest[key]`, put in the manifest empty when it is missing or null."""
    if manifest.get(key) is None:
        manifest[key] = {}
    if not isinstance(manifest[key], dict):
        raise TypeError(f"{key} in manifest.json is not an object")
    return manifest[key]


def sha256_of(asset: object) -> object:
    return asset.get("sha256") if isinstance(asset, dict) else None


def merge(path: Path, result: dict[str, Any], baked: int = 0) -> dict[str, Any]:
    """Writes a run's `assets`, `capabilities`, `alignment` and `warnings` into the bundle's
    manifest.json, keeping every other field as it was, including ones this tool does not know,
    and returns the manifest written. Two stems never replace three whose files are intact, and new
    lyrics clear `reviewed`. With an alignment, the nudge `baked` into the lyrics comes off
    `lyricOffsetMs`: what is left is any nudge made during the run."""
    bundle = Bundle(path)
    manifest = bundle.manifest()  # read now: the app may have changed it during the run
    assets, caps = section(manifest, "assets"), section(manifest, "capabilities")
    run, run_caps, warnings = dict(result["assets"]), CAPABILITIES, list(result["warnings"])
    if any(role in run for role in STEMS):
        if "backing" not in run and intact(bundle, assets):  # the split failed this time
            run = {role: asset for role, asset in run.items() if role not in STEMS}
            run_caps = ("hasWordSync",)
            warnings = [w for w in warnings if not w.startswith(SPLIT_FAILED)] + [KEPT_STEMS]
        else:  # the run's stems replace them all: two stems drop backing
            for role in STEMS:
                assets.pop(role, None)
    if "lyrics" in run and sha256_of(run["lyrics"]) != sha256_of(assets.get("lyrics")):
        manifest.pop("reviewed", None)  # the user reviewed other lyrics
    assets.update(run)
    caps.update({c: result["capabilities"][c] for c in run_caps if c in result["capabilities"]})
    if "alignment" in result:
        manifest["alignment"] = result["alignment"]
        manifest["lyricOffsetMs"] = manifest.get("lyricOffsetMs", 0) - baked
    manifest.pop("warnings", None)  # they say what the last run could not do
    if warnings:
        manifest["warnings"] = warnings
    bundle.write(manifest)
    return manifest


def shift_source(bundle: Path, ms: int) -> None:
    """Moves every line of the bundle's source lyrics by `ms`, clamped at 0, as align moved them
    before it aligned: the nudge baked into lyrics.json then stays in the timing on the next
    --resync too."""
    source = bundle / SOURCE
    if not source.exists():  # none to move: the next run copies lyrics.json, nudged
        return
    doc = json.loads(source.read_text())
    for line in doc["lines"]:
        for key in ("startMs", "endMs"):
            if type(line.get(key)) is int:
                line[key] = max(0, line[key] + ms)
    save(source, doc)


def upgrade(path: Path, resync: bool) -> str:
    """Adds stems and word-synced lyrics to the folder bundle at `path`, and says what it did."""
    bundle = Bundle(path)
    offset = bundle.manifest().get("lyricOffsetMs", 0)
    if type(offset) is not int:  # a bool is an int to isinstance
        raise ValueError("lyricOffsetMs in manifest.json is not an integer")
    lyrics = bundle.asset("lyrics")
    assets = kept_stems(bundle)
    if assets and not resync and not (lyrics and granularity(path / lyrics) == "line"):
        return "skipped, done"
    if assets:  # a re-sync, or a run on a bundle with new lyrics: ~30 s instead of minutes
        log.info("the stems are in place, skipping separation")
    else:
        assets = separate(bundle.base_audio(), path, models_dir())
    three = "backing" in assets
    result: dict[str, Any] = {
        "assets": assets,
        "capabilities": {"hasThreeStems": three, "hasTwoStems": not three},
        "warnings": [] if three else [TWO_STEMS],
    }
    aligned = path / ALIGNED
    try:
        vocals = [
            path / str(assets[role]["path"]) for role in ("lead", "backing") if role in assets
        ]
        if lyrics and (source := source_lyrics(path, path / lyrics, resync)):
            read = source.read_bytes()
            alignment = align(source, vocals, models_dir(), offset_ms=offset, out=aligned)
            if alignment is None:  # lyrics.json stays as it was, and so does the nudge
                result["warnings"].append(NO_LINE)
            # shortcut: lyrics the app replaces between this check and the replace below (a
            # millisecond) are overwritten; lock the bundle if Encore ever gets a lock to share.
            elif source.read_bytes() != read:  # the app replaced the lyrics during the run
                result["warnings"].append(CHANGED)
                lyrics = None  # its lyrics.json is its own to report
            else:
                aligned.replace(path / lyrics)
                result["alignment"] = alignment
        # Word-timed now, or by an earlier run stopped before it wrote the manifest.
        if lyrics and granularity(path / lyrics) == "word":
            assets["lyrics"] = describe(path, lyrics, "application/json")
            result["capabilities"]["hasWordSync"] = True
    except Exception as err:  # the stems are good: keep them, and the lyrics as they were
        log.exception("forced alignment failed, the lyrics stay as they were")
        result["warnings"].append(f"Word sync failed: {str(err) or type(err).__name__}")
    finally:
        aligned.unlink(missing_ok=True)
    manifest = merge(path, result, baked=offset)
    # After the nudge came off the manifest, so a crash between the two loses it, not doubles it.
    if "alignment" in result and offset:
        shift_source(path, offset)
    summary = f"{sum(role in manifest['assets'] for role in STEMS)} stems"
    if alignment := result.get("alignment"):
        summary += f", {alignment['aligned']} of {alignment['lines']} lines word-synced"
    if warnings := manifest.get("warnings"):
        summary += f" ({' '.join(warnings)})"
    return summary


def separate_all(paths: list[Path], resync: bool) -> int:
    """Runs `upgrade` on every folder bundle at or under `paths`, printing one line for each."""
    bundles, notes = find(paths)
    for note in notes:
        print(note, flush=True)
    if not bundles:
        print("ksong: found no .ksong folder bundle", file=sys.stderr)
        return 2
    failed = False
    for path, name in bundles:
        log.info("%s", name)
        try:
            with contextlib.redirect_stdout(sys.stderr):  # stdout carries the summary lines
                summary = upgrade(path, resync)
        except Exception as err:  # whatever broke, say why and go on with the next bundle
            log.exception("%s failed", name)
            summary, failed = f"failed: {str(err) or type(err).__name__}", True
        print(f"{name}: {' '.join(summary.split())}", flush=True)  # one line, as ffmpeg's errors
    return 1 if failed else 0


def show_packs(name: str | None) -> int:
    """Prints the curated packs (id, title, song count), or the songs of one pack."""
    if name is None:
        for curated in pack.curated():
            print(f"{curated['id']}\t{curated['title']}\t{len(curated['songs'])} songs")
        return 0
    for song in pack.find(name)["songs"]:
        year = f" ({song['year']})" if song.get("year") else ""
        print(f"{song['artist']} - {song['title']}{year}{', duet' if song.get('duet') else ''}")
    return 0


def songs_to_get(args: argparse.Namespace) -> list[Song]:
    """The songs `ksong get` was asked for; a ValueError says what is wrong with the arguments."""
    songs = [parse_song(text) for text in args.songs]
    for name in args.pack:
        songs += [
            Song(
                s["title"],
                s["artist"],
                s.get("year") or 0,
                s.get("genres") or [],
                bool(s.get("duet")),
            )
            for s in pack.find(name)["songs"]
        ]
    for record in args.lrclib:
        if not (record.isascii() and record.isdigit()):
            raise ValueError(f"--lrclib takes an LRCLIB record id, a number, not {record!r}")
        songs.append(Song(lrclib_id=record))
    if args.youtube is not None:
        if len(args.songs) != 1 or args.pack or args.lrclib:
            raise ValueError(
                '--youtube takes exactly one SONG, "Artist - Title", and no --pack or --lrclib'
            )
        if not (video := id_from_url(args.youtube)):
            raise ValueError(f"--youtube takes a YouTube video link, not {args.youtube!r}")
        songs[0].video = video
    if not songs:
        raise ValueError('give a song as "Artist - Title", a --pack or an --lrclib record')
    if not args.into.is_dir():
        raise ValueError(f"no such folder: {args.into}")
    return songs


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="ksong", description="Fetches and prepares .ksong song bundles for Encore."
    )
    commands = parser.add_subparsers(dest="command", required=True, metavar="COMMAND")

    get_cmd = commands.add_parser(
        "get",
        help="fetch songs as .ksong bundles into a folder",
        description="Fetches songs as .ksong bundles into DIR: the upload of each song's original "
        "recording and LRCLIB's synced lyrics timed to it. Songs DIR has already are skipped.",
    )
    get_cmd.add_argument("songs", nargs="*", metavar="SONG", help='a song, as "Artist - Title"')
    get_cmd.add_argument(
        "--into", type=Path, required=True, metavar="DIR", help="the music folder to save into"
    )
    get_cmd.add_argument(
        "--pack",
        action="extend",
        nargs="+",
        default=[],
        metavar="NAME_OR_FILE",
        help="the songs of a curated pack (ksong packs lists them) or of a pack file",
    )
    get_cmd.add_argument(
        "--lrclib",
        action="extend",
        nargs="+",
        default=[],
        metavar="ID",
        help="the song of an LRCLIB record, by its id, with that record's lyrics first",
    )
    get_cmd.add_argument(
        "--youtube", metavar="URL", help="save this YouTube upload of the one SONG given"
    )
    get_cmd.add_argument(
        "--replace",
        action="store_true",
        help="save songs DIR has again, from another upload (or --youtube's), in place of their "
        "bundles, keeping their ids; their stems are dropped",
    )

    uploads_cmd = commands.add_parser(
        "uploads",
        help="list the uploads a get would try for a song, best first",
        description="Prints the YouTube uploads ksong get would try for a song, best first: URL, "
        "title, channel and length, tab-separated.",
    )
    uploads_cmd.add_argument("song", metavar="SONG", help='"Artist - Title"')

    packs_cmd = commands.add_parser(
        "packs",
        help="list the curated packs, or the songs of one",
        description="Lists the curated packs (name, title, song count), or the songs of one pack "
        "or pack file.",
    )
    packs_cmd.add_argument("pack", nargs="?", metavar="NAME_OR_FILE", help="a pack to list")

    separate_cmd = commands.add_parser(
        "separate",
        help="add stems and word-synced lyrics to .ksong folder bundles, in place",
        description="Adds stems and word-synced lyrics to .ksong folder bundles, in place.",
    )
    separate_cmd.add_argument(
        "paths",
        nargs="+",
        type=Path,
        metavar="PATH",
        help="a .ksong folder bundle, or a folder to search for them",
    )
    separate_cmd.add_argument(
        "--resync",
        action="store_true",
        help="align the lyrics again, also in bundles that are done",
    )

    covers_cmd = commands.add_parser(
        "covers",
        help="add covers to .ksong folder bundles that have none, in place",
        description="Adds the thumbnail of the YouTube upload each .ksong folder bundle was saved "
        "from as its cover, in place. ksong get saves new songs with theirs.",
    )
    covers_cmd.add_argument(
        "paths",
        nargs="+",
        type=Path,
        metavar="PATH",
        help="a .ksong folder bundle, or a folder to search for them",
    )

    check_cmd = commands.add_parser(
        "check",
        help="print whether this install can run, as JSON",
        description="Prints whether this install can separate and fetch, as one JSON line.",
    )
    check_cmd.add_argument("--download", action="store_true", help="fetch missing models now")

    args = parser.parse_args(argv)
    logging.basicConfig(level=logging.INFO, format="ksong: %(message)s")
    match args.command:
        case "check":
            with contextlib.redirect_stdout(sys.stderr):  # stdout carries the one JSON line
                report = check(models_dir(), args.download)
            print(json.dumps(report))
            return 0 if report["ok"] else 1
        case "separate":
            if missing := [str(p) for p in args.paths if not p.exists()]:
                separate_cmd.error(f"no such file or folder: {', '.join(missing)}")
            return separate_all(args.paths, args.resync)
        case "covers":
            if missing := [str(p) for p in args.paths if not p.exists()]:
                covers_cmd.error(f"no such file or folder: {', '.join(missing)}")
            return covers(args.paths)
        case "packs":
            try:
                return show_packs(args.pack)
            except pack.BadPack as err:
                packs_cmd.error(str(err))
        case "uploads":
            try:
                song = parse_song(args.song)
            except ValueError as err:
                uploads_cmd.error(str(err))
            return uploads(song)
        case _:
            try:
                songs = songs_to_get(args)
            except ValueError as err:  # BadPack among them
                get_cmd.error(str(err))
            return get(args.into, songs, args.replace)
