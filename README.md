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
- Optional, for the Go server and the desktop app: [ffmpeg](https://ffmpeg.org) (its `ffprobe` reads your music folder) and [yt-dlp](https://github.com/yt-dlp/yt-dlp) (online search, playback and the Catalog), both on `PATH` or in Homebrew's folders (`brew install ffmpeg yt-dlp`), and the AI worker (`bun run worker:install`, [below](#stems-and-word-sync-the-ai-worker))
- Xcode 27 with Swift 6.4 (Apple apps only), Android Studio (Android apps only, from Phase 3)

## Common commands

```bash
bun install
```

Installs dependencies and the git hooks.

| Command                           | What it does                                                                                |
| :-------------------------------- | :------------------------------------------------------------------------------------------ |
| `bun run dev`                     | Start the web app and the Go server (Turborepo)                                             |
| `bun run build`                   | Build all workspaces, cached by Turborepo                                                   |
| `bun run generate`                | Regenerate committed code (`*.gen.*`)                                                       |
| `bun run typecheck`               | Type-check all workspaces (`go vet` for Go)                                                 |
| `bun run test`                    | Run all workspace tests                                                                     |
| `bun run lint` / `lint:fix`       | Lint JS/TS with oxlint; `lint` also runs golangci-lint (incl. gofumpt/goimports) on Go      |
| `bun run format` / `format:check` | Format JS/TS/JSON/CSS/Markdown/YAML/TOML with oxfmt                                         |
| `bun run check`                   | Format check, lint, typecheck and test, as CI would                                         |
| `bun run worker:install`          | Install the AI worker for stems and word sync ([below](#stems-and-word-sync-the-ai-worker)) |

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

Builds the web app, copies `apps/web/dist/client` into `apps/server/web` (git-ignored but for `.gitkeep`, since `go:embed` cannot reach outside the module) and compiles a static `CGO_ENABLED=0` binary that serves the app and `/api/v1` on `:8080`. Flags: `-addr` (env `ENCORE_ADDR`, default `:8080`), `-data-dir` (env `ENCORE_DATA_DIR`, default `./data`), where the SQLite library index and fetched online audio live, `-library-dir` (env `ENCORE_LIBRARY_DIR`), the music folder, which it keeps scanning, `-ai-worker` (env `ENCORE_AI_WORKER`), the AI worker program, which turns on stems and word sync (default: `<data-dir>/ai-worker/bin/ai-separator`, else the one `bun run worker:install` put in the desktop app's data folder, else `ai-separator` on `PATH`), and `-tls-cert` / `-tls-key` (env `ENCORE_TLS_CERT` / `ENCORE_TLS_KEY`), which together serve HTTPS ([LAN playback](#lan-playback-and-https)). It adds Homebrew's folders and `~/.local/bin` to its `PATH`, so a server started by launchd or systemd still finds `ffmpeg`, `yt-dlp` and `uv`'s tools.

- **Local songs:** mp3, m4a, aac, flac, ogg, opus and wav files, read with `ffprobe` (title and artist tags, else `Artist - Title.mp3` names), and mp4, m4v, mov and webm videos, whose audio `ffmpeg` copies out on first play while the video plays muted beside it. An mp3 with a `.cdg` file of its name plays as MP3+CDG karaoke, its graphics drawn in the browser, and so does each such pair in a `.zip`: a zipped song or a whole pack, played from the zip as it is. `.ksong` bundles (a folder, or an uncompressed zip, with a `manifest.json`; see `packages/protocol/schemas/manifest.schema.json`) are songs too. `ffmpeg` also measures each song's loudness so all play at -14 LUFS, and genre and date tags feed the Library's filter pills. The folder is rescanned every 10 seconds, skipping unchanged files, so songs added, changed or removed show up on their own; a folder that turns up empty (an unmounted drive) keeps its songs.
- **Lyrics:** a lyrics file next to the song with its name (`Artist - Title.lrc`): LRC, with word timing when it has `<mm:ss.xx>` stamps, `.ass`/`.ssa` karaoke, or `.txt` (an UltraStar song, duets included, or plain text). An UltraStar `.txt` may also name its audio with `#MP3`. Else lyrics in the file's tags, else a lookup on [lrclib.net](https://lrclib.net), which sends the song's title and artist there; its answers are kept in the index. The Controller's lyric timing buttons save a nudge per song.
- **Scoring:** an UltraStar song's notes score your singing. Turn on **Score my singing** in the Controller (it stays on for later songs) and the browser listens to this device's mic, never playing it back. A song scores up to 10,000 points: the share of each note held within a semitone of its pitch, in any octave, with golden notes counting double. Freestyle and rap notes don't count. When a scored song ends, its score stays up until **Next song**. The mic, like key and tempo, needs a secure connection ([LAN playback](#lan-playback-and-https)). Echo cancellation keeps out what it can of the song playing from the speakers. Headphones keep it out entirely.
- **Online:** with `yt-dlp` on `PATH`, the Online tab searches YouTube for karaoke videos, or for original songs to play with LRCLIB lyrics. A picked track is fetched once into `<data-dir>/online/` (a few seconds; a karaoke video's picture, at most 720p, follows a little later and plays muted beside the audio). Searches are reused for 10 minutes. **Save offline** copies the playing track into the music folder as a `.ksong` bundle (audio, the karaoke video if any, LRCLIB lyrics matched to its length), the layout the AI worker reads; a track already in the library says "Already in your library" and makes no second folder. `bun run --cwd apps/server dev` runs it with `go run` for development; without a copied web build it serves the API only, and the web dev server provides the UI.
- **Catalog:** the Library's Catalog tab lists curated packs of well-known songs (classics, duets, the 80s to the 2010s; `core/catalog/packs/`), loaded into the index at startup. **Get** fetches one song, or a whole pack, one song a second: the YouTube upload of the original recording and LRCLIB lyrics timed to it ([how a song is picked](#how-a-song-is-picked)), saved into the music folder as a `.ksong` bundle; a song with no synced lyrics or no matching upload is marked unavailable. Duets are saved with two singers, so they show under the Library's Duets filter. **More songs (LRCLIB)** gets songs outside the packs ([any song](#any-song-more-songs)), and **New pack** makes a pack of your own ([your own packs](#your-own-packs)). With the AI worker installed ([below](#stems-and-word-sync-the-ai-worker)), each fetched song, and each song saved offline that has no video, is then split into instrumental, backing and lead stems, whose levels the Controller's mixer sets, and its lyrics are word-timed; a song whose words mostly failed to align is flagged **Needs review** ([fixing a song](#fixing-a-song)). Jobs run one at a time and survive restarts (`GET /api/v1/jobs`). To use the worker straight from a checkout instead: `ENCORE_AI_WORKER="uv run --project $PWD/workers/ai-separator --extra separator ai-separator"` (the command is split on spaces, so use a wrapper script for paths with spaces).

```bash
docker build -f apps/server/Dockerfile -t encore-server .
docker run -p 8080:8080 -v encore-data:/data encore-server
```

The image builds everything from source (Bun for the web app, Go for the binary) and runs it as a non-root user on distroless; `--build-arg VERSION=1.2.3` sets the version `/api/v1/system/info` reports. It has no ffmpeg or yt-dlp yet, so it cannot scan a music folder or search online.

### Desktop app (`apps/desktop`)

```bash
bun run --cwd apps/desktop dev
```

Runs the [MyGo](https://mygo.run) app with live reload: it starts the web dev server and loads http://localhost:3000, whose proxy sends `/api` to the Go server, so run `bun run --cwd apps/server dev` too for live data. `bun run build --filter=@encore/desktop` packages the app into `apps/desktop/build/<os>-<arch>/`, with the web build embedded and served together with the core API from `mygo://localhost/`. `mygo generate` (run by `dev` and `build`) writes the typed client of the Go methods the page calls to `apps/web/src/mygo.gen.ts`, which `apps/web/src/platform.ts` uses inside the desktop app. The built app keeps its library index in its user data folder; the folder button in the Library panel picks the music folder, which it keeps scanning while it runs. It finds `ffmpeg` and `yt-dlp` on `PATH` or in Homebrew's folders, even when opened from the Finder, and picks up a `yt-dlp` installed while it runs. It runs the AI worker that `bun run worker:install` put in its user data folder (`~/Library/Application Support/Encore/ai-worker`), unless `ENCORE_AI_WORKER` names another. It logs to `~/Library/Logs/Encore/encore.log` (on Linux, `logs/encore.log` in its user data folder) as well as to stderr, and empties that file at startup once it is over 5 MB.

#### Stems and word sync: the AI worker

```bash
bun run worker:install
```

Installs the AI worker ([workers/ai-separator](workers/ai-separator/README.md#install)) with `uv` into `~/Library/Application Support/Encore/ai-worker` (Linux: `${XDG_CONFIG_HOME:-~/.config}/Encore/ai-worker`), where the desktop app and encore-server look for it, fetches its models (about 2.8 GB, once, into `~/.cache/encore/models`) and runs its check. Restart Encore afterwards. To give encore-server a worker of its own, install it into its data folder: `bun run worker:install <data-dir>/ai-worker`, with the data folder's absolute path (the script runs from the repo root). It needs `uv` (`brew install uv`) and an `ffmpeg` with libopus (Homebrew's).

The Library's Catalog tab shows one notice line about what is missing:

| Notice                                                | What to do                                                                                                                                                          |
| :---------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Stems and word sync are off                           | Encore found no AI worker: run `bun run worker:install`, then restart Encore.                                                                                       |
| Checking the AI worker…                               | The worker's check runs at startup (up to 2 minutes).                                                                                                               |
| An error sentence, then the install command           | The check failed and says why. Fix it, or install again. Queued songs wait; Encore checks again every 10 minutes and when a song is queued (at most once a minute). |
| The first song downloads the AI models (about 2.8 GB) | Nothing: the models download with the first song, or now with `bun run worker:install`.                                                                             |
| Install yt-dlp to get songs                           | `brew install yt-dlp`. Get is off until then; no restart needed.                                                                                                    |
| Choose a music folder                                 | Catalog songs are saved into it: pick one with **Choose folder** (desktop) or `-library-dir` (server), or plug its drive back in.                                   |
| AI ready (MPS) · yt-dlp <version>                     | All set: the device the worker runs on and yt-dlp's version.                                                                                                        |

Songs already in the library that came from yt-dlp and have no stems get **Split & sync** in their row and in the mixer.

#### The job queue

Fetches and splits run one at a time each, from a queue that survives restarts (`GET /api/v1/jobs`). A strip at the top of the Catalog tab shows what runs, how long it has taken against the usual time, and how many songs wait.

- **Order:** a song you **Get** on its own goes ahead of the songs of a pack, and so does its split; **Do next** moves a waiting split to the front. **Get** on a pack first says how many songs it will get and about how long that takes.
- **Cancel:** each waiting or running row has **Cancel**, and **Stop all** empties the queue (`POST /api/v1/jobs/{id}/cancel`, `POST /api/v1/jobs/cancel`, with `{"pack": "80s"}` for one pack's songs). A running split stops within seconds and the song keeps what it had. A song still being split already has **Add**.
- **Retry failed (N)** queues the failed songs again (`POST /api/v1/jobs/retry-failed`).
- **Waiting, not failing:** what is not the song's fault makes its job wait, with the reason in its row, and continue by itself:
  - the AI worker does not start or fails its check: the job waits 1, then 5, then 15 minutes while Encore checks the worker again;
  - the music folder is not connected (an unplugged drive): fetches and splits wait until it is back, and its songs stay in the library;
  - a network error, LRCLIB being busy or YouTube's rate limit: one more try after 5 minutes;
  - the worker stopped unexpectedly (out of memory?): one more try.

  A job Encore crashed during three times fails instead of starting again; quitting does not count.

- **Keeping at it:** while jobs wait or run, the desktop app keeps the computer from sleeping (checked every 30 seconds). Closing its window leaves it running until the queue is done, then it quits; quitting asks first, and what is left continues at the next start. Opening Encore again brings its window back rather than starting a second copy. On macOS, encore-server runs `caffeinate -i` for the same purpose.

#### How a song is picked

- **Recording:** LRCLIB's synced records of the song are grouped by length (within 2 seconds), one group per recording, the group with the most records first. When the full artist credit finds none, the first credited artist is tried alone (credits split at `feat.`, `ft.`, `featuring`, `&`, `,`, `x` and `with`), then a free-text search for the title and that artist.
- **Upload:** for each recording in turn, two YouTube searches (`Artist - Title`, `Artist Title audio`) are ranked against its length; the first recording with a match wins. An upload must be within 2 seconds of it, have every word of the song's title, and be by a credited artist: on their channel (`- Topic` and VEVO channels first) or named at the start of its title. Karaoke, instrumental, cover, live, remix, sped-up and similar uploads are skipped, and so are soundalikes and re-recordings ("originally performed by", "in the style of", "made famous by", "tribute", "re-recorded", "soundalike"), unless the song's own title has the word. When a download fails (say, blocked in this country), the next two uploads are tried.
- **Lyrics:** within a recording, word-timed records come first, then the one whose line stamps agree best with the others, then the one with the most lines. A word-timed record is saved as it is when the upload is within 1 second of it, and the AI worker keeps its timing; otherwise its synced lines are saved and the worker times the words. The bundle's manifest names the record (`source.lyrics`, e.g. `{"provider": "lrclib", "id": "123"}`).
- **No twins:** an upload already in the library (saved offline, or by an earlier Get) is linked instead of saved again. A catalog entry links to a song already in the library only when it is a bundle saved from an online upload, without video and without karaoke, live or similar words in its title, so a karaoke MP3 of a catalog song in the music folder does not stop Get from fetching the original. Links made before this rule to the user's own files are dropped at the next start.
- **Cache:** a fetched upload leaves `<data-dir>/online/` once its bundle is saved, and at startup files in `<data-dir>/online/` and `<data-dir>/audio/` (the audio of video songs) unused for 30 days are deleted.

#### Any song: More songs

Type at least two letters into the Catalog search: under the results, **More songs (LRCLIB)** lists songs LRCLIB has synced lyrics for (`GET /api/v1/catalog/more?q=`), with their length and a **Words** badge when the record is word-timed. **Get** adds one to the catalog in the pack **My songs** (`POST /api/v1/catalog/entries` with `{"lrclibId": "123"}`) and fetches it like a catalog song, trying the record you picked first. A song already in the catalog shows **In catalog** instead. Your songs stay in My songs across restarts.

#### Your own packs

**New pack**, at the end of the Catalog's pack pills, asks for a title of up to 60 characters that none of your other packs has, then opens the new, empty pack. To fill it:

- **A catalog song:** pick **All**, find the song, and press its **Packs…** button (shown once you have a pack). Each pack of yours is a toggle there: on puts the song in, off takes it out.
- **A song from LRCLIB:** with your pack picked, search for the song and press **Get** under **More songs (LRCLIB)**. The song is added to the catalog (in My songs, as above), put in your pack and fetched.

With your pack picked, each song has **Remove**, and the row of buttons under the filters has:

- **Get pack**, which fetches every song of the pack that is not in the library yet, as for a curated pack.
- **Rename**, with the same title rules as **New pack**.
- **Export**, which downloads the pack as a JSON file named after its title (My songs has **Export** and **Remove** too).
- **Delete pack**, which asks first.

**Import pack**, next to **New pack**, makes a pack from such a file. It takes the files Export writes and the curated pack files in `core/catalog/packs/` as they are: a title, a list of songs, each with a title and an artist and, if known, a year, genres, a two-letter language code and whether it is a duet. A song the catalog has (same artist and title) keeps its own details; any other becomes a new catalog song, looked up on LRCLIB and YouTube only when you get it, so a song with no match shows as unavailable then. A file with anything wrong is not imported at all, and Encore says what: not JSON, an unknown field, a title another of your packs has, no songs or more than 1000, a song without a title or artist, with a year outside 1900 to this year, or listed twice. Files are limited to 1 MB.

**Your library is never touched.** Removing a song, or deleting a pack, takes songs out of the pack only. A song then left in no pack (curated, My songs or yours) and not in your library leaves the catalog, and its queued download is cancelled; get it again from **More songs** or a pack file. A song in your library stays in the catalog, linked to its library song. Packs and their songs are kept in the index (`<data-dir>`), so they stay across restarts and updates, and songs a later release drops from the curated packs stay in yours.

The API: `POST /api/v1/catalog/packs` with `{"title": "Friday night"}` makes a pack and `PATCH` on `/api/v1/catalog/packs/{pack}` with a title renames it. `PUT` or `DELETE /api/v1/catalog/packs/{pack}/entries/{id}` puts a catalog song in it or takes it out (`DELETE` works on pack `mine` too). `DELETE /api/v1/catalog/packs/{pack}` deletes the pack. `GET /api/v1/catalog/packs/{pack}/export` downloads a pack file, and `POST /api/v1/catalog/packs/import` with one makes a pack. `GET /api/v1/catalog/packs` lists the packs you made with `"user": true`.

#### Fixing a song

Each bad result has a button in the app; none needs a folder deleted or the song downloaded again. They change `.ksong` folder bundles only.

- **Review:** a **Needs review** row says why ("53 of 68 lines word-synced; lyrics moved −1.4 s", or "Word sync failed: …") under the song, and its **Needs review** badge opens the Review sheet; **Fix lyrics…** in Now Playing opens it too. **Looks good** marks the song reviewed, so it counts as ready (`reviewed` in its manifest; new lyrics clear it). **Re-sync words** aligns the words again with the stems the song has (about 30 seconds). **Try other lyrics** lists the song's other LRCLIB records within 2 seconds of its length, and **Use my .lrc** takes an `.lrc` file with `[mm:ss.xx]` stamps; either replaces the lyrics and re-syncs. While the song is being split or synced, Encore turns down a re-sync or new lyrics and asks to try again once that ends.
- **Timing:** after a nudge in the lyric timing controls, **Re-sync with this timing** aligns the words again from the nudged lines; the nudge then reads 0, as it is part of the timing. The nudge is kept in the bundle's manifest too, so it survives a lost index. **Audio delay**, under the timing controls, is set once per device (browser storage) for speakers that play late, such as Bluetooth or AirPlay: every song's lyrics and video wait that long.
- **Wrong recording or gone:** a catalog row with a song, or one whose fetch found no upload or broke, has a **More** menu. **Choose another upload…** lists the other ranked uploads, and **Paste a YouTube link…** takes any upload's link; either downloads it, saves a new bundle in place of the old and splits it. **Remove from library** (for a song) cancels the song's jobs and moves its bundle into `.encore-trash` in its folder (which the scan skips; move it back to restore it), and the entry shows **Get** again.
- **`lyrics.line.json`:** every bundle keeps the line-timed lyrics its words were aligned from beside `lyrics.json`, so a re-sync starts again from them, not from the last alignment; a nudge that a re-sync made part of the timing moves them too. A bundle word-synced before it existed gets it from the lines of its current lyrics at its first re-sync, or from the record when it takes other lyrics.

#### The party room

Opening the Controller starts the party room (`POST /api/v1/rooms`), or rejoins it after a reload: the queue lives there, so it survives the reload and shows guests' requests. A server runs one room, kept in memory until it stops.

- **Stage:** **Open Stage** (a window of its own in the desktop app), or `/stage` in a TV's browser, follows the room: the song being sung, its lyrics on the Controller's clock (play, pause, seek, tempo and lyric timing), Up next, the room code, and a QR code that opens the guest Remote. The Controller's Classic / Modern buttons switch its theme.
- **Guests** scan the code (or open **Guest remote**'s address), pick a name and an avatar, search the library and queue songs; no account. They can remove their own requests, and the host any. A phone that wakes from its lock screen reconnects by itself.
- **Singers take turns** (on by default): each request goes after every other singer's earlier turns, round-robin by singer name. Off, requests queue in the order they come.
- **Host PIN** (off by default): with it off, every device on the LAN may host and change the library. The host turns it on, changes it or turns it off beside **Singers take turns**. With it on, only a host skips songs, removes or moves other people's requests, changes the party's settings, and changes the library or the server: deleting songs, Save Offline (unless the room allows guest downloads), catalog fetches and pack edits, cancelling, retrying or upgrading jobs, lyric fixes and timing. A guest hosts from the Remote with **Host? Enter PIN**. Entering the PIN gets a host token that lasts a day, renews itself while the screen is in use, and outlives a restart, so the host doesn't type the PIN again. Five wrong PINs within a minute lock that address out for five minutes. The server keeps the PIN, hashed, and the key that signs host tokens in its library index.
- **Same site:** a browser may change things, or open the room's socket, only from Encore's own pages (or the desktop app's), so a page elsewhere can't drive the party from a guest's phone. Apps and tools that send no `Origin` header are let through.

The QR code names this computer's address on the LAN, with the port the Controller was opened on. The desktop app serves phones on port 8080 of every interface (another free port when that one is taken). In development, phones reach the web dev server only when it listens on the LAN: `bun run --cwd apps/web dev --host`.

#### LAN playback and HTTPS

Phones and tablets on the same network play from encore-server at `http://<this-computer's-ip>:8080`. Over plain HTTP the browser allows no `AudioWorklet`, so they play with a simpler engine: stems and their sliders work, but key and tempo are off and say why. To get key and tempo there too, serve HTTPS with a certificate those devices trust, made with [mkcert](https://github.com/FiloSottile/mkcert):

```bash
brew install mkcert
mkcert -install                                   # a local certificate authority
mkcert -cert-file lan.pem -key-file lan-key.pem 192.168.1.20 "$(scutil --get LocalHostName).local" localhost
./apps/server/bin/encore-server -tls-cert lan.pem -tls-key lan-key.pem
```

Use this computer's LAN address in place of `192.168.1.20`. Then copy `rootCA.pem` from `mkcert -CAROOT` to each device and trust it (iOS: install the profile, then turn it on in Settings > General > About > Certificate Trust Settings), and open `https://192.168.1.20:8080`.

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

The optional stem separation and pitch worker. Its CLI (`uv run --extra separator ai-separator request.json`) splits a bundle's audio into `instrumental`, `backing` and `lead` Opus stems; pitch extraction comes later. Models download at runtime, never into git or the image. `uv run --extra separator pytest -m accuracy` re-aligns the real songs in `~/.cache/encore/golden/bundles` (bundles re-synced through the app; they hold lyrics, so they stay out of git) and fails when one aligns more than a line fewer than its count in `tests/accuracy/baseline.json`. See [workers/ai-separator/README.md](workers/ai-separator/README.md).

## Conventions

[CONTRIBUTING.md](CONTRIBUTING.md) covers setup, commands per toolchain, generated files, commits, branches, CI and releases.

- Commits follow [Conventional Commits](https://www.conventionalcommits.org); a `commit-msg` hook runs commitlint.
- A `pre-commit` hook formats and lints staged files and re-stages the fixes.
- Release tags are prefixed per artifact: `server/vX.Y.Z`, `desktop/vX.Y.Z`, `ios/vX.Y.Z`, and so on (plan §11.3).

## License

[MIT](LICENSE)
