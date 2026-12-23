---
title: The server
description: Build and run encore-server, its flags, and the Docker image.
sidebar:
  order: 2
---

`encore-server` is a static Go binary that serves the web app and the `/api/v1` REST API on one port.

## Build and run

```bash
bun run build --filter=@encore/server
./apps/server/bin/encore-server
```

Builds the web app, copies `apps/web/dist/client` into `apps/server/web` and compiles a static `CGO_ENABLED=0` binary that serves the app and `/api/v1` on `:8080`.

## Flags

| Flag                     | Environment                          | Default  | What it sets                                                                                  |
| :----------------------- | :----------------------------------- | :------- | :-------------------------------------------------------------------------------------------- |
| `-addr`                  | `ENCORE_ADDR`                        | `:8080`  | The address to listen on                                                                      |
| `-data-dir`              | `ENCORE_DATA_DIR`                    | `./data` | Where the SQLite library index and the audio of video songs live                              |
| `-library-dir`           | `ENCORE_LIBRARY_DIR`                 |          | A music folder to scan; repeat the flag, or list paths like `PATH` does, for several (pinned) |
| `-tls-cert` / `-tls-key` | `ENCORE_TLS_CERT` / `ENCORE_TLS_KEY` |          | Together, serve HTTPS ([LAN playback](/guides/lan-https/))                                    |

```bash
./apps/server/bin/encore-server -library-dir ~/Music -library-dir /Volumes/Karaoke
ENCORE_LIBRARY_DIR=~/Music:/Volumes/Karaoke ./apps/server/bin/encore-server
```

Folders given this way show first in the app's [Music folders](/guides/library/#music-folders), marked **Set at startup**, and can't be removed there, since they would come back at the next start. Folders added in the app are kept in the library index. Without any, the server starts with an empty library and logs how to add one.

It adds Homebrew's folders to its `PATH`, so a server started by launchd or systemd still finds `ffmpeg`. It downloads nothing: the [ksong toolkit](/ksong/) gets songs into a music folder.

`bun run --cwd apps/server dev` runs it with `go run` for development; without a copied web build it serves the API only, and the web dev server provides the UI.

## Docker

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker run -p 8080:8080 -v encore-data:/data -v ~/Music:/music -e ENCORE_LIBRARY_DIR=/music encore-server
```

The image builds everything from source (Bun for the web app, Go for the binary) and runs it as a non-root user on Alpine, with the `ffmpeg` it scans music folders with; `--build-arg VERSION=1.2.3` sets the version `/api/v1/system/info` reports.

- **Music:** mount each music folder and name it in `ENCORE_LIBRARY_DIR`, a path list for several: `-v ~/Music:/music -v /mnt/karaoke:/karaoke -e ENCORE_LIBRARY_DIR=/music:/karaoke`.
- **Lyric fixes:** Encore saves lyric fixes and timing into your `.ksong` bundles, and moves removed ones to `.encore-trash`. On Linux, add `--user "$(id -u):$(id -g)"` so it may; without it, or with a folder mounted read-only (`:ro`), it only plays them.
- **Data:** the `encore-data` volume keeps the library index, covers and the audio of video songs.
