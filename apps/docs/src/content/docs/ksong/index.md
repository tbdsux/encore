---
title: ksong
description: The standalone toolkit that gets songs as .ksong bundles and adds stems and word-synced lyrics to them, and how to install it.
sidebar:
  label: Overview
  order: 1
---

ksong is a standalone Python toolkit that gets and prepares songs for Encore as [`.ksong`](/reference/ksong/) folder bundles. Encore is a player: it plays what is in its music folders. Everything that fetches or prepares music happens in ksong, outside the app, and Encore works without it.

| Command          | What it does                                                                                                                                                  |
| :--------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `ksong get`      | Fetches songs into a music folder: the YouTube upload of each song's original recording and LRCLIB's synced lyrics timed to it ([getting songs](/ksong/get/)) |
| `ksong uploads`  | Lists the uploads a get would try for a song, best first                                                                                                      |
| `ksong packs`    | Lists the curated song packs, or the songs of one ([packs](/ksong/packs/))                                                                                    |
| `ksong separate` | Adds stems and word-synced lyrics to bundles, in place ([word sync](/ksong/word-sync/))                                                                       |
| `ksong covers`   | Adds covers to bundles saved without one ([covers](/ksong/usage/#ksong-covers))                                                                               |
| `ksong check`    | Says whether this install can run                                                                                                                             |

- **Songs:** `ksong get` saves a song Encore plays right away, with line-timed lyrics: by name, from a curated pack or a pack file, from one LRCLIB record, or from one upload you pick.
- **Stems:** `ksong separate` runs a 2-pass separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) into `instrumental`, `backing` and `lead`, so the player can turn the vocals down or off.
- **Word sync:** for line-timed lyrics (LRCLIB's), `ksong separate` then times each word against the vocal stems, so the sweep follows the singer.

Pitch extraction (`RMVPE`) comes later.

## How Encore picks it up

Point ksong at one of Encore's [music folders](/guides/library/#music-folders) (an external drive's too). Whether Encore is running or not, it picks up each bundle ksong writes or changes at its next rescan, within 10 seconds (it indexes a folder bundle again whenever its `manifest.json` changes):

- a song `ksong get` saved shows in the library and plays with line-timed lyrics;
- after `ksong separate`, the mixer gets its stem sliders and the lyrics sweep word by word;
- a song whose words mostly failed to align shows **Needs review** ([fixing a song](/guides/fixing-a-song/)).

Encore still fixes lyrics itself (**Try other lyrics**, **Use my .lrc**, **Looks good**, and the timing nudge it keeps in the manifest as `lyricOffsetMs`); `ksong separate --resync` times the words again after such a fix.

## Install

From the repository root, with [uv](https://docs.astral.sh/uv/) (`brew install uv`) and an `ffmpeg` built with libopus (Homebrew's) on `PATH`:

```bash
bun run ksong:install          # or: bun run ksong:install <dir>
```

[`scripts/ksong-install.sh`](https://github.com/tbdsux/encore/blob/main/scripts/ksong-install.sh) installs ksong, yt-dlp and the ML stack into their own environment, `${XDG_DATA_HOME:-~/.local/share}/ksong` unless you name another folder, and links `~/.local/bin/ksong` to it (add `~/.local/bin` to your `PATH` if it is not there). It then runs `ksong check --download`, which fetches any missing model (about 2.8 GB, see [models](/ksong/models/)). Run it again after pulling changes to ksong.

:::note[Upgrading from ai-separator]
ksong replaces the ai-separator CLI: `ai-separator PATH...` is now `ksong separate PATH...`, and `ai-separator --check` is `ksong check`. The install script says when it finds the old install (`~/.local/share/ai-separator` and its `~/.local/bin/ai-separator` link), or the AI worker Encore once ran itself (`~/Library/Application Support/Encore/ai-worker` on macOS, `${XDG_CONFIG_HOME:-~/.config}/Encore/ai-worker` on Linux). It never deletes them; you can.
:::

## Check the install

```console
$ ksong check            # add --download to fetch missing models now
{"ok": true, "device": "mps", "modelsMissing": false, "ytDlp": "2026.12.12"}
```

One JSON line on stdout, logs on stderr; exit code `0` when `ok`, `1` otherwise.

- It checks that torch, torchaudio, audio-separator, uroman and yt-dlp import, that `ffmpeg` is on `PATH` and lists the `libopus` encoder, and whether the three model files are in `ENCORE_MODELS_DIR`.
- `device` is where separation runs: `cuda`, `mps` or `cpu` (also `cpu` when torch does not load).
- `ytDlp` is the version of yt-dlp `ksong get` runs, `null` when it does not load.
- Missing models are no failure: `modelsMissing: true` means the first run downloads them. `--download` fetches them now, through the same code a run uses, and fails only when that download fails.
- When not `ok`, `error` is one sentence: what is wrong and how to fix it.

## Run it

```bash
ksong get --into ~/Music --pack 80s
ksong separate ~/Music
```

The first gets the 80s pack into your music folder, one song a second, skipping songs it has. The second goes through the folder bundles there one at a time, skipping songs it already did, so run both again after getting more. [Running it](/ksong/usage/) covers every command's arguments, output and exit codes, and Docker.
