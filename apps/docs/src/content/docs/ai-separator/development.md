---
title: Development
description: Work on ai-separator from the checkout, its tests, its accuracy check and its Python pin.
sidebar:
  label: Development
  order: 6
---

The CLI lives in [`tools/ai-separator`](https://github.com/tbdsux/encore/tree/main/tools/ai-separator), a uv project. Run these from there. It needs [uv](https://docs.astral.sh/uv/) 0.13 and `ffmpeg` (with libopus) on `PATH`; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync --extra separator   # the ML stack (torch, audio-separator, torchaudio, uroman): only for real runs
uv run ai-separator --resync /path/to/library
uv run ruff check
uv run ruff format --check
uv run pytest
docker build -t encore-ai-separator .
```

## Tests

Plain `uv sync`, as CI runs it, leaves the ML stack out: tests replace the models with a fake, so they never import torch or download weights. They do run ffmpeg, and check every manifest they write against [`manifest.schema.json`](https://github.com/tbdsux/encore/blob/main/packages/protocol/schemas/manifest.schema.json).

## Accuracy

```bash
uv run --extra separator pytest -m accuracy
```

Measures [word sync](/ai-separator/word-sync/) on real songs: it re-aligns the bundles in `~/.cache/encore/golden/bundles` (bundles re-synced with the CLI; they hold lyrics, so they stay out of git) and fails when one aligns more than a line fewer than its count in `tests/accuracy/baseline.json`.

## Python version

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026). audio-separator pins `beartype<0.19`, which cannot read 3.14 annotations, so `pyproject.toml` overrides it to `>=0.22`.

## CI and releases

None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the [root checks](/contributing/development/#commands). CI runs it in the path-filtered `ai-separator.yml` workflow (`tools/ai-separator/**`), which also builds the image. Releases are tagged `ai-separator/vX.Y.Z`.

The tool shares only the `.ksong` format with the rest of Encore: it reads and writes bundles on disk and never talks to Encore, so it could move to its own repository.
