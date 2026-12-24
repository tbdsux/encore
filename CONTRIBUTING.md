# Contributing to Encore

Thanks for helping. [README.md](README.md) gives the overview and [plan.md](plan.md) the full architecture; this guide covers how to set up, change, commit and ship code in this monorepo.

## Setup

Toolchain versions are pinned in [mise.toml](mise.toml). With [mise](https://mise.jdx.dev):

```bash
mise install
bun install
```

`bun install` also installs the git hooks (lefthook). Without mise, install these by hand; you only need the toolchains for the areas you touch:

| Toolchain                                                           | Version                       | Needed for                                             |
| :------------------------------------------------------------------ | :---------------------------- | :----------------------------------------------------- |
| [Bun](https://bun.sh) and Node.js                                   | Bun 1.4.5, Node 24            | Everything at the root: install, hooks, JS/TS          |
| [Go](https://go.dev) and [golangci-lint](https://golangci-lint.run) | Go 1.27.4, golangci-lint 2.15 | `core`, `apps/server`, `apps/desktop`; `bun run check` |
| [uv](https://docs.astral.sh/uv/) (installs Python 3.14 itself)      | uv 0.13.12                    | `tools/ksong`                                          |
| Xcode                                                               | 27.2 (Swift 6.4)              | `apps/apple`                                           |
| Docker                                                              | any recent                    | Building the server and ksong images                   |

Keep `packageManager` in `package.json` equal to `bun` in `mise.toml`, the `go` line in `go.work` equal to `go` there, and the `oven/bun`, `golang` and `python` base image tags in the Dockerfiles equal to their `mise.toml` versions. CI reads Bun, Go and uv versions from `package.json`, `go.work` and `mise.toml`, and `lint.yml` fails when these pins differ. The same goes for the golangci-lint `version:` in `go.yml` and `desktop.yml`, which must match the major.minor of `golangci-lint` in `mise.toml`. The Xcode version is set in `apple.yml`.

## Workspace map

| Path                  | Toolchain             | CI workflow                  |
| :-------------------- | :-------------------- | :--------------------------- |
| `packages/protocol/`  | Bun (TypeScript)      | `web.yml`                    |
| `packages/tokens/`    | Bun (TypeScript)      | `web.yml`                    |
| `packages/ui/`        | Bun (React, Tailwind) | `web.yml`                    |
| `packages/audio-web/` | Bun (TypeScript)      | `web.yml`                    |
| `apps/web/`           | Bun (TanStack Start)  | `web.yml`                    |
| `apps/docs/`          | Bun (Astro Starlight) | `web.yml`                    |
| `core/`               | Go                    | `go.yml`                     |
| `apps/server/`        | Go + Docker           | `go.yml`, `server-image.yml` |
| `apps/desktop/`       | Go (MyGo) + Bun       | `desktop.yml`                |
| `apps/apple/`         | Swift                 | `apple.yml`                  |
| `apps/android/`       | Kotlin (planned)      | none yet                     |
| `tools/ksong/`        | Python (uv) + Docker  | `ksong.yml`                  |

### One-way dependencies

Dependencies flow one way (plan §11.2). Never add an import against the arrows:

- `packages/protocol` and `packages/tokens` are the roots: they depend on nothing in the repo.
- `packages/ui` builds on `packages/tokens`; `apps/web` on `protocol`, `tokens`, `ui` and `audio-web`; `apps/docs` on `tokens` only.
- `core/` builds on `packages/protocol` only (its contracts and fixtures).
- `apps/server` and `apps/desktop` wire `core/` and embed the `apps/web` build. Nothing imports from an app.
- `apps/apple` and `apps/android` use only `packages/protocol` (and `packages/tokens` for native UI). They reach the core over HTTP and WebSocket, never by importing its code, so each could later move to its own repository.
- `tools/ksong` shares only the `.ksong` format (`packages/protocol/schemas`) with the rest: it gets songs and writes bundles on disk and never talks to Encore, which picks them up from its music folders, so it too could move to its own repository.

If a lower layer needs something from a higher one, move the shared piece down (usually into `protocol` or `tokens`) instead.

## Commands

### Bun workspaces and Go modules (root)

Turborepo runs these across the JS/TS workspaces and the Go modules (which are Bun workspaces too):

```bash
bun run check        # format check, lint, typecheck, test: run before every push
bun run format       # oxfmt: JS/TS, JSON, CSS, Markdown, YAML, TOML
bun run lint:fix     # oxlint --fix
bun run generate     # rewrite generated files (below)
bun run build        # build everything, cached by Turborepo
bun run dev          # web app on :3000 and Go server on :8080
```

Narrow any Turborepo task with `--filter`, e.g. `bun run test --filter=@encore/ui`. Without Go installed, run the steps as CI does: `bun run format:check`, then `lint`, `typecheck`, `test` and `build`, each with `--filter=./apps/web --filter='./packages/*'` (and `build` with `--filter=./apps/docs` too).

### Go

`bun run lint`, `typecheck` and `test` cover Go. Inside a module (`core`, `apps/server`, `apps/desktop`):

```bash
golangci-lint run ./...
golangci-lint fmt         # gofumpt + goimports; `bun run format` does not touch Go
CGO_ENABLED=0 go test ./...
```

`.golangci.yml` at the root configures all three modules; `go.work` links them. The core stays pure Go (`CGO_ENABLED=0`).

### Swift (`apps/apple/KaraokeCore`)

```bash
swift build
swift test
swift format lint -r --strict Package.swift Sources Tests ../Encore
xcodebuild -project ../Encore.xcodeproj -scheme Encore -destination 'generic/platform=iOS Simulator' build
```

### Python (`tools/ksong`)

```bash
uv sync                    # add `--extra separator` for the ML stack (torch) to run it on real songs
uv run ruff check
uv run ruff format --check
uv run pytest
```

After `uv add`, run `bun x oxfmt tools/ksong/pyproject.toml`: oxfmt owns TOML formatting.

### Docker

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker build -t encore-ksong tools/ksong
```

## Generated files

Files named `*.gen.*` are generated and committed. Never edit them by hand; oxlint and oxfmt skip them. Regenerate after changing their source:

| Generated file                             | Source                                             | Regenerate                                                            |
| :----------------------------------------- | :------------------------------------------------- | :-------------------------------------------------------------------- |
| `packages/protocol/src/*.gen.ts`           | `packages/protocol/schemas/*.json`, `openapi.yaml` | `bun run generate`                                                    |
| `packages/tokens/src/*.gen.{css,swift,kt}` | `packages/tokens/src/*.tokens.json`                | `bun run generate`                                                    |
| `apps/web/src/routeTree.gen.ts`            | `apps/web/src/routes/`                             | `bun run --cwd apps/web build` (or `dev`)                             |
| `apps/web/src/mygo.gen.ts`                 | Go methods bound in `apps/desktop`                 | `bun run --cwd apps/desktop generate` (also run by `dev` and `build`) |

`apps/apple/KaraokeCore/Sources/EncoreTokens/EncoreTokens.gen.swift` is a symlink to the tokens output, so it updates with it. CI fails when a generated file is out of date.

## Adding a curated pack

Curated packs are the JSON files in `core/catalog/packs/`, built into the server with `go:embed`. Users make their own packs in the app instead (README, [Your own packs](README.md#your-own-packs)). The number in a file's name sets where the pack shows in the list, so a new pack goes in as `7-rnb.json`:

```json
{
  "id": "rnb",
  "title": "R&B Hits",
  "description": "One line about the pack.",
  "songs": [
    {
      "title": "No Scrubs",
      "artist": "TLC",
      "year": 1999,
      "genres": ["R&B"],
      "language": "en",
      "duet": false
    }
  ]
}
```

List only the facts above: the server finds each song's upload and LRCLIB lyrics when someone presses **Get**. An unknown field is an error, in the tests and at server startup. `TestPacks` (`core/catalog/catalog_test.go`) checks that:

- a pack has a title, a description and 25 to 40 songs;
- a song has a title, an artist, at least one genre, a two-letter language code (ISO 639-1) and a year from 1950 to 2025;
- no song is in a pack twice, and a song in several packs has the same facts in each (a song is its artist and title, as `slug()` in `core/catalog/resolve.go` spells them);
- every song of `duets` is a duet;
- the pack ids are exactly its `want` list, in file order: add the new id there.

Pick an id that is not `mine` and does not start with `pack-`: those are the packs users make. Run `go test ./catalog` in `core`, then rebuild the server (`bun run build`): the files are built into it. At startup the server syncs the catalog with the files: a song dropped from every curated pack leaves the catalog unless it is in the library or in one of the user's packs (My songs, or one they made). Users can also import a curated pack file as a pack of their own (README, [Your own packs](README.md#your-own-packs)).

## Commits

Commits follow [Conventional Commits](https://www.conventionalcommits.org): `<type>(<scope>): <summary>`, e.g. `feat(web): add queue drag and drop`. The `commit-msg` hook runs commitlint, and the `pre-commit` hook formats and lints staged files.

- **Types**: `feat`, `fix`, `docs`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `style`, `revert`.
- **Scopes**: `web`, `docs` (the docs site), `ui`, `tokens`, `protocol`, `audio-web`, `core`, `server`, `desktop`, `apple`, `android`, `ksong`, `go` (Go workspace-wide), `tooling` (root tooling), `ci`, `deps`. Another scope only warns, so a new area can use its own; add it to `commitlint.rules.scope-enum` in `package.json` once it sticks.
- Header and body lines stay within 100 characters.
- One concern per commit: split unrelated changes into separate commits, even within one PR.

## Branches

Name branches with [Conventional Branch](https://conventional-branch.github.io): `<type>/<short-kebab-description>`, where type is `feat`, `fix`, `chore`, `docs`, `refactor`, `test`, `perf`, `ci`, `build`, `hotfix` or `release`. For example `feat/guest-queue-reorder`, `fix/lyrics-offset-drift`.

## Pull requests

1. Branch from `main`.
2. Make focused commits; run `bun run check`, plus the Swift, Python or Docker commands for the areas you touched.
3. Open a PR against `main` and fill in the template.
4. CI runs only the workflows whose paths changed (plan §11.3); all must pass before merge.

| Workflow              | Runs when these change                                                                                                        | What it runs                                                                                                                |
| :-------------------- | :---------------------------------------------------------------------------------------------------------------------------- | :-------------------------------------------------------------------------------------------------------------------------- |
| `lint.yml`            | every PR and push to `main`                                                                                                   | oxfmt check and oxlint over the whole repository; toolchain pins (`package.json`, `go.work`, Dockerfiles) match `mise.toml` |
| `web.yml`             | `apps/web/**`, `apps/docs/**`, `packages/**`, root JS config (`package.json`, `bun.lock`, `turbo.json`, `tsconfig.base.json`) | Typecheck, tests, build (docs site too), generated-files check (Linux)                                                      |
| `go.yml`              | `core/**`, `apps/server/**`, `packages/protocol/**`, `go.work*`, `.golangci.yml`                                              | golangci-lint, `go test`, `go build` for `core` and `apps/server` (Linux)                                                   |
| `server-image.yml`    | `apps/server/**`, `core/**`, `apps/web/**`, `packages/**`, `package.json`, `bun.lock`, `tsconfig.base.json`, `.dockerignore`  | Server Docker image, and a scan of a song in it (Linux)                                                                     |
| `desktop.yml`         | `apps/desktop/**`, `core/**`, `apps/web/**`, `go.work*`, `.golangci.yml`, `package.json`, `bun.lock`, `turbo.json`            | golangci-lint, `go test`, `mygo build`, bindings check (macOS; Windows and Linux later)                                     |
| `desktop-release.yml` | a `desktop/v*` tag                                                                                                            | The Mac disk image (Apple silicon and Intel), signed and notarized when the secrets are set, into a draft release           |
| `apple.yml`           | `apps/apple/**`, `packages/protocol/**`, `packages/tokens/**`                                                                 | `swift build`, `swift test`, `swift format lint`, a build of the iOS app (Xcode 27.2)                                       |
| `ksong.yml`           | `tools/ksong/**`, `packages/protocol/**`, `mise.toml`                                                                         | `uv sync --locked` (no ML stack), ruff check and format check, pytest with ffmpeg, its Docker image (Linux)                 |
| `commits.yml`         | every PR                                                                                                                      | commitlint over the PR's commits (skipped for Dependabot)                                                                   |

Each workflow also runs when its own file changes. There is no Android workflow yet: it arrives with the Gradle project in Phase 3 and will watch `apps/android/**`, `packages/protocol/**` and `packages/tokens/**`. A PR that only touches files outside these paths (say, `README.md`) runs only `commits.yml` and `lint.yml`.

Dependabot opens weekly PRs: one grouped PR of minor and patch updates per ecosystem (Bun, Go modules, uv, Docker base images, GitHub Actions), majors one by one, as `build(deps)` or `ci(deps)` commits. Docker base images are the pinned toolchains, so they get patch updates only; finish such a PR by bumping the same versions in `mise.toml`, `packageManager` and `go.work`, or `lint.yml` fails.

When you add or change a workflow: pin each action to a full commit SHA with its version in a comment, keep `permissions: contents: read` (widen per job only when needed), check out with `persist-credentials: false`, list the workflow file and the root config it reads in its `paths`, and run `actionlint` and `zizmor .github/` before pushing.

## Releases

Each deployable artifact is versioned and tagged on its own (plan §11.3), with [SemVer](https://semver.org) tags on `main`:

| Tag              | Artifact                                   |
| :--------------- | :----------------------------------------- |
| `server/vX.Y.Z`  | Self-hosted server binary and Docker image |
| `desktop/vX.Y.Z` | MyGo desktop app                           |
| `ios/vX.Y.Z`     | iOS/iPadOS app                             |
| `tvos/vX.Y.Z`    | tvOS app                                   |
| `android/vX.Y.Z` | Android, Android TV and Fire TV apps       |
| `ksong/vX.Y.Z`   | ksong toolkit and its Docker image         |

All of them share one protocol version (`PROTOCOL_VERSION` in `packages/protocol/src/index.ts`), which the server reports at `/api/v1/system/info` so clients can check compatibility. The desktop app has a release workflow; the others get theirs with their first release.

### Releasing the desktop app

1. Tag the commit on `main` and push the tag. The version comes from it; one with a suffix, such as `desktop/v0.2.0-beta.1`, makes a pre-release.

   ```bash
   git tag desktop/v0.1.0
   git push origin desktop/v0.1.0
   ```

2. `desktop-release.yml` builds `encore-<version>.dmg` and puts it in a draft release with its checksum and generated notes.
3. Download it from the draft, try it, edit the notes, then publish: `gh release edit desktop/v0.1.0 --draft=false`.

To sign and notarize releases, so macOS opens them without a warning, the repository needs a **Developer ID Application** certificate (a paid Apple Developer account makes one) as these secrets. Export it with its key from Keychain Access as a `.p12` file with a password; the app-specific password comes from [account.apple.com](https://account.apple.com). Without the secrets, the release notes tell people how to open the app.

```bash
base64 -i certificate.p12 | gh secret set MACOS_CERTIFICATE
gh secret set MACOS_CERTIFICATE_PASSWORD
gh secret set APPLE_ID
gh secret set APPLE_TEAM_ID
gh secret set APPLE_APP_PASSWORD
```

Keep `identifier` in `apps/desktop/mygo.config.ts` as it is once a release is out: macOS keys the app's permissions and saved settings on it.

## Model weights and media

Never commit ML model weights or large audio and video. Models download at runtime into `ENCORE_MODELS_DIR` (see [tools/ksong/README.md](tools/ksong/README.md)), and `.gitignore` already drops weight formats (`*.pt`, `*.ckpt`, `*.safetensors`, `*.onnx`, ...) and media (`*.mp3`, `*.wav`, `*.mp4`, `*.ksong`, ...). Small test fixtures are the one exception: keep them tiny and under a `testdata/` or `fixtures/` directory. Do not `git add -f` around these rules.

## License

By contributing you agree that your contributions are licensed under the [MIT License](LICENSE).
