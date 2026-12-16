# Multi-OS Open-Source Karaoke App — Master Architecture & Product Plan

> [!NOTE]
> **Living Document (v1.1 — Full Architecture & Technical Blueprint)**
> This is a code-free product and architecture blueprint for a **personal / open-source, self-hosted** karaoke ecosystem inspired by KaraFun, purpose-built for **living-room and party singing** across **Web, Desktop, Mobile, and Smart TVs**.
>
> *v1.1 Update:* Confirmed **Single Monorepo** strategy and added **Section 11.3** (Path-Filtered CI, Independent Prefixed Release Tags, and Tooling Hygiene).

---

## 1. Product Vision & Core Principles

Create a **KaraFun-grade home & party karaoke experience** that anyone can self-host or run locally with **zero music licensing overhead**, rich multi-track vocal controls, effortless guest participation via QR code, real-time pitch scoring, and seamless offline reliability.

### Guiding Principles
1. **Zero-Friction Guest Experience:** Friends scan a QR code on the TV/display, pick a nickname and avatar, and immediately browse, queue songs, adjust key/vocals, or join party quizzes—no app install or account creation required.
2. **Hybrid (Server-Optional) by Design:** Every client works cleanly with local song bundles offline, while an optional self-hosted home server unlocks centralized storage, media fetching/caching, library sync, and streaming to thin TV/browser clients. Heavy AI stem processing runs in a separate offline CLI that upgrades song bundles in place.
3. **Two-Speed Content Philosophy ("Instant Play" + "Full Karaoke Upgrade"):** Never block a party waiting for AI. Any local song + `LRCLIB` lyrics or live online stream plays **within seconds**, while the separate `ai-separator` CLI upgrades saved songs into full 3-stem + pitch-scored `.ksong` bundles in place, which the library picks up on its next scan.
4. **Audio Clock Is King:** Real-time pitch shift, tempo scaling, 3-stem mixing, lyric sweeps, pitch bars, and optional background video all lock to a single master audio clock so nothing ever drifts.
5. **Living-Room First, Multi-OS Everywhere:** Support pointer UI (Desktop/Web), touch UI (Mobile/Tablet), and 10-foot D-pad remote UX (Apple TV, Android TV, Fire TV) through a phased rollout that maximizes shared logic.

---

## 2. System Topology (Hybrid Server-Optional Architecture)

The architecture separates **where songs live and get fetched/processed** from **where songs are played and controlled**, using two clean abstractions: a **Library & Source Provider** and a **Party Room Coordinator**.

```mermaid
flowchart TD
    subgraph Sources ["Library, Fetch & Processing Modes"]
        Local["Local Folder / Offline Cache (Standalone Mode)"]
        Server["Optional Home Server (Docker / PC / NAS)"]
        ExtAdapter["Optional External Media Adapter (User-Installed yt-dlp CLI)"]
        AI["Optional ai-separator CLI (Stems, Word Sync & Pitch)"]
        Server --> ExtAdapter
        AI -. "Upgrades .ksong Bundles in Place" .-> Local
    end

    subgraph Playback ["Stage / Playback Clients (App-Store Safe)"]
        Desktop["Desktop App (macOS / Windows / Linux)"]
        WebPlayer["Web / PWA Player & Cast Receiver"]
        Mobile["Mobile / Tablet App (iOS / Android)"]
        TV["Smart TV Apps (Apple TV / Android TV / Fire TV)"]
    end

    subgraph Guests ["Zero-Login Party Guests (LAN)"]
        QRRemote["Guest Phone Browser (QR Remote + Quiz + Optional Wireless Mic)"]
    end

    Local --> Desktop
    Local --> Mobile
    Desktop -. "Optional Local yt-dlp" .-> ExtAdapter
    Server --> Desktop
    Server --> WebPlayer
    Server --> Mobile
    Server --> TV

    Desktop -. "Embedded LAN Room Hub (Standalone)" .-> QRRemote
    Server -. "Central LAN / Remote Room Hub" .-> QRRemote
    TV -. "Displays Room QR & Syncs Playback" .-> Server
```

### How the Two Modes Work Together
- **Mode A — Standalone / Local-First (No Server Required):**
  - Open the Desktop app (or Mobile app with synced `.ksong` bundles) and play directly from local storage—ideal for travel, cabins, or zero-setup nights.
  - On Desktop, an **embedded lightweight LAN server** automatically spins up when starting a Party Room, advertising over local Wi-Fi (`mDNS` + LAN IP QR code) so guests' phones connect directly to the laptop without internet access.
- **Mode B — Home Server + Thin Clients (Full Living-Room Setup):**
  - Run a lightweight self-hosted server (Docker container or native binary on a home PC/NAS/Mac Mini).
  - Handles watched-folder scanning, optional external URL search/stream/download adapters, `LRCLIB` lookups (and optional local offline `LRCLIB` mirror), picking up bundles the `ai-separator` CLI upgraded, streaming to Smart TVs/Web browsers, and syncing offline bundles to phones/laptops.

---

## 3. How the App Gets Audio & Lyrics (Sourcing & Playback Mechanics)

### 3.1 Pluggable Audio Sources (Local + Live Online + Offline Download)

All audio acquisition sits behind a clean **Media Source Connector** interface so local files and online streams share the exact same queue, player, and remote UX:

```mermaid
flowchart TD
    Request["Guest or Host Searches / Pastes Song"] --> Route{"Source Mode"}
    Route -- "Local Library" --> LocalFile["Local Audio / Legacy Karaoke File"]
    Route -- "Online Live Mode" --> LiveResolve["Desktop / Server External Adapter (yt-dlp)"]
    Route -- "Save Offline Action" --> OfflineDL["Desktop / Server External Adapter Download"]

    LiveResolve --> LiveStream["Proxy / Stream Audio + Video to Stage (Instant 2-5s Start)"]
    OfflineDL --> FastBundle["Fast Local Cache (Audio/Video + LRCLIB Lyrics)"]
    LocalFile --> FastBundle

    FastBundle --> InstantPlay["Playable Immediately Offline (Key & Tempo Shift Active)"]
    FastBundle -. "ai-separator CLI, Run on the Library" .-> AITool["AI Stem Separation, Word Sync & Pitch Extraction"]
    AITool --> FullBundle["Full .ksong Bundle (3 Vocal Sliders + Pitch Scoring + Quiz Stems)"]
```

| Audio Mode | How It Works | Startup Time | Available Features |
| :--- | :--- | :--- | :--- |
| **1. Local Library & Legacy Karaoke** | Watched local folders (`MP3`, `FLAC`, `WAV`, `M4A`, `MP4`) and legacy karaoke files (`UltraStar .txt`, `MP3+CDG`, `MP4 + LRC/ASS`, `.kfn`). | Instant | Full offline playback, key/tempo shift, `LRCLIB`/sidecar lyrics, plus optional 3 stems, word sync & pitch bars from the `ai-separator` CLI. |
| **2. Online / Live Stream Mode** | Desktop app or Home Server delegates search/URL resolution to a user-installed `yt-dlp` binary, proxying the stream over LAN to any Stage client (Web, Desktop, Mobile, TV). | ~2–5 seconds | Instant playback for songs you don't own; works with either **burned-in karaoke videos** OR **regular music streams paired with `LRCLIB` lyrics**. Supports real-time key/tempo shift on proxied audio; no multi-stem vocal sliders until downloaded & processed. |
| **3. Download for Offline Usage** | Host taps **"Save Offline"** (or enables **"Allow Guest Downloads"** for trusted parties—off for guests by default) to download audio + optional video via the Desktop/Server `yt-dlp` adapter into the local library and attach `LRCLIB` lyrics; running the `ai-separator` CLI on the library then adds stems, word sync & pitch. | Download: ~5–15s<br>Full AI Upgrade: a few minutes per song (GPU/Apple Silicon, whenever the user runs the CLI) | Permanent local `.ksong` bundle, zero buffering, full 3-stem vocal sliders, pitch scoring, quiz mode, and one-tap sync to Mobile/Laptop for Wi-Fi-free trips. |

