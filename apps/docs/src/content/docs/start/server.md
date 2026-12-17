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

| Flag                     | Environment                          | Default  | What it sets                                                 |
| :----------------------- | :----------------------------------- | :------- | :----------------------------------------------------------- |
| `-addr`                  | `ENCORE_ADDR`                        | `:8080`  | The address to listen on                                     |
| `-data-dir`              | `ENCORE_DATA_DIR`                    | `./data` | Where the SQLite library index and fetched online audio live |
| `-library-dir`           | `ENCORE_LIBRARY_DIR`                 |          | The music folder, which it keeps scanning                    |
| `-tls-cert` / `-tls-key` | `ENCORE_TLS_CERT` / `ENCORE_TLS_KEY` |          | Together, serve HTTPS ([LAN playback](/guides/lan-https/))   |

It adds Homebrew's folders and `~/.local/bin` to its `PATH`, so a server started by launchd or systemd still finds `ffmpeg` and `yt-dlp`.

`bun run --cwd apps/server dev` runs it with `go run` for development; without a copied web build it serves the API only, and the web dev server provides the UI.

## Docker

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker run -p 8080:8080 -v encore-data:/data encore-server
```

The image builds everything from source (Bun for the web app, Go for the binary) and runs it as a non-root user on distroless; `--build-arg VERSION=1.2.3` sets the version `/api/v1/system/info` reports.

:::caution
The image has no ffmpeg or yt-dlp yet, so it cannot scan a music folder or search online.
:::
