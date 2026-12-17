---
title: Development
description: The monorepo's layout, toolchains and commands, and how to work on this site.
sidebar:
  order: 1
---

Encore is a polyglot monorepo. [CONTRIBUTING.md](https://github.com/tbdsux/encore/blob/main/CONTRIBUTING.md) covers setup, commands per toolchain, generated files, commits, branches, CI and releases; the full architecture lives in [plan.md](https://github.com/tbdsux/encore/blob/main/plan.md).

## Layout

| Path                  | Stack                              | Role                                                               |
| :-------------------- | :--------------------------------- | :----------------------------------------------------------------- |
| `core/`               | Go (`CGO_ENABLED=0`)               | Shared backend library for `apps/server` and `apps/desktop`        |
| `apps/web/`           | TanStack Start (SPA + PWA)         | The single React frontend: player, guest remote, stage, editor     |
| `apps/desktop/`       | MyGo                               | Desktop hub wrapping `core/*` and `apps/web`                       |
| `apps/server/`        | Go binary + Docker                 | Standalone self-hosted server embedding the web build              |
| `apps/docs/`          | Astro + Starlight                  | This documentation site                                            |
| `apps/apple/`         | Swift + SwiftUI                    | iOS/iPadOS and tvOS on the `KaraokeCore` package                   |
| `apps/android/`       | Kotlin + Jetpack Compose           | Android and Android TV / Fire TV, planned only                     |
| `packages/protocol/`  | OpenAPI + AsyncAPI + JSON Schema   | `.ksong`, REST and WebSocket contracts; source for generated types |
| `packages/tokens/`    | JSON → CSS / Swift / Kotlin        | Design tokens shared by every platform, this site included         |
| `packages/ui/`        | Base UI + Tailwind CSS             | Owned shadcn-style design system                                   |
| `packages/audio-web/` | TypeScript + WASM (`AudioWorklet`) | Stem mixer, pitch/tempo engine, media clock                        |
| `tools/ai-separator/` | Python                             | Standalone CLI: stems and word sync for `.ksong` bundles           |

JS/TS workspaces (`apps/web`, `apps/docs`, `packages/*`) use Bun + Turborepo; Go modules (`core`, `apps/server`, `apps/desktop`) are linked by a root `go.work` and also are Bun workspaces, so Turborepo runs their lint, vet, tests and builds too. The native apps and the ai-separator CLI stay outside Bun and Turborepo, so `bun run check` never needs Xcode, Android Studio or Python.

## Commands

| Command                           | What it does                                                           |
| :-------------------------------- | :--------------------------------------------------------------------- |
| `bun install`                     | Install dependencies and the git hooks                                 |
| `bun run dev`                     | Start the web app and the Go server (Turborepo)                        |
| `bun run build`                   | Build all workspaces, cached by Turborepo                              |
| `bun run generate`                | Regenerate committed code (`*.gen.*`)                                  |
| `bun run typecheck`               | Type-check all workspaces (`go vet` for Go)                            |
| `bun run test`                    | Run all workspace tests                                                |
| `bun run lint` / `lint:fix`       | Lint JS/TS with oxlint; `lint` also runs golangci-lint on Go           |
| `bun run format` / `format:check` | Format JS/TS/JSON/CSS/Markdown/YAML/TOML with oxfmt                    |
| `bun run check`                   | Format check, lint, typecheck and test, as CI would                    |
| `bun run separator:install`       | Install the [ai-separator CLI](/ai-separator/) for stems and word sync |

Commits follow [Conventional Commits](https://www.conventionalcommits.org); a `commit-msg` hook runs commitlint, and a `pre-commit` hook formats and lints staged files.

## This site

```bash
bun run --cwd apps/docs dev
```

Serves this site at http://localhost:4321 with hot reload. Pages are Markdown in [`apps/docs/src/content/docs`](https://github.com/tbdsux/encore/tree/main/apps/docs/src/content/docs); the sidebar lists each folder's pages in their `sidebar.order`. `bun run build --filter=@encore/docs` writes the static site to `apps/docs/dist`.

The theme in [`src/styles/theme.css`](https://github.com/tbdsux/encore/blob/main/apps/docs/src/styles/theme.css) maps Starlight's colours onto [`@encore/tokens`](https://github.com/tbdsux/encore/tree/main/packages/tokens), so a token change reaches the site at its next build. The logo is `src/assets/logo-dark.svg` and `logo-light.svg`: the same record, with its gold sweep deepened on light backgrounds.
