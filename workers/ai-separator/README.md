# AI separator worker (`workers/ai-separator`)

Optional Python worker that upgrades a `.ksong` bundle into 3 stems and a pitch map (plan §4.2, §8.1, §11.1): 2-pass stem separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) and F0 pitch extraction (`RMVPE`). Encore works without it; the Go core only schedules it.

Today the worker is the contract and nothing else: it validates a job request, looks for installed models and reports the job as failed with `no models installed`. No ML dependencies, no weights.

## Job flow with `core/ai`

1. `core/ai` keeps each upgrade as an `ai_upgrade` row in the `jobs` table (plan §12.4): `queued`, then `paused_party_active` while a song plays or a party room is open (the Smart Idle Queue), and `running` once the hub is idle or the host taps _Upgrade Now_.
2. When a job starts, `core/ai` hands the worker one job request: today by running the CLI as a local sidecar with the request on stdin; an HTTP job API for the container comes later.
3. The worker loads its models from `ENCORE_MODELS_DIR`, separates `instrumental`, `backing` and `lead`, extracts the pitch map, writes them into the bundle and updates the manifest's `assets` and `capabilities`.
4. It prints the final state as one protocol `Job` object (`Job` in `packages/protocol/openapi.yaml`): `done`, or `failed` with an `error`. `core/ai` stores that state and rescans the bundle.

`JobState` in `src/ai_separator/job.py` mirrors those states, and a test checks them, and the song id pattern, against `packages/protocol`. The request shape lives here for now and moves into `packages/protocol` when `core/ai` gets its client.

### Job request

```json
{
  "id": "job-1",
  "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
  "bundlePath": "/library/Paper Lanterns.ksong"
}
```

`id` is the `jobs` row id, `songId` a ULID or lowercase UUID, `bundlePath` the absolute path of the bundle as the worker sees it (inside the container, a mounted library). Unknown fields are rejected.

```console
$ uv run ai-separator request.json     # or `-` to read stdin
{"id": "job-1", "type": "ai_upgrade", "status": "failed", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC", "error": "no models installed in /Users/me/.cache/encore/models"}
```

Exit codes: `0` done, `1` job failed (the `Job` on stdout says why), `2` invalid request (message on stderr).

## Models

Weights download at runtime into `ENCORE_MODELS_DIR` (default `~/.cache/encore/models`; `/models` in the image, a volume). They are never committed (the root `.gitignore` drops `*.ckpt`, `*.pth`, `*.safetensors`, `*.onnx` and friends) and never baked into the image, so the image stays small and its build downloads nothing.

## Commands

Run from `workers/ai-separator`. Needs [uv](https://docs.astral.sh/uv/) 0.13; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync
uv run ruff check
uv run ruff format --check
uv run pytest
```

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026).

```bash
docker build -t encore-ai-separator .
docker run --rm -i -v encore-models:/models encore-ai-separator - < request.json
```

The image runs the CLI as a non-root user. None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the root checks. CI runs it in a path-filtered AI worker workflow (`workers/ai-separator/**`, plan §11.3). Releases are tagged `ai-worker/vX.Y.Z`.
