# Encore

A self-hosted, open-source karaoke ecosystem: one pure-Go core, one web UI, and native apps for phones and TVs, all playing an open `.ksong` song format.

The full architecture lives in [plan.md](plan.md).

## Layout

Polyglot monorepo (plan §11.1). Phase is the roadmap phase (plan §10) in which each directory's feature work lands.

| Path                    | Stack                              | Role                                                                    | Phase |
| :---------------------- | :--------------------------------- | :---------------------------------------------------------------------- | :---- |
| `core/`                 | Go (`CGO_ENABLED=0`)               | Shared backend library for `apps/server` and `apps/desktop`             | 1     |
| `core/library/`         | Go                                 | Folder watcher, `.ksong` reader/writer, legacy importers                | 1     |
| `core/index/`           | Go + `modernc.org/sqlite`          | FTS5 search index, playlists, history, sync manifest                    | 1     |
| `core/lyrics/`          | Go                                 | Tag and sidecar lyric parsers, LRCLIB client and mirror                 | 1     |
| `core/sources/`         | Go                                 | Media source connectors, `yt-dlp` adapter, stream proxy, downloader     | 1     |
| `core/api/`             | Go                                 | `/api/v1` REST, byte-range streaming, WebSocket handler, mDNS           | 1     |
| `core/party/`           | Go                                 | Party rooms, singer rotation, guest tokens, host PIN                    | 2     |
| `core/ai/`              | Go                                 | Idle-queue scheduler and client for the AI worker                       | 3     |
| `apps/web/`             | TanStack Start (SPA + PWA)         | The single React frontend: player, guest remote, stage, editor          | 1     |
| `apps/desktop/`         | MyGo                               | Desktop hub wrapping `core/*` and `apps/web`                            | 1     |
| `apps/server/`          | Go binary + Docker                 | Standalone self-hosted server embedding the web build                   | 3     |
| `apps/apple/`           | Swift + SwiftUI                    | iOS/iPadOS (phase 3) and tvOS (phase 4) on a shared Swift package       | 3–4   |
| `apps/android/`         | Kotlin + Jetpack Compose           | Android (phase 3) and Android TV / Fire TV (phase 4) on a shared module | 3–4   |
| `packages/protocol/`    | OpenAPI + AsyncAPI + JSON Schema   | `.ksong`, REST and WebSocket contracts; source for generated types      | 1     |
| `packages/tokens/`      | JSON → CSS / Swift / Kotlin        | Design tokens shared by every platform                                  | 1     |
| `packages/ui/`          | Base UI + Tailwind CSS             | Owned shadcn-style design system ([DESIGN.md](packages/ui/DESIGN.md))   | 1     |
| `packages/audio-web/`   | TypeScript + WASM (`AudioWorklet`) | Stem mixer, pitch/tempo engine, media clock                             | 1     |
| `workers/ai-separator/` | Python                             | Optional stem separation and pitch extraction worker                    | 3     |

JS/TS workspaces (`apps/web`, `packages/*`) use Bun + Turborepo; Go modules (`core`, `apps/server`, `apps/desktop`) are linked by a root `go.work`.

## Prerequisites

Versions are pinned in [mise.toml](mise.toml). With [mise](https://mise.jdx.dev) installed, run `mise install`; otherwise install them by hand:

- Bun 1.4 and Node.js 24 (JS/TS tooling)
- Go 1.27 (core, server, desktop)
- Python 3.15 + uv 0.13 (AI worker only)
- Xcode with Swift 6.4 (Apple apps only), Android Studio (Android apps only)

## Common commands

```bash
bun install
```

Installs dependencies and the git hooks.

| Command                           | What it does                                        |
| :-------------------------------- | :-------------------------------------------------- |
| `bun run dev`                     | Start every workspace's dev server (Turborepo)      |
| `bun run build`                   | Build all workspaces, cached by Turborepo           |
| `bun run generate`                | Regenerate committed code (`*.gen.*`)               |
| `bun run typecheck`               | Type-check all workspaces                           |
| `bun run test`                    | Run all workspace tests                             |
| `bun run lint` / `lint:fix`       | Lint JS/TS with oxlint                              |
| `bun run format` / `format:check` | Format JS/TS/JSON/CSS/Markdown/YAML/TOML with oxfmt |
| `bun run check`                   | Format check, lint, typecheck and test, as CI would |

### Web app (`apps/web`)

```bash
bun run --cwd apps/web dev
```

Serves the app at http://localhost:3000 with hot reload, and proxies `/api` and `/ws` to the Go core on http://localhost:8080. With no server running it shows a demo library. Routes: `/` Controller, `/stage` Stage display, `/remote` guest remote, `/design` component and token showcase.

```bash
bun run --cwd apps/web build
```

Writes the static SPA to `apps/web/dist/client`: `index.html` is the shell every route falls back to, `sw.js` the offline service worker. The Go server and MyGo embed that folder; `dist/server` is only used to prerender the shell. `bun run --cwd apps/web preview` serves the build locally.

## Conventions

- Commits follow [Conventional Commits](https://www.conventionalcommits.org); a `commit-msg` hook runs commitlint.
- A `pre-commit` hook formats and lints staged files and re-stages the fixes.
- Release tags are prefixed per artifact: `server/vX.Y.Z`, `desktop/vX.Y.Z`, `ios/vX.Y.Z`, and so on (plan §11.3).

## License

[MIT](LICENSE)
