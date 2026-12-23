---
title: Running it
description: ksong's commands and arguments, separate --resync, output and exit codes, and the Docker image.
sidebar:
  order: 2
---

```text
ksong get --into DIR [--replace] [SONG...] [--pack NAME_OR_FILE...] [--lrclib ID...]
ksong get --into DIR [--replace] --youtube URL SONG
ksong uploads SONG
ksong packs [NAME_OR_FILE]
ksong separate [--resync] PATH...
ksong covers PATH...
ksong check [--download]
```

A **SONG** is `"Artist - Title"`, split at the first `-`. [Getting songs](/ksong/get/) covers `get` and `uploads`, [packs](/ksong/packs/) covers `packs` and pack files, and [the overview](/ksong/#check-the-install) covers `check`.

## Output and exit codes

Every command prints one summary line per song or bundle on stdout; logs and progress bars go to stderr.

```console
$ ksong get --into ~/Music/Karaoke "Toto - Africa" "a-ha - Take On Me"
Toto - Africa: saved Toto - Africa [Kb7lAMjFuA0].ksong, line-timed lyrics (LRCLIB 8136230)
a-ha - Take On Me: skipped, in the folder already as a-ha - Take On Me [djV11Xbc914].ksong
$ ksong separate ~/Music/Karaoke
Zip Song.ksong: skipped, only .ksong folder bundles can be upgraded
Night Bus.ksong: skipped, done
Old Hits/Tin Roofs.ksong: 2 stems (The lead and backing split failed; this song has two stems.)
Paper Lanterns.ksong: 3 stems, 31 of 34 lines word-synced
```

| Exit code | Meaning                                                                                                                                                  |
| :-------- | :------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`       | Every song or bundle succeeded or was skipped                                                                                                            |
| `1`       | At least one failed (the others still ran)                                                                                                               |
| `2`       | Bad arguments: a folder, path or pack that does not exist, a bad pack file, a SONG without `-`; for `separate` and `covers`, also no folder bundle found |

## `ksong separate`

**PATH** is a `.ksong` folder bundle, or any folder, which is searched for `*.ksong` folders.

- Hidden folders (Encore's `.encore-trash` and `.saving-*` among them) are not searched, nor are bundles searched for bundles.
- Zip bundles and loose files (an `.mp3` with its `.lrc`, say) are skipped with a note: only folder bundles can be upgraded. Unpack a zip bundle into a folder first.
- Bundles run one at a time. Each summary line has the stems the bundle has, how many lines were word-synced, and the run's warnings in parentheses; `skipped, done`; or `failed: ` and why.

### Without `--resync`

A bundle that is done is skipped: its stems are intact (listed in the manifest with `instrumental` and `lead` among them, each file there with its `sha256`) and its `lyrics.json` is not line-timed (word-timed already, plain, or none).

Any other bundle is separated, unless its stems are intact, and then its line-timed lyrics are aligned.

### `--resync`

Aligns the lyrics again in every bundle, from the source line timing ([word sync](/ksong/word-sync/)), word-timed lyrics with no `lyrics.line.json` included. It separates only when a stem is missing or changed, so it takes about 30 s a song.

Run it after nudging a song's lyrics in Encore, after picking other lyrics in the Review sheet ([fixing a song](/guides/fixing-a-song/)), or when a run said the lyrics changed during it:

```bash
ksong separate --resync ~/Music/"Artist - Title.ksong"
```

### With Encore running

Leave Encore running or not: the run re-reads `manifest.json` right before it writes it, and keeps what Encore changed meanwhile ([what it writes](/ksong/output/)).

## `ksong covers`

`ksong get` saves each song with its upload's thumbnail as the cover. `ksong covers` adds one to the folder bundles that have none, such as those saved by an older ksong, without downloading their audio again:

```console
$ ksong covers ~/Music/Karaoke
Night Bus.ksong: skipped, has a cover
Paper Lanterns.ksong: added its cover
Tin Roofs.ksong: skipped, not from a YouTube upload
```

**PATH** is what it is for `ksong separate`. It fetches one thumbnail a second.

## Without installing

From the checkout, `uv run ksong get ...` runs `get`, `uploads` and `packs` without installing, and `uv run --extra separator ksong separate ~/Music` runs `separate` ([development](/ksong/development/)).

## Docker

```bash
docker build -t encore-ksong tools/ksong
docker run --rm -v encore-models:/models -v /path/to/library:/library encore-ksong separate /library
docker run --rm -v /path/to/library:/library encore-ksong get --into /library --pack 80s
```

- The image runs ksong as a non-root user, so the mounted library must be writable by uid 65532.
- Models download into the `encore-models` volume on the first run, never into the image.
- The image carries PyTorch with CUDA, as PyPI ships it for Linux: add `--gpus all` to use an NVIDIA GPU. That makes it big, about 6.5 GB, of which 5.4 GB is the CUDA stack.
