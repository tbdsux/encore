# Encore

A self-hosted, open-source karaoke ecosystem: one pure-Go core, one web UI, and native apps for phones and TVs, all playing an open `.ksong` song format.

The full architecture lives in [plan.md](plan.md).

## Layout

Polyglot monorepo (plan §11.1). Phase is the roadmap phase (plan §10) in which each directory's feature work lands.

| Path                    | Stack                              | Role                                                                  | Phase |
| :---------------------- | :--------------------------------- | :-------------------------------------------------------------------- | :---- |
| `core/`                 | Go (`CGO_ENABLED=0`)               | Shared backend library for `apps/server` and `apps/desktop`           | 1     |
| `core/library/`         | Go                                 | Folder watcher, `.ksong` reader/writer, legacy importers              | 1     |
| `core/index/`           | Go + `modernc.org/sqlite`          | FTS5 search index, playlists, history, sync manifest                  | 1     |
| `core/lyrics/`          | Go                                 | Tag and sidecar lyric parsers, LRCLIB client and mirror               | 1     |
| `core/sources/`         | Go                                 | Media source connectors, `yt-dlp` adapter, stream proxy, downloader   | 1     |
| `core/api/`             | Go                                 | `/api/v1` REST, byte-range streaming, WebSocket handler, mDNS         | 1     |
| `core/party/`           | Go                                 | Party rooms, singer rotation, guest tokens, host PIN                  | 2     |
| `core/ai/`              | Go                                 | Idle-queue scheduler and client for the AI worker                     | 3     |
| `apps/web/`             | TanStack Start (SPA + PWA)         | The single React frontend: player, guest remote, stage, editor        | 1     |
| `apps/desktop/`         | MyGo                               | Desktop hub wrapping `core/*` and `apps/web`                          | 1     |
| `apps/server/`          | Go binary + Docker                 | Standalone self-hosted server embedding the web build                 | 3     |
| `apps/apple/`           | Swift + SwiftUI                    | iOS/iPadOS (phase 3) and tvOS (phase 4) on the `KaraokeCore` package  | 3–4   |
| `apps/android/`         | Kotlin + Jetpack Compose           | Android (phase 3) and Android TV / Fire TV (phase 4), planned only    | 3–4   |
| `packages/protocol/`    | OpenAPI + AsyncAPI + JSON Schema   | `.ksong`, REST and WebSocket contracts; source for generated types    | 1     |
| `packages/tokens/`      | JSON → CSS / Swift / Kotlin        | Design tokens shared by every platform                                | 1     |
| `packages/ui/`          | Base UI + Tailwind CSS             | Owned shadcn-style design system ([DESIGN.md](packages/ui/DESIGN.md)) | 1     |
| `packages/audio-web/`   | TypeScript + WASM (`AudioWorklet`) | Stem mixer, pitch/tempo engine, media clock                           | 1     |
| `workers/ai-separator/` | Python                             | Optional stem separation and pitch extraction worker                  | 3     |

JS/TS workspaces (`apps/web`, `packages/*`) use Bun + Turborepo; Go modules (`core`, `apps/server`, `apps/desktop`) are linked by a root `go.work` and also are Bun workspaces, so Turborepo runs their lint, vet, tests and builds too. Go module paths use the placeholder `github.com/encore-karaoke/encore/<dir>` until the project has a GitHub organization.

The native apps and the AI worker stay outside Bun and Turborepo, so `bun run check` never needs Xcode, Android Studio or Python: `apps/apple` is a Swift package, `apps/android` a README until its Gradle project lands, and `workers/ai-separator` a uv project. Each runs its own commands (below) and gets its own path-filtered CI.

## Prerequisites

