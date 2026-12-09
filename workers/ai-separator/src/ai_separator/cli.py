"""`ai-separator REQUEST`: run one `ai_upgrade` job and print its final state as a `Job` object.

Exit codes: 0 done, 1 job failed, 2 invalid request, 3 the parent process died. Logs go to
stderr, the `Job` to stdout.
`ai-separator --check [--download]` prints instead whether this install can run jobs (check.py),
and exits 0 when it can, 1 when not.
"""

import argparse
import contextlib
import json
import logging
import os
import sys
import threading
import time
from collections.abc import Callable
from pathlib import Path

from ai_separator.align import align, save
from ai_separator.check import check
from ai_separator.job import JobRequest, JobState
from ai_separator.separate import describe, separate

log = logging.getLogger("ai_separator")

TWO_STEMS = "The lead and backing split failed; this song has two stems."
SOURCE = "lyrics.line.json"  # the line-timed lyrics every run aligns from, beside lyrics.json


def models_dir() -> Path:
    """Where models are downloaded at runtime; never baked into the image or committed."""
    return Path(os.environ.get("ENCORE_MODELS_DIR") or Path.home() / ".cache/encore/models")


def watch_parent(
    interval: float = 1.0,
    getppid: Callable[[], int] = os.getppid,
    stop: Callable[[int], object] = os._exit,
) -> None:
    """Exits the process (code 3) once its parent dies, so no worker outlives an Encore crash.

    A dead parent's children get a new parent, which changes `getppid()`. `os._exit` because the
    job runs on the main thread, which `sys.exit` on this thread would not stop.
    """
    parent = getppid()

    def watch() -> None:
        while getppid() == parent:
            time.sleep(interval)
        log.error("the parent process %d died, stopping", parent)
        stop(3)

    threading.Thread(target=watch, name="watch-parent", daemon=True).start()


def kept_stems(request: JobRequest) -> dict[str, dict[str, object]] | None:
    """The stem assets the bundle's manifest lists, when instrumental and lead are among them and
    every one is still in the bundle with its sha256: a run reuses them instead of separating."""
    bundle = request.bundle_path
    paths = {r: path for r in ("instrumental", "backing", "lead") if (path := request.asset(r))}
    if not {"instrumental", "lead"} <= paths.keys():
        return None
    listed = json.loads((bundle / "manifest.json").read_text())["assets"]
    for role, path in paths.items():
        if not (bundle / path).is_file():
            return None
        if describe(bundle, path, "audio/ogg")["sha256"] != listed[role].get("sha256"):
            return None
    return {role: listed[role] for role in paths}


def source_lyrics(request: JobRequest, lyrics: Path) -> Path | None:
    """The bundle's line-timed source lyrics, made from `lyrics` (what the player reads) when the
    bundle has none yet: a copy of line-timed lyrics, or on a re-sync the line stamps of word-timed
    ones. On a first run word-timed lyrics (LRCLIB's own) stay as they are; plain ones have no
    stamps."""
    source = request.bundle_path / SOURCE
    if source.exists():
        return source
    doc = json.loads(lyrics.read_text())
    if doc.get("timingGranularity") == "word" and request.align_only:
        doc["timingGranularity"] = "line"
        for line in doc["lines"]:
            line.pop("tokens", None)
            line.pop("timing", None)
    elif doc.get("timingGranularity") != "line":
        return None
    save(source, doc)
    return source


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="ai-separator", description="Run one ai_upgrade job.")
    parser.add_argument("request", nargs="?", help="job request JSON file, or - to read stdin")
    parser.add_argument(
        "--check", action="store_true", help="print whether this install can run jobs, as JSON"
    )
    parser.add_argument("--download", action="store_true", help="with --check, fetch the models")
    args = parser.parse_args(argv)

    if args.check:
        logging.basicConfig(level=logging.INFO, format="ai-separator: %(message)s")
        with contextlib.redirect_stdout(sys.stderr):  # stdout carries the one JSON line
            report = check(models_dir(), args.download)
        print(json.dumps(report))
        return 0 if report["ok"] else 1
    if args.request is None:
        parser.error("give a job request, or --check")
    watch_parent()

    try:
        text = sys.stdin.read() if args.request == "-" else Path(args.request).read_text()
        request = JobRequest.from_json(json.loads(text))
    except (OSError, ValueError) as err:  # JSONDecodeError and InvalidJobRequestError included
        print(f"ai-separator: invalid job request: {err}", file=sys.stderr)
        return 2

    logging.basicConfig(level=logging.INFO, format="ai-separator: %(message)s")
    bundle = request.bundle_path
    try:
        # A re-sync, or Split & sync again: reusing the stems takes ~30 s instead of minutes.
        if assets := kept_stems(request):
            log.info("the stems are in place, skipping separation")
        else:
            assets = separate(request.base_audio(), bundle, models_dir())
    except Exception as err:  # whatever broke, core/ai gets a failed Job saying why
        log.exception("job %s failed", request.id)
        print(json.dumps(request.as_job(JobState.FAILED, str(err) or type(err).__name__)))
        return 1
    three = "backing" in assets
    capabilities = {"hasThreeStems": three, "hasTwoStems": not three}
    warnings = [] if three else [TWO_STEMS]
    result: dict[str, object] = {"assets": assets, "capabilities": capabilities}
    try:
        lyrics = request.asset("lyrics")
        vocals = [
            bundle / str(assets[role]["path"]) for role in ("lead", "backing") if role in assets
        ]
        if lyrics and (source := source_lyrics(request, bundle / lyrics)):
            offset, out = request.lyric_offset_ms, bundle / lyrics
            if alignment := align(source, vocals, models_dir(), offset_ms=offset, out=out):
                result["alignment"] = alignment
            else:  # lyrics.json stays as it was, and so does the nudge: core/ai keeps it
                warnings.append("Word sync failed: no line matched the singing.")
        # Word-timed now, or by an earlier run stopped before core/ai saved what it did.
        if lyrics and json.loads((bundle / lyrics).read_text()).get("timingGranularity") == "word":
            assets["lyrics"] = describe(bundle, lyrics, "application/json")
            capabilities["hasWordSync"] = True
    except Exception as err:  # the stems are good: keep them, and the lyrics as they were
        log.exception("forced alignment failed, the lyrics stay as they were")
        warnings.append(f"Word sync failed: {str(err) or type(err).__name__}")
    print(json.dumps(request.as_job(JobState.DONE, **result, warnings=warnings)))
    return 0
