# AI separator worker (`workers/ai-separator`)

Optional Python worker that upgrades a `.ksong` bundle into 3 stems and a pitch map (plan §4.2, §8.1, §11.1). Encore works without it; the Go core only schedules it.

Today it does the stems: 2-pass separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) into `instrumental`, `backing` and `lead`, so the player can turn the vocals down or off. F0 pitch extraction (`RMVPE`) comes later.

## Job flow with `core/ai`

1. `core/ai` keeps each upgrade as an `ai_upgrade` row in the `jobs` table (plan §12.4): `queued`, then `paused_party_active` while a song plays or a party room is open (the Smart Idle Queue), and `running` once the hub is idle or the host taps _Upgrade Now_.
2. When a job starts, `core/ai` hands the worker one job request: today by running the CLI as a local sidecar with the request on stdin; an HTTP job API for the container comes later.
3. The worker reads the bundle's `manifest.json`, decodes `assets.baseAudio`, separates it and writes the stems into the bundle as `stems/instrumental.opus`, `stems/backing.opus` and `stems/lead.opus`. It never rewrites `manifest.json`.
4. It prints the final state as one protocol `Job` object (`Job` in `packages/protocol/openapi.yaml`): `done` with the stems' manifest `assets` and `capabilities`, or `failed` with an `error`. `core/ai` stores that state and merges `assets` and `capabilities` into the song's manifest.

`JobState` in `src/ai_separator/job.py` mirrors those states, and a test checks them, and the song id pattern, against `packages/protocol`. The request shape lives here for now and moves into `packages/protocol` when `core/ai` gets its client.

### Job request

```json
{
  "id": "job-1",
  "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
  "bundlePath": "/library/Paper Lanterns.ksong"
}
```

`id` is the `jobs` row id, `songId` a ULID or lowercase UUID, `bundlePath` the absolute path of the bundle as the worker sees it (inside the container, a mounted library). Unknown fields are rejected. The bundle must hold a `manifest.json` whose `assets.baseAudio.path` stays inside the bundle; any format ffmpeg reads works.

```console
$ uv run --extra separator ai-separator request.json     # or `-` to read stdin
{"id": "job-1", "type": "ai_upgrade", "status": "done", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
 "assets": {"instrumental": {"path": "stems/instrumental.opus", "mimeType": "audio/ogg", "sizeBytes": 4213337, "sha256": "…"},
            "backing": {…}, "lead": {…}},
 "capabilities": {"hasThreeStems": true, "hasTwoStems": false}}
```

Exit codes: `0` done, `1` job failed (the `Job` on stdout says why), `2` invalid request (message on stderr). Logs and progress bars go to stderr.

### Stems

- Opus in Ogg (`audio/ogg`), 128 kbps, 48 kHz stereo, all three from the same 44.1 kHz separation so they stay sample-aligned for the mixer. Stems are not normalized, so they add back up to the original mix.
- If pass 2 fails (a download, the model, memory), the job still succeeds with two stems: `instrumental` and `lead`, which then holds all the vocals, and `hasTwoStems: true`. A job's stem roles replace all three stem entries in the manifest: drop `backing` when it is missing.
- Each stem is written to a `.partial` file first and renamed, so a failed run never leaves half a stem where a good one was.

## Models

[`audio-separator`](https://github.com/nomadkaraoke/python-audio-separator) (MIT) runs both models. It downloads each file on first use into `ENCORE_MODELS_DIR` (default `~/.cache/encore/models`; `/models` in the image, a volume) and checks it against the SHA-256 the package publishes. Later runs work offline.

| Pass | Model file                                                 | Split                         | Download |
| :--- | :--------------------------------------------------------- | :---------------------------- | -------: |
| 1    | `model_bs_roformer_ep_317_sdr_12.9755.ckpt` (viperx)       | instrumental / vocals         |   639 MB |
| 2    | `mel_band_roformer_karaoke_aufr33_viperx_sdr_10.1956.ckpt` | lead / backing, on the vocals |   913 MB |

About 1.55 GB in all, plus small YAML configs. Files come from audio-separator's GitHub release mirror, then the UVR model repository (`TRvlvr/model_repo`).

Weight licences: neither checkpoint ships a licence file from its authors (community releases by viperx and aufr33). Some mirrors label them MIT, others non-commercial. Encore never redistributes them: each install downloads them itself. Check the terms before any commercial use.

The worker uses CUDA when PyTorch sees an NVIDIA GPU, Apple Silicon (MPS) on a Mac, and the CPU otherwise, in float16 on the GPUs (twice as fast, same audio). On an Apple M5 Pro a 4:24 song takes about 4.5 minutes (267 s: pass 1 177 s, pass 2 83 s, encoding 7 s), and the first run adds about 45 s of model downloads. The CPU is far slower: in the image on 18 cores, 30 s of audio took 196 s, so a full song takes about half an hour. Weights are never committed (the root `.gitignore` drops `*.ckpt`, `*.pth`, `*.safetensors`, `*.onnx` and friends) and never baked into the image, so its build downloads no model.

## Commands

Run from `workers/ai-separator`. Needs [uv](https://docs.astral.sh/uv/) 0.13 and `ffmpeg` (with libopus) on `PATH`; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync --extra separator   # the ML stack (torch, audio-separator): only to run real jobs
uv run ruff check
uv run ruff format --check
uv run pytest
```

Plain `uv sync`, as CI runs it, leaves the ML stack out: tests replace the models with a fake, so they never import torch or download weights. They do run ffmpeg.

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026). audio-separator pins `beartype<0.19`, which cannot read 3.14 annotations, so `pyproject.toml` overrides it to `>=0.22`.

```bash
docker build -t encore-ai-separator .
docker run --rm -i -v encore-models:/models -v /path/to/library:/library encore-ai-separator - < request.json
```

The image runs the CLI as a non-root user, so the mounted library must be writable by uid 65532. It carries PyTorch with CUDA, as PyPI ships it for Linux: add `--gpus all` to use an NVIDIA GPU. That makes it big, about 6.5 GB, of which 5.4 GB is the CUDA stack. None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the root checks. CI runs it in a path-filtered AI worker workflow (`workers/ai-separator/**`, plan §11.3). Releases are tagged `ai-worker/vX.Y.Z`.