Versions are pinned in [mise.toml](mise.toml). With [mise](https://mise.jdx.dev) installed, run `mise install`; otherwise install them by hand:

- Bun 1.4 and Node.js 24 (JS/TS tooling)
- Go 1.27 and [golangci-lint](https://golangci-lint.run) 2 (core, server, desktop)
- uv 0.13 and Python 3.14 (AI worker only; `uv sync` installs that Python if missing)
- Optional, for the Go server: [ffmpeg](https://ffmpeg.org) (its `ffprobe` reads your music folder) and [yt-dlp](https://github.com/yt-dlp/yt-dlp) (online search and playback), both on `PATH`
- Xcode 27 with Swift 6.4 (Apple apps only), Android Studio (Android apps only, from Phase 3)

## Common commands

```bash
bun install
```

Installs dependencies and the git hooks.

| Command                           | What it does                                                                           |
| :-------------------------------- | :------------------------------------------------------------------------------------- |
| `bun run dev`                     | Start the web app and the Go server (Turborepo)                                        |
| `bun run build`                   | Build all workspaces, cached by Turborepo                                              |
| `bun run generate`                | Regenerate committed code (`*.gen.*`)                                                  |
| `bun run typecheck`               | Type-check all workspaces (`go vet` for Go)                                            |
| `bun run test`                    | Run all workspace tests                                                                |
| `bun run lint` / `lint:fix`       | Lint JS/TS with oxlint; `lint` also runs golangci-lint (incl. gofumpt/goimports) on Go |
| `bun run format` / `format:check` | Format JS/TS/JSON/CSS/Markdown/YAML/TOML with oxfmt                                    |
| `bun run check`                   | Format check, lint, typecheck and test, as CI would                                    |

### Web app (`apps/web`)

```bash
bun run --cwd apps/web dev
```

Serves the app at http://localhost:3000 with hot reload, and proxies `/api` and `/ws` to the Go server on http://localhost:8080 (`bun run dev` at the root starts both). With no server running it shows a demo library without audio. With one, the Controller plays real songs: pick one from the library (or from the Online tab when the server has yt-dlp) and it starts; songs added after that wait in the queue. Key and tempo change independently through Signalsmith Stretch (`packages/audio-web`).

```bash
ENCORE_LIBRARY_DIR=~/Music bun run dev
```

Starts both with your music folder (see the server's flags below). Routes: `/` Controller, `/stage` Stage display, `/remote` guest remote, `/design` component and token showcase.

```bash
bun run --cwd apps/web build
```

Writes the static SPA to `apps/web/dist/client`: `index.html` is the shell every route falls back to, `sw.js` the offline service worker. The Go server and MyGo embed that folder; `dist/server` is only used to prerender the shell. `bun run --cwd apps/web preview` serves the build locally.

### Go server (`apps/server`)

```bash
bun run build --filter=@encore/server
./apps/server/bin/encore-server
```

Builds the web app, copies `apps/web/dist/client` into `apps/server/web` (git-ignored but for `.gitkeep`, since `go:embed` cannot reach outside the module) and compiles a static `CGO_ENABLED=0` binary that serves the app and `/api/v1` on `:8080`. Flags: `-addr` (env `ENCORE_ADDR`, default `:8080`), `-data-dir` (env `ENCORE_DATA_DIR`, default `./data`), where the SQLite library index and fetched online audio live, and `-library-dir` (env `ENCORE_LIBRARY_DIR`), a music folder scanned at startup.

- **Local songs:** mp3, m4a, aac, flac, ogg, opus and wav files, read with `ffprobe` (title and artist tags, else `Artist - Title.mp3` names), and mp4, m4v, mov and webm videos, whose audio `ffmpeg` copies out on first play while the video plays muted beside it. `ffmpeg` also measures each song's loudness so all play at -14 LUFS. Rescans skip unchanged files; there is no folder watcher yet, so restart to pick up new songs.
- **Lyrics:** a lyrics file next to the song with its name (`Artist - Title.lrc`): LRC, with word timing when it has `<mm:ss.xx>` stamps, `.ass`/`.ssa` karaoke, or `.txt` (an UltraStar song, duets included, or plain text). Else lyrics in the file's tags, else a lookup on [lrclib.net](https://lrclib.net), which sends the song's title and artist there; its answers are kept in the index. The Controller's lyric timing buttons save a nudge per song.
- **Online:** with `yt-dlp` on `PATH`, the Online tab searches YouTube; a picked track's audio is fetched once into `<data-dir>/online/` (a few seconds) and played with LRCLIB lyrics. Searches are reused for 10 minutes. `bun run --cwd apps/server dev` runs it with `go run` for development; without a copied web build it serves the API only, and the web dev server provides the UI.

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker run -p 8080:8080 -v encore-data:/data encore-server
```

The image builds everything from source (Bun for the web app, Go for the binary) and runs it as a non-root user on distroless; `--build-arg VERSION=1.2.3` sets the version `/api/v1/system/info` reports. It has no ffmpeg or yt-dlp yet, so it cannot scan a music folder or search online.

### Desktop app (`apps/desktop`)

```bash
bun run --cwd apps/desktop dev
```

Runs the [MyGo](https://mygo.run) app with live reload: it starts the web dev server and loads http://localhost:3000, whose proxy sends `/api` to the Go server, so run `bun run --cwd apps/server dev` too for live data. `bun run build --filter=@encore/desktop` packages the app into `apps/desktop/build/<os>-<arch>/`, with the web build embedded and served together with the core API from `mygo://localhost/`. `mygo generate` (run by `dev` and `build`) writes the typed client of the Go methods the page calls to `apps/web/src/mygo.gen.ts`, which `apps/web/src/platform.ts` uses inside the desktop app. The built app keeps its library index in its user data folder; the folder button in the Library panel picks the music folder, which it rescans at every start. It finds `ffmpeg` and `yt-dlp` on `PATH` or in Homebrew's folders.

### Apple apps (`apps/apple`)

```bash
cd apps/apple/KaraokeCore
swift build
swift test
swift format lint -r --strict Package.swift Sources Tests
```

Builds and tests the shared `KaraokeCore` Swift package (`.ksong` models, plus the SwiftUI design tokens linked in from `packages/tokens`) on the Mac; `xcodebuild -scheme KaraokeCore -destination 'generic/platform=iOS' build` compiles it for iOS or tvOS. The iOS and tvOS app targets arrive in Phase 3/4: see [apps/apple/README.md](apps/apple/README.md).

### Android apps (`apps/android`)

Nothing to build yet: [apps/android/README.md](apps/android/README.md) lays out the planned Gradle modules (`:core-karaoke`, `:app-mobile`, `:app-tv`).

### AI worker (`workers/ai-separator`)

```bash
cd workers/ai-separator
uv sync
uv run ruff check && uv run ruff format --check
uv run pytest
docker build -t encore-ai-separator .
```

The optional stem separation and pitch worker. Its CLI (`uv run --extra separator ai-separator request.json`) splits a bundle's audio into `instrumental`, `backing` and `lead` Opus stems; pitch extraction comes later. Models download at runtime, never into git or the image. See [workers/ai-separator/README.md](workers/ai-separator/README.md).

## Conventions

[CONTRIBUTING.md](CONTRIBUTING.md) covers setup, commands per toolchain, generated files, commits, branches, CI and releases.

- Commits follow [Conventional Commits](https://www.conventionalcommits.org); a `commit-msg` hook runs commitlint.
- A `pre-commit` hook formats and lints staged files and re-stages the fixes.
- Release tags are prefixed per artifact: `server/vX.Y.Z`, `desktop/vX.Y.Z`, `ios/vX.Y.Z`, and so on (plan §11.3).

## License

[MIT](LICENSE)