> [!IMPORTANT]
> **Critical Multi-OS & App Store Compliance Boundary:**
> Apple's App Store (`iOS`, `iPadOS`, `tvOS`) and Google Play (`Android`, `Android TV`) reject apps that bundle `yt-dlp` or download third-party video streams directly on-device.
> - **Our Architectural Solution:** Mobile, TV, and Web client apps **never bundle `yt-dlp`**. External URL fetching exists strictly as an **optional, user-configured CLI plugin** running only on the user's own **Desktop app or Self-Hosted Home Server**.
> - **Resilience & Maintenance:** Because `yt-dlp` is invoked as an external user-managed binary (similar to `mpv` or `PiKaraoke`), users can update `yt-dlp` independently whenever streaming sites change—without waiting for an app release. Users remain responsible for using external media sources in accordance with applicable copyrights and platform Terms of Service.

---

### 3.2 How the App Gets Lyrics (`Local` + `LRCLIB` Fallback Chain)

Lyrics follow a fast, lightweight, zero-API-key fallback chain designed to work both online and completely offline:

1. **Priority 1 — Embedded Tags & Local Sidecar Files (Instant, Offline):**
   - Reads embedded audio metadata (`SYLT` synced / `USLT` unsynced ID3 tags in MP3; `LYRICS` Vorbis comments in FLAC/Opus).
   - Reads matching sidecar files next to the audio: Enhanced Word-Level `.lrc`, standard line-synced `.lrc`, `.ass`/`.ssa` (with `\k` karaoke sweep tags), `UltraStar .txt`, `.srt`, or plain `.txt`.
