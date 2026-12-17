---
title: Quick start
description: Install Encore's toolchain and run the web app, the server or the desktop app.
sidebar:
  order: 1
---

Encore is a self-hosted karaoke ecosystem: one pure-Go core, one web UI, and native apps for phones and TVs, all playing an open [`.ksong`](/reference/ksong/) song format. You run it from a checkout of the repository.

## Prerequisites

Versions are pinned in [`mise.toml`](https://github.com/tbdsux/encore/blob/main/mise.toml). With [mise](https://mise.jdx.dev) installed, run `mise install`; otherwise install them by hand:

- Bun 1.4 and Node.js 24 (JS/TS tooling)
- Go 1.27 and [golangci-lint](https://golangci-lint.run) 2 (core, server, desktop)
- uv 0.13 and Python 3.14 (the ksong toolkit only; `uv sync` installs that Python if missing)
- Optional, for the Go server and the desktop app: [ffmpeg](https://ffmpeg.org) (its `ffprobe` reads your music folders), on `PATH` or in Homebrew's folders (`brew install ffmpeg`), and the [ksong toolkit](/ksong/) to get songs and add stems and word sync
- Xcode 27 with Swift 6.4 (Apple apps only), Android Studio (Android apps only, from Phase 3)

## Install

```bash
bun install
```

Installs dependencies and the git hooks.

## Run it

```bash
ENCORE_LIBRARY_DIR=~/Music bun run dev
```

Starts the web app at http://localhost:3000 and the Go server on http://localhost:8080 with your music folder; add more in the app's [Music folders](/guides/library/#music-folders). The routes are:

| Route     | Screen                                           |
| :-------- | :----------------------------------------------- |
| `/`       | Controller, for the host                         |
| `/stage`  | [Stage display](/guides/party-room/), for the TV |
| `/remote` | [Guest remote](/guides/party-room/), for phones  |
| `/design` | Component and token showcase                     |

With no server running, the web app shows a demo library without audio. With one, the Controller plays real songs: pick one from the library and it starts; songs added after that wait in the queue. Key and tempo change independently.

To run Encore for real rather than for development, build the [server](/start/server/) or the [desktop app](/start/desktop/). Encore plays what is in its music folders; to get songs into one, use the [ksong toolkit](/ksong/get/).
