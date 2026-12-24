<h1 align="center">
  <img src=".github/banner.svg" alt="Encore: self-hosted karaoke for the living room" width="100%">
</h1>

<p align="center">
  <a href="https://github.com/tbdsux/encore/releases">Releases</a> ·
  <a href="apps/docs/src/content/docs/start/quick-start.md">Quick start</a> ·
  <a href="apps/docs/src/content/docs">Docs</a> ·
  <a href="CONTRIBUTING.md">Contributing</a> ·
  <a href="LICENSE">MIT license</a>
</p>

A self-hosted, open-source karaoke ecosystem: one pure-Go core, one web UI, and native apps for phones and TVs, all playing an open `.ksong` song format.

The full architecture lives in [plan.md](plan.md); the user guides live in the docs site, [apps/docs](apps/docs/src/content/docs) (`bun run --cwd apps/docs dev`).

## Layout

Polyglot monorepo (plan §11.1). Phase is the roadmap phase (plan §10) in which each directory's feature work lands.

| Path                  | Stack                              | Role                                                                  | Phase |
| :-------------------- | :--------------------------------- | :-------------------------------------------------------------------- | :---- |
| `core/`               | Go (`CGO_ENABLED=0`)               | Shared backend library for `apps/server` and `apps/desktop`           | 1     |
| `core/library/`       | Go                                 | Music folders watcher, `.ksong` reader/writer, legacy importers       | 1     |
| `core/index/`         | Go + `modernc.org/sqlite`          | FTS5 search index, music folders, lyrics cache, settings              | 1     |
| `core/lyrics/`        | Go                                 | Tag and sidecar lyric parsers, LRCLIB client                          | 1     |
| `core/api/`           | Go                                 | `/api/v1` REST, byte-range streaming, WebSocket handler               | 1     |
| `core/party/`         | Go                                 | Party rooms, singer rotation, guest tokens, host PIN                  | 2     |
| `apps/web/`           | TanStack Start (SPA + PWA)         | The single React frontend: player, guest remote, stage                | 1     |
| `apps/desktop/`       | MyGo                               | Desktop hub wrapping `core/*` and `apps/web`                          | 1     |
| `apps/server/`        | Go binary + Docker                 | Standalone self-hosted server embedding the web build                 | 3     |
| `apps/docs/`          | Astro + Starlight                  | Documentation site, themed from `packages/tokens`                     | 1     |
| `apps/apple/`         | Swift + SwiftUI                    | iOS/iPadOS (phase 3) and tvOS (phase 4) on the `KaraokeCore` package  | 3–4   |
| `apps/android/`       | Kotlin + Jetpack Compose           | Android (phase 3) and Android TV / Fire TV (phase 4), planned only    | 3–4   |
| `packages/protocol/`  | OpenAPI + AsyncAPI + JSON Schema   | `.ksong`, REST and WebSocket contracts; source for generated types    | 1     |
| `packages/tokens/`    | JSON → CSS / Swift / Kotlin        | Design tokens shared by every platform                                | 1     |
| `packages/ui/`        | Base UI + Tailwind CSS             | Owned shadcn-style design system ([DESIGN.md](packages/ui/DESIGN.md)) | 1     |
| `packages/audio-web/` | TypeScript + WASM (`AudioWorklet`) | Stem mixer, pitch/tempo engine, media clock                           | 1     |
| `tools/ksong/`        | Python                             | Standalone toolkit: gets songs as `.ksong` bundles, stems, word sync  | 3     |

JS/TS workspaces (`apps/web`, `apps/docs`, `packages/*`) use Bun + Turborepo; Go modules (`core`, `apps/server`, `apps/desktop`) are linked by a root `go.work` and also are Bun workspaces, so Turborepo runs their lint, vet, tests and builds too. Go module paths use the placeholder `github.com/encore-karaoke/encore/<dir>` until the project has a GitHub organization.

