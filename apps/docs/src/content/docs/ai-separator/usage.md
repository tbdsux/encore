---
title: Running it
description: ai-separator's arguments, --resync, its output and exit codes, and the Docker image.
sidebar:
  order: 2
---

```text
ai-separator [--resync] PATH...
ai-separator --check [--download]
```

```console
$ ai-separator ~/Music/Karaoke
Zip Song.ksong: skipped, only .ksong folder bundles can be upgraded
Night Bus.ksong: skipped, done
Old Hits/Tin Roofs.ksong: 2 stems (The lead and backing split failed; this song has two stems.)
Paper Lanterns.ksong: 3 stems, 31 of 34 lines word-synced
```

## What it runs on

**PATH** is a `.ksong` folder bundle, or any folder, which is searched for `*.ksong` folders.

- Hidden folders (Encore's `.encore-trash` and `.saving-*` among them) are not searched, nor are bundles searched for bundles.
- Zip bundles and loose files (an `.mp3` with its `.lrc`, say) are skipped with a note: only folder bundles can be upgraded. Unpack a zip bundle into a folder first.
- Bundles run one at a time.

## Without `--resync`

A bundle that is done is skipped: its stems are intact (listed in the manifest with `instrumental` and `lead` among them, each file there with its `sha256`) and its `lyrics.json` is not line-timed (word-timed already, plain, or none).

Any other bundle is separated, unless its stems are intact, and then its line-timed lyrics are aligned.

## `--resync`

Aligns the lyrics again in every bundle, from the source line timing ([word sync](/ai-separator/word-sync/)), word-timed lyrics with no `lyrics.line.json` included. It separates only when a stem is missing or changed, so it takes about 30 s a song.

Run it after nudging a song's lyrics in Encore, after picking other lyrics in the Review sheet ([fixing a song](/guides/fixing-a-song/)), or when a run said the lyrics changed during it:

```bash
ai-separator --resync ~/Music/"Artist - Title.ksong"
```

## Output and exit codes

One summary line per bundle on stdout: the stems it has, how many lines were word-synced, and the run's warnings in parentheses; `skipped, done`; or `failed: ` and why. Logs and progress bars go to stderr.

| Exit code | Meaning                                                               |
| :-------- | :-------------------------------------------------------------------- |
| `0`       | Every bundle succeeded or was skipped                                 |
| `1`       | At least one bundle failed (the others still ran)                     |
| `2`       | Bad arguments (a PATH that does not exist), or no folder bundle found |

## With Encore running

Leave Encore running or not: the run re-reads `manifest.json` right before it writes it, and keeps what Encore changed meanwhile ([what it writes](/ai-separator/output/)).

## Without installing

From the checkout, `uv run --extra separator ai-separator ~/Music` runs it without installing ([development](/ai-separator/development/)).

## Docker

```bash
docker build -t encore-ai-separator tools/ai-separator
docker run --rm -v encore-models:/models -v /path/to/library:/library encore-ai-separator /library
```

- The image runs the CLI as a non-root user, so the mounted library must be writable by uid 65532.
- Models download into the `encore-models` volume on the first run, never into the image.
- The image carries PyTorch with CUDA, as PyPI ships it for Linux: add `--gpus all` to use an NVIDIA GPU. That makes it big, about 6.5 GB, of which 5.4 GB is the CUDA stack.
