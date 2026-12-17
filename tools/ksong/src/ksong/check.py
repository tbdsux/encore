"""`ksong check`: whether this install can separate and fetch songs, for the installer.

Every probe is a module-level name, so tests swap them for fakes and never import torch.
"""

import logging
import shutil
import subprocess
from importlib import import_module
from pathlib import Path

from ksong.align import MODEL_FILE, load_model, torch_device
from ksong.separate import KARAOKE_MODEL, VOCALS_MODEL

MODULES = ("torch", "torchaudio", "audio_separator.separator", "uroman", "yt_dlp")
# The weights; each separation model's small YAML config comes with it on the first job.
MODELS = (VOCALS_MODEL, KARAOKE_MODEL, MODEL_FILE)

log = logging.getLogger(__name__)


def missing(models: Path) -> list[str]:
    return [name for name in MODELS if not (models / name).is_file()]


def problem() -> str | None:
    """What stops a job from running, as one sentence for the user, or None."""
    for module in MODULES:
        try:
            import_module(module)
        except Exception as err:  # ImportError, or a native library that will not load
            log.exception("cannot import %s", module)
            return f"ksong cannot load {module.partition('.')[0]}: {err}."
    if not shutil.which("ffmpeg"):
        return "ffmpeg is not installed: install it (on a Mac, `brew install ffmpeg`)."
    encoders = subprocess.run(
        ["ffmpeg", "-hide_banner", "-encoders"], capture_output=True, text=True, check=False
    ).stdout
    if "libopus" not in encoders:
        return "This ffmpeg cannot write Opus: install one built with libopus, as Homebrew's is."
    return None


def ytdlp_version() -> str | None:
    """The version of the yt-dlp `ksong get` runs, None when it does not load."""
    try:
        return import_module("yt_dlp.version").__version__
    except ImportError:  # problem() logs why
        return None


def download(models: Path) -> None:
    """Fetches the models the way the first job would, each file checked as it does then."""
    from audio_separator.separator import Separator

    separator = Separator(model_file_dir=str(models), log_level=logging.WARNING)
    for model in (VOCALS_MODEL, KARAOKE_MODEL):
        separator.download_model_and_data(model)
    load_model(models)  # torchaudio downloads mms_fa.pt as it loads it


def check(models: Path, fetch: bool) -> dict[str, object]:
    """The `check` report: `ok`, `device`, `modelsMissing`, `ytDlp` (yt-dlp's version, null when
    it does not load) and, when not ok, `error`.

    Missing models are no failure (the first job downloads them) unless `fetch` cannot get them.
    """
    if error := problem():
        return {
            "ok": False,
            "device": "cpu",  # torch may not load; the device matters only once ok
            "modelsMissing": bool(missing(models)),
            "ytDlp": ytdlp_version(),
            "error": error,
        }
    device = torch_device()
    if fetch and missing(models):
        try:
            download(models)
        except Exception as err:  # the network, a mirror, the disk: say why
            log.exception("model download failed")
            error = f"Could not download the AI models: {err}."
    report: dict[str, object] = {
        "ok": not error,
        "device": device,
        "modelsMissing": bool(missing(models)),
        "ytDlp": ytdlp_version(),
    }
    if error:
        report["error"] = error
    return report