The native apps and the ksong toolkit stay outside Bun and Turborepo, so `bun run check` never needs Xcode, Android Studio or Python: `apps/apple` is a Swift package and an Xcode project, `apps/android` a README until its Gradle project lands, and `tools/ksong` a uv project. Each runs its own commands (below) and gets its own path-filtered CI.

## Prerequisites

Versions are pinned in [mise.toml](mise.toml). With [mise](https://mise.jdx.dev) installed, run `mise install`; otherwise install them by hand:

- Bun 1.4 and Node.js 24 (JS/TS tooling)
- Go 1.27 and [golangci-lint](https://golangci-lint.run) 2 (core, server, desktop)
- uv 0.13 and Python 3.14 (the ksong toolkit only; `uv sync` installs that Python if missing)
- Optional, for the Go server and the desktop app: [ffmpeg](https://ffmpeg.org) (its `ffprobe` reads your music folders), on `PATH` or in Homebrew's folders (`brew install ffmpeg`), and the ksong toolkit to get songs and add stems and word sync (`bun run ksong:install`, [below](#getting-songs-stems-and-word-sync-the-ksong-toolkit))
- Xcode 27 with Swift 6.4 (Apple apps only), Android Studio (Android apps only, from Phase 3)

## Common commands

```bash
bun install
```

Installs dependencies and the git hooks.

| Command                           | What it does                                                                                                           |
| :-------------------------------- | :--------------------------------------------------------------------------------------------------------------------- |
| `bun run dev`                     | Start the web app and the Go server (Turborepo)                                                                        |
| `bun run build`                   | Build all workspaces, cached by Turborepo                                                                              |
| `bun run generate`                | Regenerate committed code (`*.gen.*`)                                                                                  |
| `bun run typecheck`               | Type-check all workspaces (`go vet` for Go)                                                                            |
| `bun run test`                    | Run all workspace tests                                                                                                |
| `bun run lint` / `lint:fix`       | Lint JS/TS with oxlint; `lint` also runs golangci-lint (incl. gofumpt/goimports) on Go                                 |
| `bun run format` / `format:check` | Format JS/TS/JSON/CSS/Markdown/YAML/TOML with oxfmt                                                                    |
| `bun run check`                   | Format check, lint, typecheck and test, as CI would                                                                    |
| `bun run ksong:install`           | Install the ksong toolkit: get songs, stems, word sync ([below](#getting-songs-stems-and-word-sync-the-ksong-toolkit)) |

### Web app (`apps/web`)

```bash
bun run --cwd apps/web dev
```

Serves the app at http://localhost:3000 with hot reload, and proxies `/api` and `/ws` to the Go server on http://localhost:8080 (`bun run dev` at the root starts both). With no server running it shows a demo library without audio. With one, the Controller plays real songs: pick one from the library and it starts; songs added after that wait in the queue. Key and tempo change independently through Signalsmith Stretch (`packages/audio-web`).

```bash
ENCORE_LIBRARY_DIR=~/Music bun run dev
```

Starts both with your music folder (see the server's flags below; more folders can be added in the app). Routes: `/` Controller, `/stage` Stage display, `/remote` guest remote, `/design` component and token showcase.

```bash
bun run --cwd apps/web build
```

Writes the static SPA to `apps/web/dist/client`: `index.html` is the shell every route falls back to, `sw.js` the offline service worker. The Go server and MyGo embed that folder; `dist/server` is only used to prerender the shell. `bun run --cwd apps/web preview` serves the build locally.

### Go server (`apps/server`)

```bash
bun run build --filter=@encore/server
./apps/server/bin/encore-server
```

Builds the web app, copies `apps/web/dist/client` into `apps/server/web` (git-ignored but for `.gitkeep`, since `go:embed` cannot reach outside the module) and compiles a static `CGO_ENABLED=0` binary that serves the app and `/api/v1` on `:8080`. Flags: `-addr` (env `ENCORE_ADDR`, default `:8080`), `-data-dir` (env `ENCORE_DATA_DIR`, default `./data`), where the SQLite library index and the audio of video songs live, `-library-dir` (env `ENCORE_LIBRARY_DIR`, a path list such as `~/Music:/Volumes/Karaoke`), a music folder to scan, repeatable and pinned ([music folders](#music-folders)), and `-tls-cert` / `-tls-key` (env `ENCORE_TLS_CERT` / `ENCORE_TLS_KEY`), which together serve HTTPS ([LAN playback](#lan-playback-and-https)). It adds Homebrew's folders to its `PATH`, so a server started by launchd or systemd still finds `ffmpeg`.

- **Local songs:** mp3, m4a, aac, flac, ogg, opus and wav files, read with `ffprobe` (title and artist tags, else `Artist - Title.mp3` names), and mp4, m4v, mov and webm videos, whose audio `ffmpeg` copies out on first play while the video plays muted beside it. An mp3 with a `.cdg` file of its name plays as MP3+CDG karaoke, its graphics drawn in the browser, and so does each such pair in a `.zip`: a zipped song or a whole pack, played from the zip as it is. `.ksong` bundles (a folder, or an uncompressed zip, with a `manifest.json`; see `packages/protocol/schemas/manifest.schema.json`) are songs too. `ffmpeg` also measures each song's loudness so all play at -14 LUFS, and genre and date tags feed the Library's filter pills. A song's cover is the picture named after it (`Artist - Title.jpg`, or an UltraStar song's `#COVER`), else the one in its tags, else its folder's `cover` or `folder` picture (jpg, png or webp); a bundle brings its own, and a song with none gets a gradient. Every music folder is rescanned every 10 seconds, skipping unchanged files, so songs added, changed or removed show up on their own; a folder that turns up empty (an unplugged drive) keeps its songs.
- **Lyrics:** a lyrics file next to the song with its name (`Artist - Title.lrc`): LRC, with word timing when it has `<mm:ss.xx>` stamps, `.ass`/`.ssa` karaoke, or `.txt` (an UltraStar song, duets included, or plain text). An UltraStar `.txt` may also name its audio with `#MP3`. Else lyrics in the file's tags, else a lookup on [lrclib.net](https://lrclib.net), which sends the song's title and artist there; its answers are kept in the index. The Controller's lyric timing buttons save a nudge per song.
- **Playing:** drag the timeline to move through a song; Space plays and pauses, and the left and right arrow keys skip 10 seconds. The screen stays on while a song plays (in a browser, on a secure connection: [LAN playback](#lan-playback-and-https)). The device remembers its stem levels for every song, and each song's key and tempo.
- **Scoring:** an UltraStar song's notes score your singing. Turn on **Score my singing** in the Controller (it stays on for later songs) and the browser listens to this device's mic, never playing it back. A song scores up to 10,000 points: the share of each note held within a semitone of its pitch, in any octave, with golden notes counting double. Freestyle and rap notes don't count. When a scored song ends, its score stays up until **Next song**. The mic, like key and tempo, needs a secure connection ([LAN playback](#lan-playback-and-https)). Echo cancellation keeps out what it can of the song playing from the speakers. Headphones keep it out entirely.
- **Getting songs:** Encore plays what is in its music folders and never downloads anything. The [ksong toolkit](#getting-songs-stems-and-word-sync-the-ksong-toolkit) gets songs into a folder as `.ksong` bundles, and Encore picks them up at its next rescan. `bun run --cwd apps/server dev` runs the server with `go run` for development; without a copied web build it serves the API only, and the web dev server provides the UI.

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker run -p 8080:8080 -v encore-data:/data -v ~/Music:/music -e ENCORE_LIBRARY_DIR=/music encore-server
```

The image builds everything from source (Bun for the web app, Go for the binary) and runs it as a non-root user on Alpine, with the ffmpeg it scans music folders with; `--build-arg VERSION=1.2.3` sets the version `/api/v1/system/info` reports. Mount each music folder and name it in `ENCORE_LIBRARY_DIR` (`/music:/karaoke` for two). On Linux, add `--user "$(id -u):$(id -g)"` so Encore can save lyric fixes and timing into your bundles; without it, or with the folder mounted read-only (`:ro`), it only plays them.

### Desktop app (`apps/desktop`)

```bash
bun run --cwd apps/desktop dev
```

Runs the [MyGo](https://mygo.run) app with live reload: it starts the web dev server and loads http://localhost:3000, whose proxy sends `/api` to the Go server, so run `bun run --cwd apps/server dev` too for live data. `bun run build --filter=@encore/desktop` packages the app into `apps/desktop/build/<os>-<arch>/` (`bun run --cwd apps/desktop package`, after a web build, makes the disk image for both kinds of Mac; [releases](CONTRIBUTING.md#releases) are built that way), with the web build embedded and served together with the core API from `mygo://localhost/`. `mygo generate` (run by `dev` and `build`) writes the typed client of the Go methods the page calls to `apps/web/src/mygo.gen.ts`, which `apps/web/src/platform.ts` uses inside the desktop app. The built app keeps its library index in its user data folder; its music folders are added in the app ([music folders](#music-folders)), with the system's folder dialog, and it keeps scanning them while it runs. It finds `ffmpeg` on `PATH` or in Homebrew's folders, even when opened from the Finder. It logs to `~/Library/Logs/Encore/encore.log` (on Linux, `logs/encore.log` in its user data folder) as well as to stderr, and empties that file at startup once it is over 5 MB.

#### Music folders

The Library's folder button opens **Music folders**: every folder Encore scans, how many songs each holds, and whether it is connected.

- **Add folder** picks a folder with the system's dialog in the desktop app. In a browser it opens a browser of the folders on the computer Encore runs on (the server's, not the phone's or laptop's): your home folder, each drive, and the whole computer to start from. The folder is scanned at once. A folder inside another one of the list, or holding one, is refused, so no song is listed twice.
- **Remove** takes a folder's songs out of the library. Its files stay as they are.
- **External drives:** an unplugged drive's folder shows **Drive not connected**. Its songs stay in the library, dimmed, and can't be played or queued until it is back, within 10 seconds of plugging it in, with nothing scanned from scratch.
- **Set at startup:** folders given to encore-server with `-library-dir` (or `ENCORE_LIBRARY_DIR`) show first and can't be removed in the app, since they would come back at the next start. Drop the flag to remove one.
- With the [Host PIN](#the-party-room) on, only the host adds, removes or browses folders.

The API: `GET /api/v1/library/folders` lists them, `POST /api/v1/library/folders` with `{"path": "/Volumes/Karaoke"}` adds one, `DELETE /api/v1/library/folders/{id}` removes one, and `GET /api/v1/library/browse?path=` lists the folders inside a folder.

#### Getting songs, stems and word sync: the ksong toolkit

```bash
bun run ksong:install
ksong get --into ~/Music --pack 80s
ksong separate ~/Music
```

Encore plays songs; getting them and preparing them is the job of a separate command-line toolkit, [tools/ksong](tools/ksong/README.md). `bun run ksong:install` installs it with `uv` into `${XDG_DATA_HOME:-~/.local/share}/ksong`, links it as `~/.local/bin/ksong`, fetches its models (about 2.8 GB, once) and runs its check. It needs `uv` (`brew install uv`) and an `ffmpeg` with libopus (Homebrew's).

- **`ksong get`** saves songs into a folder as `.ksong` bundles: the YouTube upload of the original recording, its thumbnail as the cover, and LRCLIB lyrics timed to it. Name songs (`"Toto - Africa"`), a curated pack (`--pack 80s`; `ksong packs` lists them), a pack file of your own, one LRCLIB record (`--lrclib 123`) or one upload (`--youtube <link>`). `ksong uploads "Toto - Africa"` lists the uploads it ranked, and `--replace` puts another one in place of a song's.
- **`ksong separate`** goes through the folder bundles of a folder, one at a time: it splits each song into instrumental, backing and lead stems and word-times its line-timed lyrics. Songs it already did are skipped. `ksong separate --resync <song>.ksong` times a song's words again, reusing its stems (about 30 seconds).
- **`ksong covers`** adds covers to the bundles of a folder that were saved without one: `ksong covers ~/Music`.

Run it on any music folder or drive, whether Encore is running or not: Encore picks each finished song up at its next rescan (within 10 seconds), and the mixer gets its stem sliders and the lyrics sweep word by word. A song whose words mostly failed to align shows **Needs review** ([fixing a song](#fixing-a-song)). The [ksong docs](apps/docs/src/content/docs/ksong) cover how a song is picked, packs and every command.

Packs you made in an older Encore's Catalog, and the songs you added to it (My songs), were saved as pack files in `packs/` beside the library index (the server's `-data-dir`, or the desktop app's user data folder) when the Catalog left the app: `ksong get --into ~/Music --pack <that file>` gets them.

#### Fixing a song

Each bad result has a button in the app; none needs a folder deleted or the song downloaded again. They change `.ksong` folder bundles only.

- **Review:** a song that needs a look has a **Needs review** badge in the Library, which says why ("53 of 68 lines word-synced; lyrics moved −1.4 s", or "Word sync failed: …") and opens the Review sheet; **Fix lyrics…** in Now Playing opens it too. **Looks good** marks the song reviewed (`reviewed` in its manifest; new lyrics clear it). **Try other lyrics** lists the song's other LRCLIB records within 2 seconds of its length, and **Use my .lrc** takes an `.lrc` file with `[mm:ss.xx]` stamps; either replaces the lyrics with line-timed ones at once, and `ksong separate --resync` on the song's folder times their words. When ksong finds the lyrics changed while it ran, it keeps the new ones and says to run `--resync` again.
- **Timing:** a nudge in the lyric timing controls is kept in the bundle's manifest too, so it survives a lost index. `ksong separate --resync` aligns the words again from the nudged lines; the nudge then reads 0, as it is part of the timing. **Audio delay**, under the timing controls, is set once per device (browser storage) for speakers that play late, such as Bluetooth or AirPlay: every song's lyrics and video wait that long.
- **Wrong recording:** `ksong uploads "Artist - Title"` lists the other uploads ranked for the song, and `ksong get --into <its folder> --replace --youtube <link> "Artist - Title"` saves that one in place of the old bundle, keeping its id, without stems until `ksong separate` runs on it again.
- **Remove from library** moves a song's bundle into `.encore-trash` in its folder (which the scan skips; move it back to restore it).
- **`lyrics.line.json`:** every bundle keeps the line-timed lyrics its words were aligned from beside `lyrics.json`, so `ksong separate --resync` starts again from them, not from the last alignment; a nudge it made part of the timing moves them too. A bundle word-synced before it existed gets it from the lines of its current lyrics at its first re-sync, or from the record when it takes other lyrics.

#### The party room

Opening the Controller starts the party room (`POST /api/v1/rooms`), or rejoins it after a reload: the queue lives there, so it survives the reload and shows guests' requests. A server runs one room, kept in memory until it stops.

- **Stage:** **Open Stage** (a window of its own in the desktop app), or `/stage` in a TV's browser, follows the room: the song being sung, its lyrics on the Controller's clock (play, pause, seek, tempo and lyric timing), Up next, the room code, and a QR code that opens the guest Remote. The Controller's Classic / Modern buttons switch its theme. The Stage's screen stays on as long as it is open.
- **Guests** scan the code (or open **Guest remote**'s address), pick a name and an avatar, search the library and queue songs (not ones on an unplugged drive); no account. A song's options button sets its key, its vocals (guide vocals or vocals only, on a song with stems) and a duet partner from the room first; they apply to that request alone. Guests remove their own requests and swap their order with the up arrow, and the host moves and removes any, from the Controller's queue or a phone. A phone that wakes from its lock screen reconnects by itself.
- **Singers take turns** (on by default): each request goes after every other singer's earlier turns, round-robin by singer name. Off, requests queue in the order they come.
- **Host PIN** (off by default): with it off, every device on the LAN may host and change the library. The host turns it on, changes it or turns it off beside **Singers take turns**. With it on, only a host skips songs, removes or moves other people's requests, changes the party's settings, and changes the library or the server: deleting songs, adding, removing or browsing music folders, lyric fixes and timing. A guest hosts from the Remote with **Host? Enter PIN**. Entering the PIN gets a host token that lasts a day, renews itself while the screen is in use, and outlives a restart, so the host doesn't type the PIN again. Five wrong PINs within a minute lock that address out for five minutes. The server keeps the PIN, hashed, and the key that signs host tokens in its library index.
- **Same site:** a browser may change things, or open the room's socket, only from Encore's own pages (or the desktop app's), so a page elsewhere can't drive the party from a guest's phone. Apps and tools that send no `Origin` header are let through.

The QR code names this computer's address on the LAN, with the port the Controller was opened on. The desktop app serves phones on port 8080 of every interface (another free port when that one is taken). In development, phones reach the web dev server only when it listens on the LAN: `bun run --cwd apps/web dev --host`.

#### LAN playback and HTTPS

Phones and tablets on the same network play from encore-server at `http://<this-computer's-ip>:8080`. Over plain HTTP the browser allows no `AudioWorklet`, so they play with a simpler engine: stems and their sliders work, but key and tempo are off and say why. Nor can a page keep the screen on there. To get those there too, serve HTTPS with a certificate those devices trust, made with [mkcert](https://github.com/FiloSottile/mkcert):

```bash
brew install mkcert
mkcert -install                                   # a local certificate authority
mkcert -cert-file lan.pem -key-file lan-key.pem 192.168.1.20 "$(scutil --get LocalHostName).local" localhost
./apps/server/bin/encore-server -tls-cert lan.pem -tls-key lan-key.pem
```

Use this computer's LAN address in place of `192.168.1.20`. Then copy `rootCA.pem` from `mkcert -CAROOT` to each device and trust it (iOS: install the profile, then turn it on in Settings > General > About > Certificate Trust Settings), and open `https://192.168.1.20:8080`.

### Apple apps (`apps/apple`)

```bash
open apps/apple/Encore.xcodeproj                  # run the iOS app from Xcode
cd apps/apple/KaraokeCore
swift build
swift test
swift format lint -r --strict Package.swift Sources Tests ../Encore
```

The iPhone and iPad app connects to an Encore server or desktop app on your network, searches its library and plays songs with their lyrics, key, tempo and stem levels, over plain HTTP too. It runs from Xcode; there is no App Store release yet. The `swift` commands build and test the shared `KaraokeCore` package (`.ksong` models, server client, stem player) on the Mac. The tvOS app arrives in Phase 4: see [apps/apple/README.md](apps/apple/README.md).

### Android apps (`apps/android`)

Nothing to build yet: [apps/android/README.md](apps/android/README.md) lays out the planned Gradle modules (`:core-karaoke`, `:app-mobile`, `:app-tv`).

### ksong toolkit (`tools/ksong`)

```bash
cd tools/ksong
uv sync
uv run ruff check && uv run ruff format --check
uv run pytest
docker build -t encore-ksong .
```

The toolkit that gets songs and adds stems and word sync ([above](#getting-songs-stems-and-word-sync-the-ksong-toolkit)). From the checkout, `uv run --extra separator ksong separate ~/Music` runs it without installing; the image runs it on a mounted library: `docker run --rm -v encore-models:/models -v ~/Music:/library encore-ksong separate /library`. Pitch extraction comes later. Models download at runtime, never into git or the image. See [tools/ksong/README.md](tools/ksong/README.md).

## Conventions

[CONTRIBUTING.md](CONTRIBUTING.md) covers setup, commands per toolchain, generated files, commits, branches, CI and releases.

- Commits follow [Conventional Commits](https://www.conventionalcommits.org); a `commit-msg` hook runs commitlint.
- A `pre-commit` hook formats and lints staged files and re-stages the fixes.
- Release tags are prefixed per artifact: `server/vX.Y.Z`, `desktop/vX.Y.Z`, `ios/vX.Y.Z`, `ksong/vX.Y.Z`, and so on (plan §11.3).

## License

[MIT](LICENSE)
