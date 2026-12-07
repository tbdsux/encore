"""`ai-separator REQUEST`: run one `ai_upgrade` job and print its final state as a `Job` object.

Exit codes: 0 done, 1 job failed, 2 invalid request.
"""

import argparse
import json
import os
import sys
from pathlib import Path

from ai_separator.job import JobRequest, JobState

WEIGHT_SUFFIXES = {".ckpt", ".onnx", ".pt", ".pth", ".safetensors"}


def models_dir() -> Path:
    """Where models are downloaded at runtime; never baked into the image or committed."""
    return Path(os.environ.get("ENCORE_MODELS_DIR") or Path.home() / ".cache/encore/models")


def installed_models(directory: Path) -> list[Path]:
    return sorted(p for p in directory.rglob("*") if p.suffix in WEIGHT_SUFFIXES)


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

    directory = models_dir()
    if not installed_models(directory):
        error = f"no models installed in {directory}"
    else:
        # shortcut: no separation or pitch code yet; it lands with the ML stack in Phase 3.
        error = "model inference is not implemented yet"
    print(json.dumps(request.as_job(JobState.FAILED, error)))
    return 1
