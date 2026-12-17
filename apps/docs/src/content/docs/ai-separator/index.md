---
title: ai-separator
description: The standalone CLI that adds stems and word-synced lyrics to .ksong bundles, and how to install it.
sidebar:
  label: Overview
  order: 1
---

ai-separator is a standalone Python CLI that adds stems and word-synced lyrics to Encore's [`.ksong`](/reference/ksong/) folder bundles, in place. Encore plays songs; splitting them and timing their words is this tool's job. Encore works without it and never runs it.

- **Stems:** a 2-pass separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) into `instrumental`, `backing` and `lead`, so the player can turn the vocals down or off.
- **Word sync:** for line-timed lyrics (LRCLIB's), it times each word against the vocal stems, so the sweep follows the singer ([how](/ai-separator/word-sync/)).

Pitch extraction (`RMVPE`) comes later.

## How Encore picks it up

You point the CLI at your music folder; it writes into each bundle and updates its `manifest.json`. Whether Encore is running or not, it picks each finished song up at its next rescan (within 10 seconds, since it indexes a folder bundle again whenever its `manifest.json` changes):

- the mixer gets its stem sliders;
- the lyrics sweep word by word;
- a song whose words mostly failed to align shows **Needs review** ([fixing a song](/guides/fixing-a-song/)).

Songs saved by **Get** ([the Catalog](/guides/catalog/)) and **Save offline** ([online tracks](/guides/library/#online)) are folder bundles, ready for it.

## Install

From the repository root, with [uv](https://docs.astral.sh/uv/) (`brew install uv`) and an `ffmpeg` built with libopus (Homebrew's) on `PATH`:

```bash
bun run separator:install          # or: bun run separator:install <dir>
```

[`scripts/ai-separator-install.sh`](https://github.com/tbdsux/encore/blob/main/scripts/ai-separator-install.sh) installs the CLI and its ML stack into its own environment, `${XDG_DATA_HOME:-~/.local/share}/ai-separator` unless you name another folder, and links `~/.local/bin/ai-separator` to it (add `~/.local/bin` to your `PATH` if it is not there). It then runs `--check --download`, which fetches any missing model (about 2.8 GB, see [Models](/ai-separator/models/)). Run it again after pulling changes to the CLI.

:::note[Upgrading from the in-app AI worker]
Encore used to run this tool itself, from `~/Library/Application Support/Encore/ai-worker` on macOS or `${XDG_CONFIG_HOME:-~/.config}/Encore/ai-worker` on Linux. It no longer does: the install script says when it finds that old install, which you can delete.
:::

## Check the install

```console
$ ai-separator --check            # add --download to fetch missing models now
{"ok": true, "device": "mps", "modelsMissing": false}
```

One JSON line on stdout, logs on stderr; exit code `0` when `ok`, `1` otherwise.

- It checks that torch, torchaudio, audio-separator and uroman import, that `ffmpeg` is on `PATH` and lists the `libopus` encoder, and whether the three model files are in `ENCORE_MODELS_DIR`.
- `device` is where runs happen: `cuda`, `mps` or `cpu` (also `cpu` when torch does not load).
- Missing models are no failure: `modelsMissing: true` means the first run downloads them. `--download` fetches them now, through the same code a run uses, and fails only when that download fails.
- When not `ok`, `error` is one sentence: what is wrong and how to fix it.

## Run it

```bash
ai-separator ~/Music
```

Goes through the folder bundles in your music folder one at a time, then prints one line per song. Songs it already did are skipped, so run it again after getting more. [Running it](/ai-separator/usage/) covers its arguments, `--resync`, its output and Docker.
