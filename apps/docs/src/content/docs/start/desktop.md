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

- **Music folders:** the built app keeps its library index in its user data folder. The folder button in the Library panel opens [Music folders](/guides/library/#music-folders), where **Add folder** picks one with the system's folder dialog; it keeps scanning every folder while it runs. A music folder chosen in an older version is carried over the first time it starts.
- **Tools:** it finds `ffmpeg` on `PATH` or in Homebrew's folders, even when opened from the Finder. It downloads nothing: the [ksong toolkit](/ksong/) gets songs into a music folder.
- **Logs:** it logs to `~/Library/Logs/Encore/encore.log` (on Linux, `logs/encore.log` in its user data folder) as well as to stderr, and empties that file at startup once it is over 5 MB.
- **Phones:** it serves the [party room](/guides/party-room/) to phones on port 8080 of every interface (another free port when that one is taken).
- **One copy:** opening Encore again brings its window back rather than starting a second copy. Closing its window quits it.
