# ksong (`tools/ksong`)

A standalone Python toolkit that gets and prepares songs for [Encore](../../README.md) as `.ksong` folder bundles. Encore is a player: it scans its music folders (any number, external drives included), rescans them every 10 seconds and plays what it finds. Everything that fetches or prepares music happens here, outside the app:

- **`ksong get`** fetches songs into a music folder: the YouTube upload of each song's original recording (through [yt-dlp](https://github.com/yt-dlp/yt-dlp)) and LRCLIB's synced lyrics timed to it, saved as a bundle Encore plays right away with line-timed lyrics. By name, from a curated pack or a pack file, from one LRCLIB record, or from one upload you pick ([How a song is picked](#how-a-song-is-picked)).
- **`ksong separate`** adds stems and word-synced lyrics to bundles, in place: a 2-pass separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) into `instrumental`, `backing` and `lead`, so the player can turn the vocals down or off; then, for line-timed lyrics (LRCLIB's), it times each word against the vocal stems, so the sweep follows the singer (plan §3.2). F0 pitch extraction (`RMVPE`) comes later.
- **`ksong covers`** adds covers to bundles saved without one.
- **`ksong uploads`**, **`ksong packs`** and **`ksong check`** show what a get would try, the curated packs, and whether this install can run.

Encore never runs ksong and works without it. Leave Encore running or not: it picks up each bundle ksong writes or changes at its next rescan (it indexes a folder bundle again whenever its `manifest.json` changes). Encore still fixes lyrics itself (Try other lyrics, Use my .lrc, Looks good, and the timing nudge it keeps as the manifest's `lyricOffsetMs`) and shows **Needs review** from the manifest's `warnings` and `alignment`; `ksong separate --resync` times the words again after such a fix.

## Install

From the repo root, with [uv](https://docs.astral.sh/uv/) (`brew install uv`) and an `ffmpeg` built with libopus (Homebrew's) on `PATH`:

```bash
bun run ksong:install          # or: bun run ksong:install <dir>
```

`scripts/ksong-install.sh` installs ksong, yt-dlp and the ML stack into their own environment, `${XDG_DATA_HOME:-~/.local/share}/ksong` unless you name another folder, and links `~/.local/bin/ksong` to it (add `~/.local/bin` to your `PATH` if it is not there). It then runs `ksong check --download`, which fetches any missing model (about 2.8 GB, see [Models](#models)). Run it again after pulling changes to ksong.

ksong replaces the ai-separator CLI: `ai-separator PATH...` is now `ksong separate PATH...`, `ai-separator --check` is `ksong check`. The script says when it finds the old install (`~/.local/share/ai-separator`, `~/.local/bin/ai-separator`) or the AI worker Encore once ran itself (`~/Library/Application Support/Encore/ai-worker` on macOS, `${XDG_CONFIG_HOME:-~/.config}/Encore/ai-worker` on Linux); it never deletes them, you can.

## Usage

```text
ksong get --into DIR [--replace] [SONG...] [--pack NAME_OR_FILE...] [--lrclib ID...]
ksong get --into DIR [--replace] --youtube URL SONG
ksong uploads SONG
ksong packs [NAME_OR_FILE]
ksong separate [--resync] PATH...
ksong covers PATH...
ksong check [--download]
```

A **SONG** is `"Artist - Title"`, split at the first `-`. Every command prints one summary line per song or bundle on stdout, and logs and progress on stderr. Exit codes: `0` every song or bundle succeeded or was skipped, `1` at least one failed (the others still ran), `2` bad arguments (a folder or pack that does not exist, a bad pack file, a SONG without `-`; for `separate` and `covers`, also no folder bundle found).

```console
$ ksong get --into ~/Music/Karaoke --pack 80s
Journey - Don't Stop Believin': saved Journey - Don't Stop Believin' [VcjzHMhBtf0].ksong, line-timed lyrics (LRCLIB 123)
Bon Jovi - Livin' on a Prayer: skipped, in the folder already as Bon Jovi - Livin' on a Prayer [lDK9QqIzhwk].ksong
a-ha - Take On Me: failed: No upload of the original recording matches the length of its synced lyrics.
$ ksong separate ~/Music/Karaoke
Night Bus.ksong: skipped, done
Paper Lanterns.ksong: 3 stems, 31 of 34 lines word-synced
```

### `ksong get`

Fetches songs into **DIR**, a music folder (it must exist: an unplugged drive is a bad argument, not a folder to create). Songs run one at a time, one a second (LRCLIB asks clients to go easy on batch lookups).

- **`SONG...`**: songs by name.
- **`--pack NAME_OR_FILE...`**: the songs of a curated pack, by name (`ksong packs` lists them: `classics`, `duets`, `80s`, `90s`, `2000s`, `2010s`), or of a pack file ([Packs](#packs)). Duets are saved with two singers, so they show under Encore's Duets filter; a pack's years and genres go into the manifest.
- **`--lrclib ID...`**: the song of one LRCLIB record, named after it, with that record's lyrics tried first (find ids on [lrclib.net](https://lrclib.net)).
- **`--youtube URL`** with one SONG: that upload (`youtube.com/watch?v=` or `youtu.be/` links), with the lyrics of the song's recording closest to it in length. Live streams have no length and are refused.
- **Already there**: a song DIR (or a folder in it) has already is skipped, without a lookup. A bundle holds the song when it was saved from an online upload, has no video, has the same title and artist (letter case, and what video titles add, as `(Official Video)`, aside), and neither title marks another recording (`Live`, `Karaoke` and the like): a karaoke MP3, or your own live recording, does not stop the original from being fetched.
- **`--replace`**: a song DIR has is fetched again, from the best upload other than the one it has (or from `--youtube`'s), and saved in place of its bundle, which keeps the manifest `id` (so Encore's playlists and history keep the song). The old bundle moves to `.encore-trash` in its folder, as Encore's Remove from library does: hidden, so the scan skips it; move it back to restore it. Its stems and lyric fixes go with it, since the audio changed: run `ksong separate` on the new bundle.
- **No twins**: an upload already saved in DIR (by an earlier get, or by Encore's old Save offline under YouTube's names) is not saved again: the song is skipped, and its line names that bundle.
- **Failures**: a song with no synced lyrics on LRCLIB, or no upload of its recording, fails with that reason; so does one whose three best uploads all fail to download, with the last download's reason. The others still run. Network trouble (LRCLIB busy, YouTube's rate limit) fails the song too: run the same command again later, songs saved meanwhile are skipped.

```console
$ ksong uploads "Toto - Africa"
https://www.youtube.com/watch?v=Kb7lAMjFuA0	Toto - Africa (Official Audio)	Nielson Lucas	4:56
https://www.youtube.com/watch?v=U1LB_OerHCE	Toto - Africa (Lyrics)	7clouds	4:55
```

`ksong uploads` prints the uploads a get would try, best first: URL, title, channel and length, tab-separated. Pick one and pass it to `get --youtube` (with `--replace` when DIR has the song).

### How a song is picked

- **Recording**: LRCLIB's synced records of the song are grouped by length (within 2 seconds), one group per recording, the group with the most records first. Records of other songs the search finds (the artist's "Song Duet" or "Song Symphony") count only when there are no records of the very title, and karaoke compilations only when there are no others. When the full artist credit finds none, the first credited artist is tried alone (credits split at `feat.`, `ft.`, `featuring`, `&`, `,`, `x` and `with`), then a free-text search for the title and that artist. With `--lrclib`, that record's recording comes first.
- **Upload**: for each recording in turn, two YouTube searches (`Artist - Title`, `Artist Title audio`, 10 results each, each run once) are ranked against its length; the first recording with a match wins. An upload must be within 2 seconds of it, have every word of the song's title, and be by a credited artist: on their channel (`- Topic` channels first, then VEVO) or named at the start of its title with no other artist. Karaoke, instrumental, cover, live, remix, sped-up, slowed, nightcore, 8D, acoustic, extended and similar uploads are skipped, and so are soundalikes and re-recordings ("originally performed by", "in the style of", "made famous by", "tribute", "re-recorded", "soundalike", "Taylor's Version", sessions, TV performances), unless the song's own title has the word. An upload crediting a guest the song does not comes last. Among the rest, the closest in length wins. When a download fails (say, blocked in this country), the next two uploads are tried.
- **Lyrics**: within a recording, word-timed records come first, then the one whose line stamps agree best with the others (the mean distance of its first 10 stamps from their median), then the one with the most lines. A word-timed record is saved as it is when the upload is within 1 second of it, and `ksong separate` keeps its timing; otherwise the best record within 1 second (else the best one) is saved line-timed, and `ksong separate` times the words. The bundle's manifest names the record (`source.lyrics`, e.g. `{"provider": "lrclib", "id": "123"}`).
- When YouTube's search results have no lengths at all, yt-dlp is out of date: the song fails with "yt-dlp returned no usable results; it may need updating." Update it with `uv lock --upgrade-package yt-dlp` here, then `bun run ksong:install`.

### What get writes

Each song becomes the folder `DIR/<Artist> - <Title> [<upload id>].ksong` (characters file systems refuse dropped, at most 120 bytes), written under a hidden `.saving-*` name in DIR and renamed once complete, so Encore never sees half a bundle (its scan skips hidden folders, and sweeps stale `.saving-*` ones):

- `audio.m4a` (`assets.baseAudio`): the upload's audio, as YouTube serves it when it is AAC, else converted by ffmpeg.
- `cover.webp` or `cover.jpg` (`assets.cover`): the upload's thumbnail, as YouTube serves it; left out when it does not download.
- `lyrics.json` (`assets.lyrics`), and for line-timed lyrics the same file as `lyrics.line.json`, the source `ksong separate` aligns from.
- `manifest.json` ([manifest.schema.json](../../packages/protocol/schemas/manifest.schema.json)): `id` (a UUID derived from the upload's URL, or the replaced bundle's), `title`, `artist`, `album` (the lyrics record's), `year`, `decade` and `genres` (a pack's), `durationMs` (the upload's), `lufsGainDb` (the gain to -14 LUFS, measured with ffmpeg's EBU R128 filter), `lyricOffsetMs: 0`, `duetMode` and `singers` (two for a duet), `capabilities` (`hasWordSync` for word-timed lyrics), `assets` with each file's size and SHA-256, and `source`: `{"type": "external_adapter", "reference": "<upload URL>", "lyrics": {"provider": "lrclib", "id": "<record>"}, "importedAt": "<UTC time>"}`.

The download itself goes to a temporary folder that is deleted once the bundle holds its copy.

### Packs

```console
$ ksong packs
classics	Karaoke Classics	39 songs
duets	Duets	25 songs
80s	80s Hits	40 songs
$ ksong packs duets
Kenny Rogers & Dolly Parton - Islands in the Stream (1983), duet
```

The curated packs ship in `src/ksong/packs/*.json`. A pack file has their shape, as Encore's pack Export wrote them: a `title` (1 to 60 characters), optional `id` and `description`, and `songs`, each with a `title` and an `artist` (at most 200 characters each, with a letter or a digit) and, if known, a `year` (1900 to this year), `genres` (up to 10, each at most 40 characters), a two-letter lower-case `language` and `duet`. At most 1000 songs, each once (same artist and title, letter case and accents aside). A file with anything wrong (not JSON, an unknown field, a wrong type, or any rule above) is a bad argument, and ksong says what, before it fetches anything:

```json
{
  "title": "Friday night",
  "songs": [
    {
      "title": "Africa",
      "artist": "Toto",
      "year": 1982,
      "genres": ["Rock"],
      "language": "en",
      "duet": false
    },
    { "title": "Islands in the Stream", "artist": "Kenny Rogers & Dolly Parton", "duet": true }
  ]
}
```

### `ksong separate`

```console
$ ksong separate ~/Music/Karaoke
Zip Song.ksong: skipped, only .ksong folder bundles can be upgraded
Night Bus.ksong: skipped, done
Old Hits/Tin Roofs.ksong: 2 stems (The lead and backing split failed; this song has two stems.)
Paper Lanterns.ksong: 3 stems, 31 of 34 lines word-synced
```

- **PATH** is a `.ksong` folder bundle, or any folder, which is searched for `*.ksong` folders. Hidden folders (Encore's `.encore-trash` and `.saving-*` among them) are not searched, nor are bundles searched for bundles. Zip bundles and loose files (an `.mp3` with its `.lrc`, say) are skipped with a note: only folder bundles can be upgraded; unpack a zip bundle into a folder first. Bundles run one at a time.
- **Without `--resync`**, a bundle that is done is skipped: its stems are intact (listed in the manifest with `instrumental` and `lead` among them, each file there with its `sha256`) and its `lyrics.json` is not line-timed (word-timed already, plain, or none). Any other bundle is separated, unless its stems are intact, and then its line-timed lyrics are aligned.
- **`--resync`** aligns the lyrics again in every bundle, from the source line timing ([Lyrics alignment](#lyrics-alignment)), word-timed lyrics with no `lyrics.line.json` included. It separates only when a stem is missing or changed, so it takes about 30 s a song. Run it after nudging a song's lyrics in Encore, after Try other lyrics or Use my .lrc, or when a run said the lyrics changed during it.
- **Output**: one summary line per bundle: the stems it has, how many lines were word-synced, and the run's warnings in parentheses; `skipped, done`; or `failed: ` and why.

Leave Encore running or not: the run re-reads `manifest.json` right before it writes it, and keeps what Encore changed meanwhile ([What separate writes](#what-separate-writes)).

### `ksong covers`

Adds the thumbnail of the upload a folder bundle was saved from as its cover (`cover.webp` or `cover.jpg`, `assets.cover`), for bundles that have none; the audio is not downloaded again. **PATH** is what it is for `ksong separate`. It fetches one a second, and skips bundles that have a cover or were not saved from YouTube.

### `ksong check`

```console
$ ksong check            # add --download to fetch missing models now
{"ok": true, "device": "mps", "modelsMissing": false, "ytDlp": "2026.12.12"}
```

One JSON line on stdout, logs on stderr; exit code `0` when `ok`, `1` otherwise. It checks that torch, torchaudio, audio-separator, uroman and yt-dlp import, that `ffmpeg` is on `PATH` and lists the `libopus` encoder, and whether the three model files are in `ENCORE_MODELS_DIR`. `device` is where separation runs: `cuda`, `mps` or `cpu` (also `cpu` when torch does not load). `ytDlp` is the version of yt-dlp `ksong get` runs, `null` when it does not load. Missing models are no failure: `modelsMissing: true` means the first run downloads them. `--download` fetches them now, through the same code a run uses, and fails only when that download fails. When not `ok`, `error` is one sentence: what is wrong and how to fix it.

### Docker

```bash
docker build -t encore-ksong .
docker run --rm -v encore-models:/models -v /path/to/library:/library encore-ksong separate /library
docker run --rm -v /path/to/library:/library encore-ksong get --into /library --pack 80s
```

The image runs ksong as a non-root user, so the mounted library must be writable by uid 65532. Models download into the `encore-models` volume on the first run. The image carries PyTorch with CUDA, as PyPI ships it for Linux: add `--gpus all` to use an NVIDIA GPU. That makes it big, about 6.5 GB, of which 5.4 GB is the CUDA stack.

## What separate writes

Into each bundle, each file through a temporary file in the bundle that then replaces it, so a failed run never leaves half a file:

- `stems/instrumental.opus`, `stems/backing.opus`, `stems/lead.opus` ([Stems](#stems)).
- `lyrics.json` (`assets.lyrics`), word-timed, when its words aligned ([Lyrics alignment](#lyrics-alignment)).
- `lyrics.line.json`, the source line timing every run aligns from, when the bundle has none yet.
- `manifest.json`, read again right before it is written, with every field the run does not set kept as it was, including ones this tool does not know:
  - `assets`: the run's stems replace all three stem entries, so two stems drop `backing`. Except when the lead and backing split failed and the manifest lists three stems whose files are intact: then they stay, with the warning "The lead and backing split failed; the song kept its earlier three stems." `assets.lyrics` is set when `lyrics.json` is word-timed; a `sha256` that changed clears `reviewed` (the user reviewed other lyrics).
  - `capabilities`: `hasThreeStems` and `hasTwoStems` as the stems are, `hasWordSync` when the lyrics are word-timed. The other flags stay.
  - `alignment`, when words were aligned: `lines`, `aligned`, `shiftMs` (manifest.schema.json).
  - `warnings`: replaced with what this run could not do, and dropped when it did everything.
  - `lyricOffsetMs`: aligning bakes the song's nudge into the word timing, so the nudge comes off. What is left is any nudge made in Encore during the run (the manifest's value now, less the one baked in). Then the stamps in `lyrics.line.json` move by the nudge baked in (clamped at 0), so the next `--resync` keeps it.

If Encore replaced the song's lyrics during the run ("Try other lyrics" or "Use my .lrc", which rewrite `lyrics.line.json` and `lyrics.json`), the run keeps its stems but drops its aligned lyrics, leaves the nudge alone and warns "The lyrics changed during the run; run --resync again."

### Stems

- Opus in Ogg (`audio/ogg`), 128 kbps, 48 kHz stereo, all three from the same 44.1 kHz separation so they stay sample-aligned for the mixer. Stems are not normalized, so they add back up to the original mix.
- If pass 2 fails (a download, the model, memory), the run still succeeds with two stems: `instrumental` and `lead`, which then holds all the vocals, and `hasTwoStems: true`, and the warning "The lead and backing split failed; this song has two stems."
- If pass 1 fails, or the bundle's `assets.baseAudio` is missing, outside the bundle or not audio ffmpeg reads, the bundle fails and its manifest is left as it was.
- When the manifest already lists `instrumental` and `lead` (and maybe `backing`) and every one of them is in the bundle with its `sha256`, the run reuses them and skips separation. Otherwise it separates again, `--resync` or not.
- Each stem is written to a `.partial` file first and renamed, so a failed run never leaves half a stem where a good one was.

### Lyrics alignment

LRCLIB times lines, not words, so the player sweeps each line evenly and drifts from fast and slow words. After the stems, `src/ksong/align.py` aligns the bundle's known lyrics to the isolated vocals, the lead and backing stems summed (group choruses and the echoes LRCLIB writes in parentheses are in the backing stem): forced alignment of the words it already has, not transcription.

- **Input**: `lyrics.line.json` beside `lyrics.json` (`lyrics.schema.json`, `timingGranularity: line`): the source line timing, which every run aligns from, so a re-sync starts from LRCLIB's stamps (or the user's own lyrics), not from the last run's words. `ksong get` and Encore's lyric fixes write it with line-timed lyrics; a bundle without one gets it on its first run, a copy of `assets.lyrics` (`lyrics.json`) when that is line-timed. Word-timed lyrics with no source (LRCLIB's own word timing) stay as they are, except with `--resync`, which first takes their line stamps and text as the source (tokens dropped). Plain lyrics have no stamps to anchor on and are left alone; so are `.lrc` files, which no Encore bundle carries.
- **Nudge**: every source stamp first moves by `lyricOffsetMs`, so the user's nudge becomes part of the timing. Once the aligned lyrics are in place, the run takes the nudge off `lyricOffsetMs` and moves the stamps in `lyrics.line.json` by the same amount, so the next run starts from the nudged stamps.
- **Whole-record offset**: LRCLIB records are often timed to another master of the song, so every stamp is off by the same few seconds. Each line is first aligned in a wide window (4 s around its stamps); when at least 3 lines align steadily and the median distance of their offsets from their median is at most 500 ms (so up to half may disagree), every stamp moves by that median, the lines that will not align too.
- **One line at a time**: each line is then aligned in its own window, from 1 s before its stamp to 1 s after the next line's, so one bad line cannot derail the rest. CTC star tokens at both ends absorb the neighbouring lines' singing inside the margins.
- **Confidence**: the model's letter probabilities say little about singing (correct chorus lines scored as low as wrong ones), so each line is aligned three times, with the model hearing 0, 1 and 2 s more audio around the window. Each word takes the middle of the three answers; a line is kept only when the three agree (word starts on average within 150 ms of that middle), it starts by its stamp plus 1 s, and none of its words starts after the next line's stamp (stamps run late, rarely early), except words in parentheses: a backing echo may run into the next line, up to the 1 s margin.
- **Fallback**: a line that fails keeps its stamps and gets one token spanning the whole line, which the player sweeps exactly as before. If no line aligns, or alignment fails outright (a download, the model), `lyrics.json` is left as it was (and so is the nudge) and the run still succeeds with its stems, with the warning "Word sync failed: " and why: "no line matched the singing." or the error.
- **Output**: `assets.lyrics` (`lyrics.json`), written through a `.partial` file: `timingGranularity: word`, every line with `tokens` (`text` with its trailing space or punctuation, `startMs`, `endMs`) and `timing` (`word` when it aligned, `line` when it kept its even sweep), and every other line field kept. An aligned line's `startMs` moves earlier when its first word comes before the stamp, and its `endMs` becomes the end of its last word. The manifest gets the file as `assets.lyrics`, `capabilities.hasWordSync` and `alignment`: `lines`, the lines it tried (those with letters to align, so not `♪` or empty lines), `aligned`, the lines it kept, and `shiftMs`, how far every stamp moved before the lines were aligned (the nudge plus the whole-record offset; positive is later). Encore flags a song **Needs review** when fewer than 80% were kept. When no line aligns, it gets none of the three. Lyrics already word-timed (LRCLIB's own, or by an earlier run stopped before it wrote the manifest) are recorded as `assets.lyrics` with `hasWordSync`, without `alignment`.
- **Scripts**: uroman romanizes the text, so any script aligns. Han, kana and Hangul align per character (small kana and `ー` stay with the character before), which gives CJK songs syllable-level timing. Latin words are not split into syllables. Punctuation, digits and `♪` have no letters to align and ride with the word before.

Measured with the full path (`ksong get`: LRCLIB lyrics and the matched upload; then `ksong separate`: both separation passes and alignment) on an Apple M5 Pro, as lines aligned out of lines tried, first on the lead stem alone with stamps taken as written, then with everything above:

| Song                                                      | Lead stem, stamps as written |     Now |
| :-------------------------------------------------------- | ---------------------------: | ------: |
| a-ha, _Take On Me_ (record about 3 s late for the upload) |                       7 / 34 | 31 / 34 |
| ABBA, _Dancing Queen_ (record about 2 s early)            |                      25 / 35 | 34 / 35 |
| Adele, _Rolling in the Deep_ (call-and-response chorus)   |                      29 / 68 | 53 / 68 |

Most lines still left are chorus lines whose backing part overlaps the next line by more than the 1 s margin, or whose three passes disagree. An earlier lead-only run, checked by hand against 13 word onsets read off the lead stem's spectrogram, put 12 within 50 ms (median error 10 ms); LRCLIB's own stamps for the same lines were 290–550 ms late.

Known limits: uroman reads kanji with Chinese readings (`君` as `jun`, not `kimi`), so kanji-heavy Japanese lines align worse and more of them fall back; a dictionary-based reading (kanji to kana) would fix it. Lines whose backing part overlaps another sung line can still fall back when the three passes disagree.

## Models

[`audio-separator`](https://github.com/nomadkaraoke/python-audio-separator) (MIT) runs both models. It downloads each file on first use into `ENCORE_MODELS_DIR` (default `~/.cache/encore/models`; `/models` in the image, a volume) and checks it against the SHA-256 the package publishes. Later runs work offline.

| Pass | Model file                                                 | Split                         | Download |
| :--- | :--------------------------------------------------------- | :---------------------------- | -------: |
| 1    | `model_bs_roformer_ep_317_sdr_12.9755.ckpt` (viperx)       | instrumental / vocals         |   639 MB |
| 2    | `mel_band_roformer_karaoke_aufr33_viperx_sdr_10.1956.ckpt` | lead / backing, on the vocals |   913 MB |

About 1.55 GB in all, plus small YAML configs. Files come from audio-separator's GitHub release mirror, then the UVR model repository (`TRvlvr/model_repo`).

Weight licences: neither checkpoint ships a licence file from its authors (community releases by viperx and aufr33). Some mirrors label them MIT, others non-commercial. Encore never redistributes them: each install downloads them itself. Check the terms before any commercial use.

`ksong separate` uses CUDA when PyTorch sees an NVIDIA GPU, Apple Silicon (MPS) on a Mac, and the CPU otherwise, in float16 on the GPUs (twice as fast, same audio). On an Apple M5 Pro a 4:24 song takes about 4.5 minutes (267 s: pass 1 177 s, pass 2 83 s, encoding 7 s), and the first run adds about 45 s of model downloads. The CPU is far slower: in the image on 18 cores, 30 s of audio took 196 s, so a full song takes about half an hour. Weights are never committed (the root `.gitignore` drops `*.ckpt`, `*.pth`, `*.pt`, `*.safetensors`, `*.onnx` and friends) and never baked into the image, so its build downloads no model.

### Alignment model

| Step             | Model file                          | From                                                                                   | Download |
| :--------------- | :---------------------------------- | :------------------------------------------------------------------------------------- | -------: |
| Lyrics alignment | `mms_fa.pt` (torchaudio's `MMS_FA`) | `dl.fbaipublicfiles.com/mms/torchaudio/ctc_alignment_mling_uroman/model.pt` (Meta CDN) |  1.26 GB |

[torchaudio](https://github.com/pytorch/audio) (BSD-2-Clause) downloads it on first use into `ENCORE_MODELS_DIR` as `mms_fa.pt`, over HTTPS; Meta publishes no checksum for it. It is a 315M-parameter wav2vec2 model from Meta's _Massively Multilingual Speech_ (MMS), trained for forced alignment on 1,130 languages, scoring 26 romanized letters plus the apostrophe. [uroman](https://github.com/isi-nlp/uroman) (MIT-style; it asks that publications say "This project uses the universal romanizer software 'uroman' written by Ulf Hermjakob, USC Information Sciences Institute (2015-2020)") turns any script into those letters. It runs the model on the same device as the separator (CUDA, MPS or CPU), in float32.

Weight licence: **CC-BY-NC 4.0** (Meta's MMS terms, as torchaudio's documentation states). Free to use with attribution, but **not for commercial purposes**. Encore never redistributes the weights: each install downloads them itself. A commercial deployment must not run this step with these weights.

Run time on the Apple M5 Pro: alignment adds 25–37 s to a 4–5 minute run (a wide and a narrow pass of three hearings per line, model load included), and the first run adds the 1.26 GB download (about 30 s here).

Aligners compared (December 2026):

- **torchaudio `MMS_FA` + uroman (chosen)**: one 2.6 MB wheel (torchaudio 2.11 is built on the LibTorch stable ABI, so it runs on this tool's torch 2.15) plus uroman and `regex`. The CTC Viterbi is about 25 lines of NumPy in `align.py`, so the tests run it without torch.
- **`ctc-forced-aligner`**: the same MMS weights, through `transformers`. MahmoudAshraf97's original (BSD-2-Clause) installs only from git, builds a C++ extension and pulls in `transformers`, `torchcodec`, `nltk` and GPL-2.0 `Unidecode`. The `ctc-forced-aligner` package on PyPI is a different fork (Deskpai) under its own licence, with an ONNX export of the weights from its own repository.
- **WhisperX alignment**: one wav2vec2 model per language (English is torchaudio's MIT `WAV2VEC2_ASR_BASE_960H`; Japanese, Chinese and Korean are 1.2 GB community models from Hugging Face), so CJK needs a model per language. whisperx 3.8 pins `torch~=2.8` and `python<3.14`, so it does not install beside the separator stack, and it pulls in faster-whisper, CTranslate2 and pyannote.

## Development

Run from `tools/ksong`. Needs [uv](https://docs.astral.sh/uv/) 0.13 and `ffmpeg` (with libopus) on `PATH`; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync                     # ksong get, yt-dlp, and the tests
uv sync --extra separator   # plus the ML stack (torch, audio-separator, torchaudio, uroman): for real separate runs
uv run ksong get --into /path/to/library "Toto - Africa"
uv run ksong separate --resync /path/to/library
uv run ruff check
uv run ruff format --check
uv run pytest
```

`ksong get` needs only the default dependencies (yt-dlp, PyYAML for LRCLIB's word-timed lyricsfiles, NumPy); `ksong separate` needs the `separator` extra too. Plain `uv sync`, as CI runs it, leaves the ML stack out, and the tests reach no network: they replace the models, LRCLIB (a local server or a fake) and YouTube with fakes, so they never import torch, download weights or call yt-dlp. They do run ffmpeg, and check every manifest and lyrics file they write against `packages/protocol/schemas`. `tests/fixtures/resolves.json` records how every curated song resolved against the live services (metadata only, upload titles with any lyrics redacted), and `test_pick_upload_on_recorded_searches` replays it, so a ranking change that picks another upload for any of them fails.

Two kinds of tests run only when asked:

- `uv run pytest -m network` resolves every curated song against the live LRCLIB (one request a second) and YouTube, without downloading, and writes `tests/fixtures/resolves.json` again (about 15 minutes). Review its diff before committing it.
- `uv run --extra separator pytest -m accuracy` measures word sync on real songs (`tests/accuracy`): it re-aligns the bundles in `~/.cache/encore/golden/bundles` (bundles re-synced with `ksong separate`; they hold lyrics, so they stay out of git) and fails when one aligns more than a line fewer than its count in `tests/accuracy/baseline.json`.

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026). audio-separator pins `beartype<0.19`, which cannot read 3.14 annotations, so `pyproject.toml` overrides it to `>=0.22`. yt-dlp is pinned in `uv.lock` like everything else; YouTube changes often break older versions, so update it (`uv lock --upgrade-package yt-dlp`) when gets start failing with "it may need updating".

None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the root checks. CI runs it in the path-filtered `ksong.yml` workflow (`tools/ksong/**`, `packages/protocol/**`, plan §11.3), which also builds the image. Releases are tagged `ksong/vX.Y.Z`. ksong shares only the `.ksong` format with the rest of Encore: it reads and writes bundles on disk and never talks to Encore, so it could move to its own repository.
