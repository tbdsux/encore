---
title: The desktop app
description: Run and package the MyGo desktop app, where it keeps its data and logs.
sidebar:
  order: 3
---

The desktop app wraps the Go core and the web app in one [MyGo](https://mygo.run) window.

## Develop

```bash
bun run --cwd apps/desktop dev
```

Runs the app with live reload: it starts the web dev server and loads http://localhost:3000, whose proxy sends `/api` to the Go server, so run `bun run --cwd apps/server dev` too for live data.

## Package

```bash
bun run build --filter=@encore/desktop
```

Packages the app into `apps/desktop/build/<os>-<arch>/`, with the web build embedded and served together with the core API from `mygo://localhost/`.

## How it runs

- **Music folder:** the built app keeps its library index in its user data folder; the folder button in the Library panel picks the music folder, which it keeps scanning while it runs.
- **Tools:** it finds `ffmpeg` and `yt-dlp` on `PATH` or in Homebrew's folders, even when opened from the Finder, and picks up a `yt-dlp` installed while it runs.
- **Logs:** it logs to `~/Library/Logs/Encore/encore.log` (on Linux, `logs/encore.log` in its user data folder) as well as to stderr, and empties that file at startup once it is over 5 MB.
- **Phones:** it serves the [party room](/guides/party-room/) to phones on port 8080 of every interface (another free port when that one is taken).
- **One copy:** opening Encore again brings its window back rather than starting a second copy. While [Catalog fetches](/guides/catalog/#the-job-queue) wait or run, it keeps the computer awake and keeps running after its window closes.