2. **Priority 2 — `LRCLIB` Open Lyrics Database (Free, Open-Source, Zero Key):**
   - Queries **[LRCLIB](https://lrclib.net/)** automatically using normalized `(Title, Artist, Album, Duration)` metadata (extracted from tags or parsed from online stream titles).
   - **Self-Hosted Offline Mirror Option:** Because `LRCLIB` publishes open SQLite database dumps, the Home Server (or Desktop app) can optionally download a local mirror for **instant, 100% offline lyrics lookups** with zero external requests.
3. **Priority 3 — Burned-In Karaoke Video Pass-Through:**
   - When playing an existing karaoke `MP4` or online karaoke video that **already renders lyrics inside the video frames**, the player detects/toggles **"Video Has Lyrics"** mode—hiding the app's text overlay so lyrics never double-render, while keeping the queue, QR remote, soundboard, and key/tempo controls active!
4. **Priority 4 — Optional Future Plugins (Extensible Hook):**
   - The lyrics layer exposes a clean plugin hook so contributors can later add local Whisper transcription without bloating the core install. AI forced alignment (upgrading line `.lrc` into millisecond word sweeps) already lives outside the app, in the `ai-separator` CLI.

### 3.3 Lyric Sync Tiers & Live Playback Mechanics

Not every lyrics file has word-by-word timestamps. The renderer handles all four tiers smoothly so every song looks polished:

| Lyric Tier | Typical Source | How It Renders Live |
| :--- | :--- | :--- |
| **Tier 1: Syllable / Word-Synced** | Enhanced `.lrc` (`<mm:ss.xx>`), `.ass` (`\k`), `UltraStar .txt`, Studio-edited `.ksong` | True **KaraFun-style progressive color sweep** across each word/syllable, plus exact duet overlap timing. |
| **Tier 2: Line-Synced (Default `LRCLIB`)** | Standard `.lrc` (`[mm:ss.xx]`), `LRCLIB` API/Mirror | **Active-line highlight** (current line scales & glows, upcoming lines preview below) + optional **estimated smooth sweep** across each line's window—works immediately with zero AI processing! |
| **Tier 3: Plain Unsynced Text** | Plain `.txt` / `LRCLIB` plain fallback | Clean proportional auto-scroll + optional manual scroll on remote, plus a 1-minute **"Tap-Along Sync"** utility to tap spacebar/screen per line and save a synced `.lrc` permanently. |
| **Tier 4: Video Burned-In** | Karaoke `MP4`, online karaoke video, `MP3+CDG` | Native video or `CD+G` bitmap stream fills the stage cleanly; text lyric renderer stays suppressed unless user overrides. |

### 3.4 Keeping Audio & Lyrics Perfectly In Sync (Even During Key/Tempo Shifts)
- **Original-Media-Time Anchoring:** All lyric timestamps and pitch bars are stored in *original unstretched song milliseconds*. When a singer slows tempo to `0.85x` or speeds up to `1.15x`, the audio engine reports the exact source-media playhead position from its time-stretcher—so lyrics, video frames, and pitch bars automatically slow down or speed up with **zero recalculation and zero drift**.
- **Live `− / + 50ms` Lyric Offset Nudge:** Online videos or alternate album masters (e.g., radio edit vs music video intro) sometimes start a few seconds earlier or later than `LRCLIB` timestamps. Both the Host Controller and Guest Remote expose a quick **Timing Nudge (`-0.5s`, `-50ms`, `+50ms`, `+0.5s`)** that shifts lyrics immediately in real time and saves the offset to that song's manifest.
- **Party Loudness Normalization (`LUFS`):** Local files and online streams vary wildly in volume. Every local/cached track computes ReplayGain / integrated `LUFS` (e.g., normalized to `-14 LUFS`), and live streams pass through a gentle real-time limiter/normalizer so transitions between songs never blast or whisper in the living room.

### 3.5 Unified Song Search & Party Discovery

Guests shouldn't need to know where a song lives to find and queue it. One unified search bar combines **instant local/offline search** with **fast online lookup** across every device:

| Search Layer | Speed & Availability | How It Works |
| :--- | :--- | :--- |
| **1. Local & Offline Index** | `< 20ms` (100% offline) | Embedded full-text index (SQLite `FTS5` + trigram fuzzy matching) tolerant of party-night typos. Matches **title, artist, decade, genre, duet tag, romanized aliases** (typing `"yoru ni kakeru"` finds `"夜に駆ける"`), and even **lyric snippets** (typing a chorus phrase finds the track). Displays instant capability badges (`Offline`, `3-Stem Mix`, `Pitch Scoring`, `Duet`). |
| **2. Online Search (`yt-dlp` Adapter)** | `~1–2s` (requires LAN hub + internet) | Shown via a **"More Results Online"** section or **`Local` / `Online`** tab. Uses `yt-dlp` **flat search** (returns titles, channels, durations, thumbnails without resolving streams until picked). Triggered on submit/pause (not every keystroke) with a 10–15 minute in-memory hub cache so multiple guests searching similar tracks don't hammer external endpoints. Supports **direct URL paste** right in the search bar. |
| **3. Online Mode Filter Toggle** | Defaults to **Karaoke Video** | **`Karaoke Video` (Default)** appends `"karaoke"` to queries for instant sing-along videos in Burned-In Video Pass-Through; one-tap **`Original Song + LRCLIB`** toggle searches standard audio/official tracks and badges results that match synced `LRCLIB` lyrics (ideal for saving offline & splitting stems). |

#### Party Browsing & Multi-Device Search Ergonomics
- **Zero-Idea Party Browsing:** Quick filter pills (`Duets`, `90s`, `2000s`, `Pop`, `Rock`, `J-Pop / Anime`, `K-Pop`, `Offline Only`), smart auto-collections (*Most Sung Here*, *Recently Added*, *High-Energy Party*), and a **"Surprise Me"** randomizer when guests draw a blank.
- **Phone (QR Remote) & Desktop:** Full touch/keyboard instant fuzzy search, filter pills, and **Queue Live** for everyone (with **Queue & Save Offline** shown to the Host—and to guests only when the Host flips **"Allow Guest Downloads"** on).
- **Smart TV (`tvOS` / Android TV / Fire TV):** Because typing with a TV D-pad remote is slow, TV discovery prioritizes horizontal visual carousels, native **TV Voice Search** (Siri Remote / Google Assistant mic), and a prominent **"Scan QR to Search Faster on Your Phone"** prompt right inside the Search tab.

---

## 4. Open Song Format (`.ksong`) & Optional AI Enhancement Pipeline

### 4.1 The `.ksong` Open Bundle Specification
Every locally stored or offline-downloaded song is organized as a self-contained directory (or uncompressed `.ksong` archive for easy backup/sync):

| Component | Format | Purpose |
| :--- | :--- | :--- |
| **Song Manifest** | Structured metadata (`manifest`) | Title, artist, album, year/decade, genre, language(s), BPM, original key, duration, `LUFS` gain, saved lyric offset (`ms`), source origin, duet config, and Quiz tags. |
| **Base Audio / Video** | Opus/M4A + optional `MP4` | Fast-saved original audio/video so downloaded songs play offline immediately before AI runs. |
| **3-Track Audio Stems** *(Optional AI Upgrade)* | Opus (`instrumental`, `backing`, `lead`) | Clean backing track + harmony/chorus stem + isolated lead guide vocals for KaraFun-style independent sliders (gracefully falls back to 2-stem or single-track mode). |
| **Synced Lyrics** | Structured timed file (`lyrics`) | Line/word/syllable timestamps, singer tags (`A`, `B`, `Both`), instrumental interlude cues, and auto-generated romanization / furigana / pinyin annotations. |
| **Reference Pitch Map** *(Optional AI Upgrade)* | Compact contour (`pitch`) | Vocal F0 pitch curve and quantized target note bars derived from the lead stem for real-time pitch scoring. |
| **Visual Assets** | `cover` image + optional video | High-res artwork (drives blurred shader backgrounds) and optional muted music video or karaoke video. |

> [!TIP]
> **Storage Efficiency:** Opus at 128–160 kbps keeps a full 3-stem 4-minute `.ksong` bundle around **8–12 MB** (excluding optional video)—so 500 offline karaoke tracks take ~5 GB on a laptop or phone.

### 4.2 Optional Offline AI Enhancement CLI (`ai-separator`)
AI enhancement runs outside the karaoke app, in a standalone command-line tool (`tools/ai-separator`) the user runs on their library—overnight, or before a party—so heavy ML never competes with playback and the app stays a lean karaoke player. `ai-separator ~/Music` walks the library's `.ksong` folder bundles one at a time on GPU / Apple Silicon, writes the results into each bundle and updates its manifest; the Desktop Hub / Home Server picks each upgraded bundle up on its next folder scan, with no import step:

1. **2-Pass Open-Source Stem Separation:**
   - *Pass 1:* `BS-RoFormer` / `HTDemucs` separates `Instrumental` vs `Full Vocals`.
   - *Pass 2:* A karaoke vocal-split model (`Mel-Band-RoFormer Karaoke`) separates `Lead Vocals` vs `Backing Vocals / Harmonies` -> unlocks true 3-slider control.
2. **Word-Level Lyric Alignment:**
   - Forced alignment of the known line-synced lyrics against the vocal stems turns line timing into word sweeps; `--resync` aligns a song again after its lyrics or nudge change.
3. **Automatic Pitch-Scoring Extraction:**
   - Runs an open-source pitch tracker (`RMVPE` / `FCPE` / `CREPE`) on the isolated `lead` stem to auto-generate target melody bars for SingStar/UltraStar-style scoring.

In the app itself:

1. **Offline Multi-Script Reading Aids:**
   - Local language libraries auto-generate toggleable Furigana/Romaji (Japanese), Romanization (Korean), and Pinyin (Chinese) from fetched lyrics—100% offline.
2. **Lightweight Studio / Sync Editor:**
   - Built-in Web/Desktop tool to tap-sync plain lyrics, fine-tune offsets, tag **Duet Parts (`Singer A` / `Singer B` / `Both`)**, or swap artwork/video.

---

## 5. Audio Engine, DSP & Flexible Microphone Architecture

### 5.1 Multi-Track Playback & Real-Time DSP
- **Sample-Accurate 3-Stem Mixer:** Decodes `instrumental`, `backing`, and `lead` streams locked to the exact same internal sample rate (`48 kHz`) and sample index, with smooth real-time gain sliders and quick presets (*Full Backing*, *Guide Vocals*, *Acapella*).
- **Real-Time Pitch (Key) & Tempo Shifting:**
  - Independent pitch shift (`-6` to `+6` semitones, expandable to `±12`) and tempo adjustment (`0.75x` to `1.25x`) applied uniformly across all active stems (or single-track audio for fast-saved/live tracks) using a phase-vocoder DSP engine (e.g., Signalsmith Stretch or Rubber Band).
  - **Pitch-Scoring Sync:** Shifting song key by `+2` semitones automatically shifts target pitch bars by `+2` semitones so scoring stays accurate.
- **Master Clock Synchronization:** The hardware audio output sample counter drives lyric sweep, pitch scroll, countdown dots, and background video frame timing.

### 5.2 Flexible Microphone & Scoring System (3 Modes)

| Mic Mode | Hardware Needed | How Audio & Scoring Work | Best For |
| :--- | :--- | :--- | :--- |
| **1. No-Mic Casual Mode** | None | Pitch bar and mic scoring cleanly hide; pure sing-along mode. | Spontaneous living-room singing, quiet nights, TV-only setups. |
| **2. Phone-as-a-Mic (Telemetry Default)** | Guests' smartphones on LAN | **Zero-Echo Design:** The guest's phone runs lightweight pitch detection *locally on the phone* and streams compact timestamped pitch telemetry (`Hz`, `confidence`, `energy`) over LAN WebSocket/WebRTC DataChannel with clock-offset sync. Voice is **not** played back through the TV speakers—preventing speech-jamming Wi-Fi echo while powering live pitch bars and scores! *(Optional experimental "Voice Relay" toggle with explicit latency warning.)* | Parties with no dedicated mics; instant 1-player or 2-player duet scoring. |
| **3. Host Hardware Mics** | USB mics, wireless mic receivers, or 2-ch XLR interface on host | Low-latency native audio capture on host device (Desktop/TV/Mobile USB-C). Supports dual channels (Mic 1 = Singer A, Mic 2 = Singer B), direct local vocal monitoring with optional reverb/compression, and direct host-side pitch tracking. | Dedicated home KTV setups and maximum sound quality. |

### 5.3 Living-Room Latency Calibration Wizard
TVs, HDMI ARC soundbars, and Bluetooth speakers often introduce `40–250ms` of audio delay. A built-in **30-second Calibration Wizard** (visual beat flash + tap/clap sync) stores a per-output-device offset profile (`Audio-to-Visual ms` and `Mic-to-Audio ms`) so lyrics and pitch bars always feel locked to the beat.

---

## 6. Lyric Renderer, Multi-Script Support & Pluggable Themes

### 6.1 Multi-Script & Duet Capabilities
- **Smooth Sweep & Active-Line Rendering:** Works seamlessly with both syllable-timed lyrics (progressive fill sweep) and standard line-timed `LRCLIB` lyrics (kinetic highlight + optional estimated sweep), with countdown dots (`3 · 2 · 1`) before vocal entrances after long instrumentals.
- **Duet Color-Coding:** Configurable high-contrast singer colors (e.g., Cyan for Singer A, Magenta/Coral for Singer B, Gold/White for Both) with singer badges and split-line layout for overlapping vocals.
- **Toggleable Reading Guides (Ruby Track):** Live toggle on display or remote to show/hide Furigana, Romaji, Korean Romanization, or Pinyin above lyrics.

### 6.2 Pluggable Visual Themes (Switchable Live)
Themes decouple cleanly from playback via a **Stage Renderer Interface**:
1. **KaraFun Classic:** High-contrast bold lyrics centered over subtle animated gradients or video, with an unobtrusive "Up Next" bar and corner QR code.
2. **Modern Lyrics-First (Apple Music Sing Style):** Fluid kinetic typography with active-line focus, sharp uncoloured surrounding lines, and beat-reactive blurred album-art shader background.
3. **Arcade Pitch-Bar (UltraStar / SingStar Style):** Top/center scrolling piano-roll showing target vocal pitch notes (2 lanes for Duets), real-time glowing singer pitch trail, phrase ratings (`Perfect!`, `Great!`), and live score/combo counter, with lyrics anchored below.
4. **Music Video / Ambient Visualizer:** Full-screen background video (or burned-in karaoke video) or GPU audio-reactive visualizer with high-legibility outlined lyrics.

### 6.3 Dual-Screen & Casting Architecture
- **Desktop Dual-Screen:** One-click **"Launch Stage Screen"** opens a dedicated borderless fullscreen window for a connected TV/projector (lyrics + animations + QR only), while the primary laptop screen remains a full **Controller Dashboard** (search, queue, stem sliders, timing nudge, soundboard, offline download status).
- **Web Stage & Casting:**
  - **Instant TV Browser Stage:** Any Smart TV or streaming box with a browser opens a clean Stage URL paired to the room—working immediately even before native TV apps launch.
  - **AirPlay & Chromecast:** Mobile/Web apps support native casting (AirPlay mirroring or a dedicated Chromecast Web Receiver synced to room state).

---

## 7. Party Room, Zero-Login QR Remote & Interactive Games

### 7.1 Zero-Login QR Join Flow
1. The Stage screen displays a corner **QR Code + Short Room Code** (auto-expands between songs or on demand).
2. Guests scan with their phone camera -> opens the lightweight **Guest Web Remote** directly in Safari/Chrome (no app install, no account, no password).
3. Guests enter a **Display Name** and pick an **Emoji/Color Avatar** (saved locally in their browser for the night) -> ready immediately.

### 7.2 Guest Remote & Smart Queue Experience
- **Unified Search (Local + Online):** Guests search local/cached `.ksong` tracks first (badged with *"Stems Ready"* / *"Offline"*) with an optional **"Search Online"** tab powered by the Desktop/Server external adapter (guests can either queue live or request *"Save Offline"*).
- **Pre-Flight Song Options:** Set preferred **Key Shift**, **Guide Vocal Level**, and optionally tag a **Duet Partner** from current room guests when queueing.
- **Fair Singer Rotation:** Auto-interleaves queued songs round-robin by singer so no one hogs the mic (toggleable to FIFO or manual host drag-and-drop), paired with a 5-second **"Up Next"** handoff card between tracks.
- **Live Companion Controls:** Active singers can adjust key/tempo/vocals/lyric-offset live from their phone, tap **"Use My Phone as Mic"**, or fire rate-limited **Reactions & Soundboard SFX** (applause, drumroll, airhorn, floating emojis).

### 7.3 Jackbox-Style Party Games (Powered by Your Library)
- **Music Quiz (Blind Test):** Plays a 10–15 second clip—with fun modifiers powered by `.ksong` stems (*"Instrumental Only!"*, *"Vocals Only!"*, *"Normal Clip"*). Guests answer on their phones with a live TV scoreboard.
- **Finish the Lyric:** Plays up to a chorus line, mutes the vocal and blanks the words on TV, and lets singers or phone guests complete it.
- **Duet Roulette:** Spins a virtual wheel pairing two random guests with a song matching a chosen decade/vibe.

---

## 8. Multi-OS Tech Stack, Shared Go Core & Access Control

### 8.1 Locked Platform Stack Matrix
| Platform | Chosen Tech Stack | Audio & DSP Engine | Primary Role & Rollout |
| :--- | :--- | :--- | :--- |
| **Web / PWA** | **TanStack Start** (SPA mode + PWA Service Worker + TanStack Query `offlineFirst`) | Web Audio API + `AudioWorklet` + WASM DSP (Signalsmith Stretch / Rubber Band) | Guest QR Remote, Browser Player, Offline PWA (`OPFS`), Cast Receiver, Sync Editor, Instant TV Browser Stage (**Phase 1–2**). |
| **Desktop** | **MyGo (`mygo.run`)** — pure Go (`CGO_ENABLED=0`) backend + system webview rendering the **same TanStack Start UI** with typed TS IPC | Shared Web Audio + `AudioWorklet` + WASM DSP inside webview (keeps MyGo 100% pure-Go / zero-CGO), optional native mic helper later | Living-Room Hub: local `.ksong` folders, native Dual-Screen (Controller + Borderless Stage windows), embedded LAN Party Room server, optional local `yt-dlp` adapter (**Phase 1–2**). |
| **Self-Hosted Server** | **Separate Pure-Go Core Binary / Docker Image** (reusing the exact same Go packages as MyGo Desktop + embedding the static TanStack Start PWA build) | N/A (streams audio/video + manages metadata, `LRCLIB`, `yt-dlp`, sync, and rooms) | Always-on home NAS/PC hub, offline `LRCLIB` SQLite mirror, server-side `yt-dlp` adapter, serving bundles the optional `ai-separator` CLI upgraded (**Phase 3**). |
| **Apple Native (Mobile + TV)** | **Swift + SwiftUI** (shared Swift core across **iOS, iPadOS, and Apple TV `tvOS`**) | Native `AVAudioEngine` (hardware-accelerated pitch/tempo + low-latency mic capture + C++ Signalsmith Stretch via Swift interop) | Portable offline `.ksong` player, native AirPlay, Phone-as-a-Mic (**Phase 3**), and dedicated 10-foot Apple TV app sharing ~80% Swift logic (**Phase 4**). |
| **Android Native (Mobile + TV)** | **Kotlin + Jetpack Compose** (shared Kotlin core across **Android, Android TV / Google TV, and Fire TV**) | Native `Oboe` + C++ DSP via JNI/NDK | Portable offline `.ksong` player, native Google Cast, Phone-as-a-Mic (**Phase 3**), and dedicated 10-foot Android TV / Fire TV app sharing ~80% Kotlin logic (**Phase 4**). |
| **Optional ai-separator CLI** | **Python Command-Line Tool / Docker Image** (`BS-RoFormer`, `Mel-Band-RoFormer Karaoke`, MMS forced alignment, `RMVPE`) | Offline batch DSP/ML processing | Standalone tool the user runs on their library, upgrading `.ksong` bundles in place into 3-stem + word-synced + pitch-scored bundles; the core only reads the result (**Phase 3**). |

---

### 8.2 Why the Self-Hosted Server Should Be a Separate Shared Go Core (Not Inside TanStack Start)

Because Desktop uses **MyGo (`Go`)** and must also run standalone with an embedded LAN hub, keeping the server in a **shared pure-Go core** instead of inside TanStack Start's Node runtime eliminates backend duplication completely:

```mermaid
flowchart TD
    subgraph SharedUI ["Shared Web Frontend (TypeScript)"]
        TSStart["TanStack Start App (SPA + PWA Static Build)"]
    end

    subgraph SharedGo ["Shared Pure-Go Backend Core (CGO_ENABLED=0)"]
        GoCore["Library Scanner + SQLite FTS5 + LRCLIB + yt-dlp Adapter + Party Room WS + mDNS"]
    end

    subgraph Targets ["Zero-Duplication Build Targets"]
        ServerBin["Standalone Self-Hosted Server (Single Go Binary / Docker Image)"]
        MyGoApp["MyGo Desktop App (macOS / Windows / Linux + Dual Windows + Typed IPC)"]
        AppleApp["Native SwiftUI Apps (iOS / iPadOS / Apple TV)"]
        AndroidApp["Native Kotlin Apps (Android / Android TV / Fire TV)"]
    end

    TSStart -- "Embedded Static PWA Assets" --> ServerBin
    TSStart -- "Loaded in System Webview" --> MyGoApp
    GoCore -- "Compiled Into" --> ServerBin
    GoCore -- "Imported Directly Into" --> MyGoApp
    ServerBin -. "REST + WebSocket API" .-> AppleApp
    ServerBin -. "REST + WebSocket API" .-> AndroidApp
    MyGoApp -. "Embedded LAN API" .-> AppleApp
    MyGoApp -. "Embedded LAN API" .-> AndroidApp
```

- **Zero Duplicated Logic:** Library indexing (`modernc.org/sqlite` with pure-Go `FTS5`), `LRCLIB` lookups, `yt-dlp` CLI orchestration, `.ksong` streaming, and WebSocket Party Rooms are written **once in Go** and compiled directly into both the standalone Docker server and the MyGo Desktop app.
- **Single-Binary Self-Hosting:** `TanStack Start` in **SPA + PWA mode** builds a static asset bundle (`/_shell.html` + JS/CSS + Service Worker) that the Go server embeds directly—meaning self-hosters run **one lightweight Go binary/container** with zero Node/Bun server needed at runtime!
- **Why Going Native on Mobile Pays Off Huge for TV:** Writing native SwiftUI for iOS automatically unlocks **Apple TV (`tvOS`)** with ~80% shared Swift code and zero `WKWebView` restrictions; writing native Kotlin/Compose for Android similarly shares ~80% code with **Android TV / Fire TV**, with rock-solid native audio latency, AirPlay, and Google Cast.

---

### 8.3 Access Control & Login Model (No Heavy Auth Required)

A personal/home karaoke app should **never** gate living-room fun behind sign-up screens, emails, or OAuth flows. Instead, use a layered, friction-free access model:

| Scenario | Auth Requirement | How It Works |
| :--- | :--- | :--- |
| **Standalone Local Use** (Desktop / Mobile) | **No Login** | Opens straight into your local library and player. |
| **Party Guests via QR Code (LAN)** | **No Login** | Guest scans QR, picks a nickname + emoji avatar -> receives an ephemeral room token stored in browser localStorage for the session. |
| **Host Controls at a House Party (LAN)** | **Optional 4-Digit Host PIN** | Off by default for trusted family/friends; toggleable on big parties to protect skipping songs, clearing queues, deleting files, or triggering server downloads/settings. |
| **Optional Household Singer Profiles** | **Passwordless Profile Picker** | Like Netflix/Switch profiles: tap your avatar on TV/Desktop to remember preferred key shifts, favorites, singing history, and high scores—no passwords. |
| **Exposing Home Server to the Internet** *(Optional)* | **Single Admin Password / API Token** | Disabled on LAN by default. If a user exposes their server remotely, enable a simple Admin Password/Token (or place behind Tailscale / Cloudflare Access / Authelia) plus an optional Room Join Code so strangers cannot join. |

---

### 8.4 Single Shared Frontend: Running TanStack Start Inside MyGo (No Separate React App!)

You do **not** need to maintain a separate React app for Desktop. Because MyGo loads any Vite-based web frontend via `devUrl` (during `mygo dev` for instant HMR) and embeds the static `frontendDist` output into the Go executable (during `mygo build`, served over `mygo://localhost/`), **one single TanStack Start app powers both Web PWA and MyGo Desktop**—provided we follow two clean rules:

1. **SPA + PWA Static Output Mode (No Node-Only Server Functions for Core Features):**
   - Configure TanStack Start in **SPA mode** (`spa: { enabled: true }`) outputting a static asset bundle + standard `index.html` fallback shell (mapping the SPA shell entry cleanly for both MyGo's embedded asset handler and the standalone Go server).
   - Keep **100% of backend APIs and realtime sync** inside the **Shared Pure-Go Core** (REST + WebSocket) rather than Node-only `createServerFn` calls—so every route works identically across the Web PWA, Docker Go Server, and MyGo Desktop binary.
2. **Thin Runtime Bridge (`PlatformAdapter`):**
   - Isolate the tiny set of desktop-only capabilities behind a single frontend interface:
     - **When running inside MyGo Desktop:** Invokes MyGo's auto-generated typed TypeScript IPC bindings (native folder picker, open/close borderless 2nd-monitor Stage window, toggle embedded LAN Party Server, read local `yt-dlp` binary status, native menus/tray).
     - **When running in Web / PWA:** Gracefully maps to standard browser APIs (Fullscreen/Cast Stage view, `OPFS` offline cache, remote server connection settings) while hiding desktop-only controls.

---

### 8.5 Custom Design System (Base UI + Owned shadcn-Style Components)

Instead of adopting an opinionated pre-styled UI kit, we build our own **owned, shadcn-style component system** on top of **Base UI** (headless, accessible, unstyled primitives) shared seamlessly between **Web PWA, QR Guest Remote, and MyGo Desktop**:

- **Headless Foundation:** **Base UI** primitives (`Dialog`, `Drawer`/`Sheet`, `Slider`, `Tabs`, `Select`, `Switch`, `Popover`, `Menu`, `Tooltip`, `Toast`) paired with Tailwind CSS + semantic CSS variable tokens in a shared `packages/ui` library—giving full keyboard/focus accessibility and zero visual lock-in.
- **Karaoke-First 3-Surface Design Language:**
  1. **Controller Console (Desktop & Tablet):** Low-light studio aesthetic (deep slate/obsidian surfaces, crisp hairline borders, tactile Base UI precision sliders for `Instrumental` / `Backing` / `Lead` / `Key` / `Tempo`, instant `Cmd+K` song search, drag-and-drop queue).
  2. **Guest QR Remote (Mobile Web):** Dim-living-room thumb-first layout (oversized `48px+` touch targets, bottom sheet song queue & key preset selector, sticky Now-Playing mini-bar, tactile Soundboard SFX pad grid).
  3. **Stage Display (TV / Projector / Dual-Screen):** Distraction-free 10-foot theatrical surface (OLED true-black / blurred-cover shader canvases, high-contrast color-blind-safe duet palettes, smooth GPU-composited lyric sweeps).
- **Cross-Platform Design Token Parity:** Define core design tokens (color semantics, duet singer slots, spacing, border radii, typography scales, theme presets) in a single shared token file (`tokens`) so **Web/Desktop CSS variables**, **Native SwiftUI (`iOS`/`tvOS`)**, and **Native Jetpack Compose (`Android`/`Android TV`)** look and feel unmistakably like one cohesive product.

---

## 9. Offline Mode & Sync Architecture

1. **Content-Addressed Library Index:** The Desktop Hub / Home Server maintains a lightweight catalog index with version hashes per `.ksong` bundle (plus thumbnails and lyrics text so browsing works even offline).
2. **One-Tap Offline Downloads (From Server OR Online Adapter):**
   - **From Online Streams:** Tap **"Save Offline"** on Desktop/Server to cache an online track via `yt-dlp` + `LRCLIB` into a local `.ksong` bundle (stems and pitch come later from the `ai-separator` CLI).
   - **Device-to-Device Sync:** Download individual songs, playlists, or a **"Party Pack"** from your Home Server/Desktop to your phone, tablet, or travel laptop over LAN—choosing **"Audio + Lyrics Only" (~10 MB/song)** or **"Include Video"**.
3. **Storage Engines by Platform:**
   - **Desktop / Mobile / TV:** Local filesystem bundle directory + local SQLite catalog index (plus optional offline `LRCLIB` SQLite mirror on Desktop/Server).
   - **Web / PWA:** Origin Private File System (`OPFS`) + IndexedDB metadata index for offline browser playback.
4. **Offline Party Continuity:** Once downloaded to a Desktop or Mobile host, playback, stem mixing, pitch/tempo shift, lyric rendering, and LAN QR party rooms work with **zero internet connection**.

---

## 10. Phased Rollout Roadmap (Milestone Plan)

```mermaid
flowchart LR
    P0["Phase 0: Specs & Stack Lock"] --> P1["Phase 1: Core Player, Local + LRCLIB & yt-dlp Adapter"]
    P1 --> P2["Phase 2: Living-Room Party Mode (QR Remote + Dual-Screen)"]
    P2 --> P3["Phase 3: Hybrid Server, AI Stems, Offline Sync, Mobile & Mics"]
    P3 --> P4["Phase 4: Dedicated Smart TV Apps & Party Games"]
```

### Phase 0 — Architecture & Spec Finalization (Now)
- Confirm the Shared Pure-Go Core architecture, No-Login + Host PIN model, project name, and open-source license.
- Finalize the `.ksong` bundle schema, Go REST/WebSocket Party Protocol (shared across Web, Desktop, Swift, and Kotlin clients), and `LRCLIB` lookup/caching rules.
- Define UX wireframes for **Stage Display**, **Host Controller**, and **Guest Mobile QR Remote**.

### Phase 1 — Core Player, Local Library, `LRCLIB` & External Media Adapter (TanStack Start PWA + MyGo Desktop)
- Shared Go Core packages: local folder loader (`MP3`/`FLAC`/`MP4`, `.lrc`/`.ass`, `UltraStar .txt`, `MP3+CDG`), `.ksong` reader, pure-Go SQLite `FTS5` search index, `LRCLIB` client, and optional user-installed `yt-dlp` CLI adapter (**Online Live Play** + **"Save Offline"**).
- **TanStack Start (SPA/PWA)** frontend + Web Audio `AudioWorklet` WASM DSP engine: pitch/key shift, tempo control (anchored to media time), `LUFS` loudness normalization, live `− / + 50ms` lyric offset nudge, and burned-in karaoke video pass-through toggle.
- **MyGo Desktop App** wrapping the Go Core + TanStack Start UI with typed TypeScript IPC.
- Pluggable Lyric Renderer: *KaraFun Classic* and *Modern Lyrics-First* themes with duet color-coding and toggleable multi-script reading guides.

### Phase 2 — Living-Room Party Mode (QR Remote & Dual-Screen)
- Embedded LAN Party Room coordinator inside the Go Core (WebSocket sync + `mDNS` discovery + optional 4-digit Host PIN).
- Zero-Login QR Guest Web Remote (served directly by MyGo Desktop / Go Server using the same TanStack Start PWA): nickname/avatar entry, unified local + online search, song queueing with key/vocal presets, duet partner tagging, and live soundboard/emoji reactions.
- Smart Fair Singer Rotation queue + "Up Next" stage interstitials.
- **MyGo Native Multi-Window Dual-Screen Mode** (borderless fullscreen Stage window + laptop Controller) and Instant TV Browser Stage / Cast Receiver.

### Phase 3 — Standalone Self-Hosted Go Server, AI 3-Stem/Pitch Pipeline, Offline Sync & Native Mobile
- **Standalone Self-Hosted Go Server** (single binary + Docker image embedding the TanStack Start PWA, watched folders, optional offline `LRCLIB` SQLite mirror, server-side `yt-dlp` adapter, optional remote Admin Password/Token, and built-in **Sync & Duet Studio Editor**).
- Standalone Python `ai-separator` CLI: 2-pass 3-stem separation (`instrumental`/`backing`/`lead`), word-level lyric alignment and F0 pitch contour extraction, upgrading saved `.ksong` bundles in place.
- Offline bundle sync & "Party Pack" downloads across Desktop, Web PWA (`OPFS`), and Mobile.
- **Native Mobile Apps:** SwiftUI (`iOS`/`iPadOS` with `AVAudioEngine` + AirPlay) and Kotlin/Jetpack Compose (`Android` with `Oboe` + Google Cast).
- Flexible Microphone Scoring Engine: Hardware USB/XLR mic capture, zero-echo Phone-as-a-Mic pitch telemetry, Latency Calibration Wizard, and the **Arcade Pitch-Bar** theme.

### Phase 4 — Dedicated Native Smart TV Apps & Party Games
- **Native Smart TV Apps** reusing ~80% of the Phase 3 native mobile cores: SwiftUI for **Apple TV (`tvOS`)** and Kotlin/Compose for **Android TV / Google TV & Fire TV**, with 10-foot D-pad focus navigation and native TV Voice Search.
- Jackbox-style Party Games: **Music Quiz (Stem-Powered Blind Test)**, **Finish the Lyric**, and **Duet Roulette**.
- Community theme/plugin documentation & public open-source release polish.

---

## 11. Monorepo Folder Blueprint

A **polyglot monorepo** keeps shared schemas, design tokens, the pure-Go backend core, the unified TanStack Start frontend, native Apple/Android clients, and the optional Python `ai-separator` CLI cleanly decoupled with strict one-way dependencies.

### 11.1 Workspace Directory & Ownership Map

| Path | Stack / Runtime | Responsibility & Owned Modules |
| :--- | :--- | :--- |
| `core/` | **Pure Go (`CGO_ENABLED=0`)** | Shared backend library imported by **both** `apps/server` and `apps/desktop` (zero duplicated logic). |
| `core/library/` | Go | Folder watcher, `.ksong` bundle reader/writer, `LUFS` loudness metadata, legacy `UltraStar`/`CD+G`/`.lrc`/`.ass` importers. |
| `core/index/` | Go + pure-Go SQLite (`modernc.org/sqlite`) | SQLite `FTS5` trigram/fuzzy/romanized/lyric-snippet search index, playlists, play history, and content-hash sync manifest. |
| `core/lyrics/` | Go | Embedded ID3/Vorbis tag parser, sidecar `.lrc`/`.ass` parser, `LRCLIB` HTTP client, optional offline `LRCLIB` SQLite mirror, and reading-guide hooks. |
| `core/sources/` | Go | Pluggable Media Source Connector interface, user-installed `yt-dlp` CLI adapter, TTL flat-search cache, HTTP stream proxy, and offline downloader. |
| `core/party/` | Go | Party Room state machine, Fair Singer Rotation interleaver, ephemeral guest tokens, optional 4-digit Host PIN guard, WebSocket hub, and Party Quiz engine. |
| `core/api/` | Go | Versioned `/api/v1` REST router, byte-range media streaming (`Range` headers), `/ws/room/:roomId` WebSocket handler, and `mDNS` LAN advertisement. |
| `apps/server/` | **Go Binary + Docker** | Standalone self-hosted server wiring `core/*`, embedding the static `apps/web` SPA/PWA build, and adding optional remote Admin Token auth. |
| `apps/desktop/` | **MyGo (`mygo.run`)** | Lightweight cross-platform Desktop app (macOS/Windows/Linux) importing `core/*`, managing dual windows (Controller + Borderless Stage), system tray, native folder pickers, and generated TypeScript IPC bindings. |
| `apps/web/` | **TanStack Start (SPA + PWA)** | Single React/TS frontend powering Browser Player, Offline PWA (`OPFS`), Guest QR Remote, Cast Receiver, Sync Editor, AND MyGo Desktop webviews—abstracted via a thin `PlatformAdapter`. |
| `packages/ui/` | **Base UI + Tailwind CSS** | Owned shadcn-style design system built on unstyled **Base UI** primitives, consuming `packages/tokens/`. |
| `packages/audio-web/` | **TypeScript + WASM (`AudioWorklet`)** | Synchronized 3-stem mixer, Signalsmith Stretch / Rubber Band WASM pitch & tempo engine, master media clock, and browser Phone-as-a-Mic pitch detector. |
| `packages/tokens/` | **Design Tokens (JSON → CSS / Swift / Kotlin)** | Single source of truth for palette, spacing, radii, typography, duet singer colors, and lyric theme definitions across all platforms. |
| `packages/protocol/` | **OpenAPI + AsyncAPI + JSON Schemas** | Authoritative contracts for `.ksong` manifests, lyrics, pitch maps, REST endpoints, and WebSocket events—driving generated types for Go, TS, Swift, and Kotlin. |
| `apps/apple/` | **Swift + SwiftUI (Xcode Workspace)** | Shared `KaraokeCore` Swift Package (API/WS client, `.ksong` store, `AVAudioEngine` DSP, AirPlay) powering both **iOS/iPadOS** and **Apple TV (`tvOS`)** app targets. |
| `apps/android/` | **Kotlin + Jetpack Compose (Gradle)** | Shared `:core-karaoke` module (API/WS client, `.ksong` store, `Oboe`/C++ NDK DSP, Google Cast) powering both **Android Mobile** and **Android TV / Fire TV** targets. |
| `tools/ai-separator/` | **Python CLI (uv / Docker)** | Optional standalone tool run on the library: 2-pass stem separation (`BS-RoFormer` + `Mel-Band-RoFormer Karaoke`), word-level lyric alignment, and F0 pitch extraction (`RMVPE`), written into `.ksong` bundles in place. |

### 11.2 Clean One-Way Dependency Flow

```mermaid
flowchart TD
    Protocol["packages/protocol (Schemas & API Specs)"] --> GoCore["core/* (Shared Pure-Go Core)"]
    Protocol --> WebApp["apps/web (TanStack Start PWA)"]
    Protocol --> NativeApps["apps/apple & apps/android (SwiftUI / Kotlin)"]

    Tokens["packages/tokens"] --> UIKit["packages/ui (Base UI Design System)"]
    Tokens --> NativeApps
    UIKit --> WebApp
    AudioWeb["packages/audio-web (WASM DSP)"] --> WebApp

    GoCore --> Server["apps/server (Standalone Go Binary / Docker)"]
    GoCore --> Desktop["apps/desktop (MyGo App)"]
    WebApp -- "Embedded Static SPA Build" --> Server
    WebApp -- "System Webview + MyGo IPC" --> Desktop

    Protocol --> AITool["tools/ai-separator (Python CLI)"]
    AITool -. "Upgraded .ksong Bundles on Disk" .-> GoCore
    Server -. "REST + WebSocket + Byte-Range Streams" .-> NativeApps
    Desktop -. "Embedded LAN API" .-> NativeApps
```

### 11.3 Single Monorepo Governance, Path-Filtered CI & Release Tagging

Keeping everything in **one single monorepo** keeps schema, token, Go Core, and UI changes atomic while avoiding cross-platform CI bloat through strict scoping:

| Concern | Monorepo Convention |
| :--- | :--- |
| **Path-Filtered CI Pipelines** | Separate workflows triggered strictly by changed paths: **Go Core/Server** (`core/**`, `apps/server/**`, `packages/protocol/**`), **Web & UI** (`apps/web/**`, `packages/ui/**`, `packages/audio-web/**`, `packages/tokens/**`), **MyGo Desktop** (`apps/desktop/**`, `core/**`, `apps/web/**`), **Apple Native** (`apps/apple/**`, `packages/protocol/**`, `packages/tokens/**`), **Android Native** (`apps/android/**`, `packages/protocol/**`, `packages/tokens/**`), and **ai-separator CLI** (`tools/ai-separator/**`). |
| **Independent Prefixed Release Tags** | Each deployable artifact versions independently without forcing lockstep App Store releases: `server/vX.Y.Z`, `desktop/vX.Y.Z`, `ios/vX.Y.Z`, `tvos/vX.Y.Z`, `android/vX.Y.Z`, `ai-separator/vX.Y.Z` (all sharing a single `protocolVersion` compatibility check in `/api/v1/system/info`). |
| **Tooling Hygiene** | Root workspace tooling manages JS/TS (`bun` / `pnpm` workspaces for `apps/web` + `packages/*`) alongside a root `go.work` linking `core`, `apps/server`, and `apps/desktop`; never commit ML model weights or large sample audio to git (AI models download at runtime/container start). |
| **Clean Future Escape Hatch** | Because `apps/apple` and `apps/android` communicate solely through versioned HTTP/WebSocket contracts, and `tools/ai-separator` solely through the `.ksong` format (both in `packages/protocol`), any of them can be cleanly split out later if contributor scale ever warrants it. |

---

## 12. `.ksong` Open Bundle Data Model Specification

Each `.ksong` track lives as either a local directory (`<song-id>.ksong/`) or an **uncompressed ZIP archive** (`STORE` compression method with `.ksong` extension so HTTP `Range` seeking works directly on audio/video entries without unzipping!).

### 12.1 `manifest` Schema (Song Identity, Capabilities & Sync Hashes)

| Field | Type | Required | Purpose |
| :--- | :--- | :--- | :--- |
| `schemaVersion` | Integer | Yes | Bundle spec version (starts at `1`) for safe forward migrations. |
| `id` | String (ULID/UUID) | Yes | Stable track identifier across Desktop, Home Server, Mobile, and TV sync. |
| `title` / `artist` / `featuredArtists` | String / String[] | Yes (`title`, `artist`) | Primary display & search metadata. |
| `album` / `year` / `decade` / `genres` | String / Int / String[] | Optional | Powers filters, playlists, and Music Quiz metadata. |
| `languages` / `romanizedAliases` | String[] | Optional | ISO language codes (`en`, `ja`, `ko`, `zh`) + searchable romanized title/artist aliases. |
| `durationMs` | Integer | Yes | Exact original media duration in milliseconds. |
| `bpm` / `originalKey` | Number / String | Optional | Original tempo & musical key (e.g., `"C#m"`) for key-shift display & mood filters. |
| `lufsGainDb` | Number | Optional | Precomputed loudness normalization offset targeting `-14 LUFS`. |
| `lyricOffsetMs` | Integer | Yes (default `0`) | Persisted user timing nudge (`− / + ms`) applied live to lyrics & pitch bars. |
| `duetMode` & `singers` | Enum + List | Yes | `solo` \| `duet` \| `group`, plus singer slot definitions (`id`, default label, color slot). |
| `capabilities` | Flags object | Yes | Fast UI badges: `hasThreeStems`, `hasTwoStems`, `hasWordSync`, `hasPitchMap`, `hasVideo`, `videoHasBurnedLyrics`. |
| `assets` | Map of File Entries | Yes | Relative path, MIME type, byte size, and **SHA-256 content hash** for every file (`baseAudio`, `instrumental`, `backing`, `lead`, `lyrics`, `pitch`, `cover`, `video`)—enables delta offline sync. |
| `source` | Object | Optional | Origin audit info (`local_folder`, `legacy_ultrastar`, `legacy_cdg`, `external_adapter`), original source reference, and timestamps. |
| `quizHints` | Object | Optional | Auto-detected chorus snippet window (`chorusStartMs`, `chorusEndMs`) and alternate accepted title answers for instant Party Quiz rounds. |

### 12.2 `lyrics` Schema (Multi-Tier, Duet & Multi-Script)

| Level | Key Fields | Behavior & Edge-Case Handling |
| :--- | :--- | :--- |
| **Document Header** | `formatVersion`, `timingGranularity` (`syllable` \| `word` \| `line` \| `plain`), `defaultLanguage`, `availableReadingGuides` (`furigana`, `romaji`, `korean_rom`, `pinyin`) | Tells every renderer (Web, SwiftUI, Compose) whether to animate exact syllable sweeps, active-line highlights with optional estimated sweep, or plain scroll. |
| **Sections** | `type` (`intro`, `verse`, `chorus`, `bridge`, `outro`), `startMs`, `endMs` | Enables jump-to-chorus in the Sync Editor and auto-generates Music Quiz / Finish-the-Lyric clips. |
| **Lines** | `id`, `startMs`, `endMs`, `singer` (`A` \| `B` \| `both` \| `backing`), `lane` (`0` \| `1`), `text`, `tokens[]` | `lane` explicitly separates simultaneous overlapping duet lines so Singer A (top lane) and Singer B (bottom lane) never collide visually. |
| **Tokens / Words** | `text`, `startMs`, `endMs`, `ruby` (optional map per reading guide), `syllables[]` (optional `text`, `startMs`, `endMs`) | Supports both Latin word/syllable timing and CJK ruby furigana/pinyin annotations aligned cleanly above each word. |
| **Interludes** | `startMs`, `endMs`, `showCountdown` (Boolean) | Automatically triggers `3 · 2 · 1` entrance dots whenever instrumental breaks exceed a threshold (e.g., `> 6 seconds`). |

### 12.3 `pitch` Reference Contour Schema (Real-Time Scoring)

| Field | Format | Purpose |
| :--- | :--- | :--- |
| `sampleIntervalMs` | Integer (e.g., `20`) | Fixed time step for compact pitch frames. |
| `originalKey` & `vocalRangeMidi` | String + `{ minMidi, maxMidi }` | Displays song vocal range difficulty and can recommend a comfortable key shift for a singer's range. |
| `notes[]` | Array of Note Objects (`startMs`, `endMs`, `midiNote`, `singer`, `isGoldenNote`, `lineId`) | Quantized target melody bars rendered in the **Arcade Pitch-Bar** theme (auto-shifted live by current `keyShift` semitones!). |
| `rawContour` | Compact quantized array (`midiFloat`, `confidence`) | Optional fine-grained F0 reference for vibrato/slide tolerance in scoring. |

### 12.4 Core Local SQLite Schema (`core/index/` — Pure-Go SQLite + `FTS5`)

| Table | Purpose |
| :--- | :--- |
| `songs` | Denormalized manifest index (`id`, metadata, capabilities, `bundlePath`, `manifestHash`, `playCount`, `lastPlayedAt`, `createdAt`) for instant browsing & sorting. |
| `songs_fts` | Virtual `FTS5` table indexing `title`, `artist`, `romanizedAliases`, `genres`, `tags`, and normalized plain lyrics text for `< 20ms` typo-tolerant & lyric-snippet search. |
| `playlists` & `playlist_items` | User playlists and offline "Party Packs" with ordered tracks. |
| `singer_profiles` | Optional passwordless household avatars storing preferred `keyShift` per song, favorite song IDs, and high scores. |
| `sing_history` | Chronological log of performed tracks, singer names, key used, and scores (powers *Most Sung Here* collection). |
| `jobs` | Persistent queue for `offline_download` (`yt-dlp`) fetches (`queued`, `running`, `done`, `failed`, `cancelled`); stems and word sync run outside the app, in the `ai-separator` CLI. |
| `device_calibration` | Saved per-output-device `audioToVisualMs` and `micToAudioMs` offsets from the Latency Calibration Wizard. |

---

## 13. Go REST API & Real-Time WebSocket Party Protocol

All clients (TanStack Start Web/PWA, MyGo Desktop, Native SwiftUI iOS/tvOS, Native Kotlin Android/TV) communicate through the exact same versioned HTTP + WebSocket contract served by `core/api/`.

### 13.1 Versioned REST API (`/api/v1`)

| Domain | Endpoints | Key Details |
| :--- | :--- | :--- |
| **System & Auth** | `GET /system/info`<br>`POST /auth/host-pin`<br>`POST /auth/admin-token` | Reports server capabilities (`ytDlpAvailable`, `lrclibMirrorReady`, `hostPinEnabled`, `guestDownloadsAllowed`). `host-pin` exchanges the 4-digit PIN for a short-lived signed host token when enabled. |
| **Unified Search & Library** | `GET /songs/search` (`q`, `scope=local\|online`, `onlineMode=karaoke\|original`, filters)<br>`GET /songs/:id`<br>`GET /songs/:id/lyrics`<br>`PATCH /songs/:id/offset`<br>`DELETE /songs/:id` | Instant local `FTS5` search + cached `yt-dlp` flat search (defaults to `karaoke`, toggleable to `original` with `LRCLIB` badge preview). `PATCH offset` saves live `±ms` lyric nudges back to the manifest. |
| **Media Streaming** | `GET /songs/:id/stream/:asset` (`instrumental`, `backing`, `lead`, `base`, `video`, `cover`)<br>`GET /live/proxy/:streamToken` | Full HTTP `Range` byte-range streaming for instant seeking across Web, Swift `AVAudioEngine`, and Android `Oboe`. `live/proxy` streams resolved online media cleanly over LAN to Stage clients. |
| **Offline Sync** | `POST /sync/diff`<br>`GET /songs/:id/bundle.ksong` | Client posts local `{ songId: manifestHash }` map; server returns only new/changed songs and missing asset hashes for efficient LAN/offline syncing. |
| **Downloads & Jobs** | `POST /downloads` (online URL/id → Save Offline)<br>`GET /jobs` | `POST /downloads` enforces the **Host-Controlled Guest Download Toggle**. `GET /jobs` lists the fetch queue. |
| **Party Rooms & Profiles** | `POST /rooms` / `GET /rooms/active`<br>`POST /rooms/:roomId/join`<br>`PATCH /rooms/:roomId/settings`<br>`GET/POST /profiles` | `join` takes `{ nickname, avatar }` (zero login!) and returns an ephemeral guest token + room join info. `settings` toggles Fair Rotation, Host PIN, Allow Guest Downloads, and Active Stage Theme. |

### 13.2 Real-Time WebSocket Party Protocol (`/ws/room/:roomId`)

```mermaid
sequenceDiagram
    participant Phone as Guest QR Phone (Web / Native)
    participant Hub as Go Party Room Hub (Desktop or Server)
    participant Stage as Stage Display (TV / Desktop 2nd Screen)

    Phone->>Hub: Connect WS + guest.join (nickname, avatar)
    Hub-->>Phone: room.snapshot (queue, playback, settings, guests)
    Phone->>Hub: queue.add (songRef, keyShift, vocalPreset, duetPartner)
    Hub-->>Phone: queue.updated (Fair Rotation interleaved order)
    Hub-->>Stage: queue.updated + Up Next banner trigger
    Stage->>Hub: playback.state (authoritative mediaPosMs + serverTimestampMs)
    Hub-->>Phone: playback.state (syncs active controls & mini-player)
    Phone->>Hub: mic.clock_ping (clientSendMs)
    Hub-->>Phone: mic.clock_pong (clientSendMs, serverRecvMs, serverSendMs)
    Phone->>Hub: mic.pitch_frame (adjustedMediaMs, freqHz, confidence, rms)
    Hub-->>Stage: score.live_update (pitch cursor, phrase rating, score)
```

#### Client → Server Commands
| Event | Payload Summary | Access Rule |
| :--- | :--- | :--- |
| `guest.join` / `guest.update_profile` | `nickname`, `avatar`, `deviceRole` (`guest`, `host`, `stage`) | Open to anyone with Room Code / LAN QR. |
| `queue.add` | `sourceType` (`local` \| `online_live`), `songId` or `onlineCandidate`, `singerName`, `duetPartnerId`, `keyShift`, `vocalPreset`, `saveOffline` | Open to all guests (`saveOffline` honored only if Host or `allowGuestDownloads` is enabled). |
| `queue.reorder` / `queue.remove` | `queueItemId`, `newIndex` | Guests can edit/remove **their own** unplayed requests; Host (or Host PIN) can reorder/remove any item. |
| `playback.command` | `action` (`play`, `pause`, `seek`, `next`, `restart`, `set_stems`, `set_key`, `set_tempo`, `set_lyric_offset`, `set_theme`, `set_ruby_guide`, `toggle_video_lyrics`), `value` | Host always allowed; active singer allowed for key/tempo/stems/offset when host enables Singer Self-Control. |
| `party.reaction` / `party.sfx` | `emoji` or `sfxId` (`applause`, `airhorn`, `drumroll`, `cheer`) | Open to guests with per-guest server cooldown (e.g., 1 SFX / 5s) to prevent spam. |
| `mic.clock_ping` & `mic.pitch_frame` | Clock sync timestamps; `30–50 Hz` lightweight frames (`mediaMs`, `freqHz`, `confidence`, `rms`, `singerSlot`) | Active singer(s) using Phone-as-a-Mic mode. |
| `quiz.answer` | `roundId`, `choiceId`, `responseMs` | Any guest participating in an active Party Quiz round. |

#### Server → Client Broadcast Events
| Event | Purpose |
| :--- | :--- |
| `room.snapshot` | Authoritative full state dump sent immediately on connect or reconnect (recovers instantly when a guest's phone wakes from lock screen!). |
| `queue.updated` | Authoritative ordered queue (after Fair Singer Rotation interleaving) + next-up announcement payload. |
| `playback.state` | Authoritative playback clock (`status`, `songId`, `mediaPosMs`, `serverTimestampMs`, `tempo`, `keyShift`, `stemGains`, `lyricOffsetMs`, `theme`, `rubyGuide`) keeping Stage windows, Cast receivers, and controllers tightly synced. |
| `mic.clock_pong` & `score.live_update` | Clock sync reply + real-time singer pitch trail, phrase accuracy (`Perfect`, `Great`, `Miss`), combo multiplier, and cumulative score. |
| `party.reaction_broadcast` & `party.sfx_play` | Triggers floating reactions and audio SFX on the Stage display. |
| `download.progress` | Live download percentage on the Host Controller (and requester's phone). |
| `quiz.round_start` / `quiz.round_reveal` / `quiz.leaderboard` | Drives synchronized Jackbox-style trivia rounds across TV and phones. |

### 13.3 Wi-Fi Clock Sync & Reconnect Resilience
- **NTP-Style Offset Calibration:** When a Stage display or Phone-as-a-Mic joins, it exchanges 3 quick `mic.clock_ping` / `mic.clock_pong` packets (choosing the lowest-RTT sample) to compute `clockOffsetMs` between client and Hub—keeping pitch scoring & dual-screen visual sync within `±15ms` over normal home Wi-Fi.
- **Lock-Screen Proof Guest UX:** Mobile browsers aggressively suspend WebSockets when phones lock. On tab visibility restore, the Guest QR Remote automatically reconnects with its stored ephemeral guest token and hydrates cleanly from `room.snapshot` in one round trip.

---

## 14. Remaining Polish Items (Optional Next Planning Pass)

Almost the entire architecture is now locked and implementation-ready! Whenever you'd like to continue refining before writing a single line of code, here are the only remaining areas we can tackle:

1. **Project Name & Open-Source License:** Pick a working project name (and license: `MIT` / `Apache-2.0` vs `AGPL-3.0`), and optionally export this finalized Markdown plan into a dedicated project folder under `/Users/joshueabance/.gemini/antigravity/scratch/<project-name>/`.
2. **Optional Deep-Dive Specs:**
   - **Screen-by-Screen UX Blueprint:** Concrete layout & interaction specs for the **Stage Display**, **Desktop Controller**, **Guest QR Remote**, **Native Mobile**, and **10-Foot Smart TV** screens.
   - **Audio & Pitch-Scoring Engine Spec:** Exact DSP signal graph for 3-stem WASM / `AVAudioEngine` / `Oboe` processing, vocal pitch quantization tolerances, and duet scoring math.
