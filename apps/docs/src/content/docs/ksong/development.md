---
title: Development
description: Work on ksong from the checkout, its tests, its network and accuracy checks, and its Python pin.
sidebar:
  label: Development
  order: 8
---

ksong lives in [`tools/ksong`](https://github.com/tbdsux/encore/tree/main/tools/ksong), a uv project. Run these from there. It needs [uv](https://docs.astral.sh/uv/) 0.13 and `ffmpeg` (with libopus) on `PATH`; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync                     # get, uploads, packs and the tests
uv sync --extra separator   # plus the ML stack (torch, audio-separator, torchaudio, uroman): for real separate runs
uv run ksong get --into /path/to/library "Toto - Africa"
uv run ksong separate --resync /path/to/library
uv run ruff check
uv run ruff format --check
uv run pytest
docker build -t encore-ksong .
```

## Layout

| Module                                | What it does                                                                                   |
| :------------------------------------ | :--------------------------------------------------------------------------------------------- |
| `cli.py`                              | The `ksong` command and its subcommands; `separate`'s run over bundles                         |
| `get.py`                              | `get`, `uploads` and `covers`: a song's recordings, its upload, skips and twins, replacing     |
| `lrclib.py`                           | LRCLIB's API, records grouped by recording, the lyrics that suit an upload                     |
| `rank.py`                             | Which uploads are a song's original recording, best first, and the folding that compares names |
| `youtube.py`                          | yt-dlp as a library: flat searches, an upload's details, audio and thumbnail; its errors       |
| `lyrics.py`                           | LRC and LRCLIB lyricsfiles as lyrics documents                                                 |
| `save.py`                             | A fetched song as a bundle, written under `.saving-*`                                          |
| `pack.py`, `packs/*.json`             | The curated packs and pack files                                                               |
| `separate.py`, `align.py`, `check.py` | Stem separation, word sync and `check`                                                         |

## Dependencies

`ksong get` needs only the default dependencies: yt-dlp (as a Python library), PyYAML (LRCLIB's word-timed lyricsfiles) and NumPy. `ksong separate` needs the `separator` extra too.

yt-dlp is pinned in `uv.lock` like everything else. YouTube changes often break older versions, so update it when gets start failing with "it may need updating":

```bash
uv lock --upgrade-package yt-dlp
bun run ksong:install          # from the repository root
```

## Tests

Plain `uv sync`, as CI runs it, leaves the ML stack out, and the tests reach no network:

- They replace the models with a fake, so they never import torch or download weights.
- They replace LRCLIB with a local server or a fake, and YouTube with fakes, so they never call yt-dlp.
- They do run ffmpeg, and check every manifest and lyrics file they write against [`packages/protocol/schemas`](https://github.com/tbdsux/encore/tree/main/packages/protocol/schemas).

`tests/fixtures/resolves.json` records how every curated song resolved against the live LRCLIB and YouTube: metadata only, with any lyrics in upload titles redacted. `test_pick_upload_on_recorded_searches` replays it, so a ranking change that picks another upload for any of them fails.

## Network and accuracy

Two kinds of tests run only when asked:

```bash
uv run pytest -m network
uv run --extra separator pytest -m accuracy
```

- **Network** resolves every curated song against the live LRCLIB (one request a second) and YouTube, without downloading, and writes `tests/fixtures/resolves.json` again (about 15 minutes). Review its diff before committing it.
- **Accuracy** measures [word sync](/ksong/word-sync/) on real songs: it re-aligns the bundles in `~/.cache/encore/golden/bundles` (bundles re-synced with `ksong separate`; they hold lyrics, so they stay out of git) and fails when one aligns more than a line fewer than its count in `tests/accuracy/baseline.json`.

## Python version

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026). audio-separator pins `beartype<0.19`, which cannot read 3.14 annotations, so `pyproject.toml` overrides it to `>=0.22`.

## CI and releases

None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the [root checks](/contributing/development/#commands). CI runs it in the path-filtered `ksong.yml` workflow (`tools/ksong/**`, and `packages/protocol/**` for the schemas), which also builds the image. Releases are tagged `ksong/vX.Y.Z`.

ksong shares only the `.ksong` format with the rest of Encore: it reads and writes bundles on disk and never talks to Encore, so it could move to its own repository.
