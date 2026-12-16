"""2-pass stem separation (plan §4.2), written into the bundle as Opus stems.

Pass 1 splits the mix into instrumental and vocals, pass 2 splits the vocals into lead and
backing. `audio-separator` runs both models and downloads them on first use, checking each file
against its published SHA-256, on CUDA, Apple Silicon (MPS) or the CPU, whichever it finds.
"""

import hashlib
import logging
import subprocess
import time
from pathlib import Path
from typing import Any

import numpy as np

VOCALS_MODEL = "model_bs_roformer_ep_317_sdr_12.9755.ckpt"  # BS-RoFormer (viperx)
KARAOKE_MODEL = "mel_band_roformer_karaoke_aufr33_viperx_sdr_10.1956.ckpt"  # Mel-Band-RoFormer
MODEL_RATE = 44100  # both models were trained on 44.1 kHz stereo
PCM = ["-f", "f32le", "-ar", str(MODEL_RATE), "-ac", "2"]  # how stems pass to and from ffmpeg
OPUS = ["-c:a", "libopus", "-b:a", "128k", "-ar", "48000", "-f", "ogg"]

log = logging.getLogger(__name__)


def ffmpeg(*args: str, stdin: bytes | None = None) -> bytes:
    run = subprocess.run(
        ["ffmpeg", "-nostdin", "-v", "error", *args], input=stdin, capture_output=True, check=False
    )
    if run.returncode:
        raise RuntimeError(f"ffmpeg: {run.stderr.decode(errors='replace').strip()}")
    return run.stdout


def decode(path: Path) -> np.ndarray:
    """The file's first audio stream as float32 stereo frames at the models' rate."""
    return np.frombuffer(ffmpeg("-i", str(path), "-map", "0:a:0", *PCM, "-"), "<f4").reshape(-1, 2)


def encode(audio: np.ndarray, bundle: Path, role: str) -> dict[str, object]:
    """Writes one stem to `stems/<role>.opus` in the bundle and returns its manifest asset."""
    path = f"stems/{role}.opus"
    out = bundle / path
    out.parent.mkdir(exist_ok=True)
    partial = out.with_name(f"{out.name}.partial")
    ffmpeg(*PCM, "-i", "-", *OPUS, "-y", str(partial), stdin=np.asarray(audio, "<f4").tobytes())
    partial.replace(out)  # a failed run never leaves half a stem where a good one was
    return describe(bundle, path, "audio/ogg")


def describe(bundle: Path, path: str, mime_type: str) -> dict[str, object]:
    """The manifest asset of the bundle file at `path`."""
    out = bundle / path
    with out.open("rb") as f:
        sha256 = hashlib.file_digest(f, "sha256").hexdigest()
    return {"path": path, "mimeType": mime_type, "sizeBytes": out.stat().st_size, "sha256": sha256}


def load(separator: Any, model: str) -> None:
    try:
        separator.load_model(model)
    except SystemExit as err:  # audio-separator exits the process when a model fails to load
        raise RuntimeError(f"could not load {model}, see the log") from err


def separate(source: Path, bundle: Path, models: Path) -> dict[str, dict[str, object]]:
    """Separates `source` into stems in `bundle` and returns their manifest assets: two
    (instrumental and lead) when the lead and backing split fails."""
    from audio_separator.separator import Separator  # imports torch, so only once a job runs

    # A threshold of 1 keeps stems at the mix's level, so they still add up to the original.
    # fp16 halves the time on CUDA and MPS (same audio within 73 dB); the CPU stays on fp32.
    separator = Separator(
        model_file_dir=str(models),
        normalization_threshold=1.0,
        use_native_fp16=True,
        log_level=logging.WARNING,
    )
    log.info("separating %s on %s", source.name, separator.torch_device)
    start = time.perf_counter()
    load(separator, VOCALS_MODEL)
    mix = separator.separate_numpy(decode(source), MODEL_RATE)
    stems = {"instrumental": mix["Instrumental"]}
    log.info("pass 1 done after %.0fs", time.perf_counter() - start)
    try:
        load(separator, KARAOKE_MODEL)
        vocals = separator.separate_numpy(mix["Vocals"], MODEL_RATE)
        stems |= {"backing": vocals["Instrumental"], "lead": vocals["Vocals"]}
        log.info("pass 2 done after %.0fs", time.perf_counter() - start)
    except Exception:
        log.exception("lead/backing split failed, writing two stems")
        stems["lead"] = mix["Vocals"]  # two-stem bundles keep every vocal in `lead`
    return {role: encode(audio, bundle, role) for role, audio in stems.items()}
