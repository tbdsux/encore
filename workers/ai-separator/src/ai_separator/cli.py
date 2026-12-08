"""`ai-separator REQUEST`: run one `ai_upgrade` job and print its final state as a `Job` object.

Exit codes: 0 done, 1 job failed, 2 invalid request. Logs go to stderr, the `Job` to stdout.
"""

import argparse
import json
import logging
import os
import sys
from pathlib import Path

from ai_separator.job import JobRequest, JobState
from ai_separator.separate import separate

log = logging.getLogger("ai_separator")


def models_dir() -> Path:
    """Where models are downloaded at runtime; never baked into the image or committed."""
    return Path(os.environ.get("ENCORE_MODELS_DIR") or Path.home() / ".cache/encore/models")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="ai-separator", description="Run one ai_upgrade job.")
    parser.add_argument("request", help="job request JSON file, or - to read stdin")
    args = parser.parse_args(argv)

    try:
        text = sys.stdin.read() if args.request == "-" else Path(args.request).read_text()
        request = JobRequest.from_json(json.loads(text))
    except (OSError, ValueError) as err:  # JSONDecodeError and InvalidJobRequestError included
        print(f"ai-separator: invalid job request: {err}", file=sys.stderr)
        return 2

    logging.basicConfig(level=logging.INFO, format="ai-separator: %(message)s")
    try:
        assets, capabilities = separate(request.base_audio(), request.bundle_path, models_dir())
    except Exception as err:  # whatever broke, core/ai gets a failed Job saying why
        log.exception("job %s failed", request.id)
        print(json.dumps(request.as_job(JobState.FAILED, str(err) or type(err).__name__)))
        return 1
    print(json.dumps(request.as_job(JobState.DONE, assets=assets, capabilities=capabilities)))
    return 0
