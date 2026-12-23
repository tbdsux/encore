---
title: The desktop app
description: Install the desktop app, run and package it from source, and where it keeps its data and logs.
sidebar:
  order: 3
---

The desktop app wraps the Go core and the web app in one [MyGo](https://mygo.run) window. It runs on macOS 13 or later, on Apple silicon and Intel; Windows and Linux builds are not made yet.

## Install

Releases of the app are the ones tagged `desktop/v…` on the [releases page](https://github.com/tbdsux/encore/releases).

1. Download `encore-<version>.dmg`, open it and drag Encore to Applications.
2. Install [ffmpeg](https://ffmpeg.org), which Encore reads your music with: `brew install ffmpeg`. The Library says so while it is missing.

:::note[macOS blocks the app?]
A release whose notes say Apple has not notarized it is blocked the first time. Open it once, then choose **Open Anyway** in **System Settings > Privacy & Security**.
:::

## Develop

```bash
bun run --cwd apps/desktop dev
```

Runs the app with live reload: it starts the web dev server and loads http://localhost:3000, whose proxy sends `/api` to the Go server, so run `bun run --cwd apps/server dev` too for live data.

## Package

```bash
bun run build --filter=@encore/desktop
```

Packages the app into `apps/desktop/build/<os>-<arch>/`, with the web build embedded and served together with the core API from `mygo://localhost/`. For a disk image that runs on both kinds of Mac, as releases have:

```bash
bun run build --filter=@encore/web
bun run --cwd apps/desktop package
```

## How it runs

- **Music folders:** the built app keeps its library index in its user data folder. The folder button in the Library panel opens [Music folders](/guides/library/#music-folders), where **Add folder** picks one with the system's folder dialog; it keeps scanning every folder while it runs. A music folder chosen in an older version is carried over the first time it starts.
- **Tools:** it finds `ffmpeg` on `PATH` or in Homebrew's folders, even when opened from the Finder. It downloads nothing: the [ksong toolkit](/ksong/) gets songs into a music folder.
- **Logs:** it logs to `~/Library/Logs/Encore/encore.log` (on Linux, `logs/encore.log` in its user data folder) as well as to stderr, and empties that file at startup once it is over 5 MB.
- **Phones:** it serves the [party room](/guides/party-room/) to phones on port 8080 of every interface (another free port when that one is taken).
- **One copy:** opening Encore again brings its window back rather than starting a second copy. Closing its window quits it.
