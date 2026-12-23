---
title: Getting songs
description: ksong get and ksong uploads, how a song's upload and lyrics are picked, and the bundle it saves.
sidebar:
  order: 3
---

```bash
ksong get --into ~/Music "Toto - Africa" "ABBA - Dancing Queen"
ksong get --into ~/Music --pack 80s duets
ksong get --into ~/Music --lrclib 8136230
ksong get --into ~/Music --replace --youtube "https://youtu.be/Kb7lAMjFuA0" "Toto - Africa"
```

`ksong get` fetches songs into a music folder, one at a time and one a second (LRCLIB asks clients to go easy on batch lookups): the YouTube upload of each song's original recording, through [yt-dlp](https://github.com/yt-dlp/yt-dlp), and LRCLIB's synced lyrics timed to it ([how a song is picked](#how-a-song-is-picked)), saved as a `.ksong` bundle ([what it saves](#what-it-saves)). Encore picks the song up at its next rescan and plays it with line-timed lyrics; [`ksong separate`](/ksong/usage/#ksong-separate) adds stems and word-timed lyrics.

## Arguments

- **`--into DIR`** (required): the music folder to save into. It must exist: an unplugged drive is a bad argument, not a folder to create.
- **`SONG...`**: songs by name, as `"Artist - Title"`.
- **`--pack NAME_OR_FILE...`**: the songs of a curated pack, by name (`classics`, `duets`, `80s`, `90s`, `2000s`, `2010s`), or of a pack file ([packs](/ksong/packs/)). Duets are saved with two singers, so they show under Encore's Duets filter; a pack's years and genres go into the manifest.
- **`--lrclib ID...`**: the song of one LRCLIB record, named after it (without what video titles add, as `(Official Video)`, and without a leading artist), with that record's lyrics tried first. Find ids on [lrclib.net](https://lrclib.net). It replaces the app's old **More songs**.
- **`--youtube URL`**, with exactly one SONG: that upload (`youtube.com/watch?v=` or `youtu.be/` links), with the lyrics of the song's recording closest to it in length. Live streams have no length and are refused. It replaces the app's old **Paste a YouTube link**.
- **`--replace`**: save songs the folder has again ([below](#replace-a-song)).

Songs, packs and records combine in one run, in that order. A pack file with anything wrong stops the run before anything is fetched.

## What gets skipped

- **Songs the folder has:** a song DIR (or a folder in it) has already is skipped, without a lookup. A bundle holds the song when it was saved from an online upload, has no video, has the same title and artist (letter case, and what video titles add, aside), and neither title marks another recording (`Live`, `Karaoke` and the like). So a karaoke MP3 of the song, or your own live recording, does not stop the original from being fetched.
- **No twins:** an upload already saved in DIR (by an earlier get, or by Encore's old **Save offline** under YouTube's names) is not saved again: a second bundle would share its song id. Its line names that bundle.

## Replace a song

`--replace` fetches a song the folder has again, in place of its bundle. It replaces the app's old **Choose another upload**:

```console
$ ksong uploads "Toto - Africa"
https://www.youtube.com/watch?v=Kb7lAMjFuA0	Toto - Africa (Official Audio)	Nielson Lucas	4:56
https://www.youtube.com/watch?v=U1LB_OerHCE	Toto - Africa (Lyrics)	7clouds	4:55
$ ksong get --into ~/Music --replace --youtube https://www.youtube.com/watch?v=U1LB_OerHCE "Toto - Africa"
Toto - Africa: saved Toto - Africa [U1LB_OerHCE].ksong in place of Toto - Africa [Kb7lAMjFuA0].ksong, line-timed lyrics (LRCLIB 8136230)
```

- `ksong uploads SONG` prints the uploads a get would try, best first: URL, title, channel and length, tab-separated. It exits `1` with the reason on stderr when there are none.
- Without `--youtube`, `--replace` takes the best upload other than the one the song has; when there is none, the song stays as it is and its line says so.
- The new bundle keeps the old manifest's `id`, so Encore keeps the song in playlists and history. The old bundle moves to `.encore-trash` in its folder, as Encore's **Remove from library** does: hidden, so the scan skips it; move it back to restore it.
- Stems, word timing and lyric fixes stay with the old bundle, since the audio changed: run `ksong separate` on the new one.
- A replace that fails (no length, a download that breaks) leaves the song as it was.

## How a song is picked

- **Recording:** LRCLIB's synced records of the song are grouped by length (within 2 seconds), one group per recording, the group with the most records first. Records of the artist's other songs the search finds ("Song Duet", "Song Symphony") count only when there are no records of the very title, and karaoke compilations only when there are no others. When the full artist credit finds none, the first credited artist is tried alone (credits split at `feat.`, `ft.`, `featuring`, `&`, `,`, `x` and `with`), then a free-text search for the title and that artist.
- **Upload:** for each recording in turn, two YouTube searches (`Artist - Title`, `Artist Title audio`) are ranked against its length; the first recording with a match wins. An upload must be within 2 seconds of it, have every word of the song's title, and be by a credited artist: on their channel (`- Topic` and VEVO channels first) or named at the start of its title. Karaoke, instrumental, cover, live, remix, sped-up and similar uploads are skipped, and so are soundalikes and re-recordings ("originally performed by", "in the style of", "made famous by", "tribute", "re-recorded", "soundalike"), unless the song's own title has the word. An upload crediting a guest the song does not comes last. When a download fails (say, blocked in this country), the next two uploads are tried.
- **Lyrics:** within a recording, word-timed records come first, then the one whose line stamps agree best with the others, then the one with the most lines. A word-timed record is saved as it is when the upload is within 1 second of it, and `ksong separate` keeps its timing; otherwise its synced lines are saved and `ksong separate` times the words. The bundle's manifest names the record (`source.lyrics`, e.g. `{"provider": "lrclib", "id": "123"}`).

## When a song fails

Its line says why, and the other songs still run; the run exits `1`.

| Line says                                                                        | What to do                                                                                       |
| :------------------------------------------------------------------------------- | :----------------------------------------------------------------------------------------------- |
| LRCLIB has no synced lyrics for this song.                                       | Check the spelling, or find a record on [lrclib.net](https://lrclib.net) and use `--lrclib`      |
| No upload of the original recording matches the length of its synced lyrics.     | Pick one with `ksong uploads` and `--youtube`, or try `--lrclib` with a record of another edit   |
| yt-dlp returned no usable results; it may need updating. / yt-dlp needs updating | Update yt-dlp: `uv lock --upgrade-package yt-dlp` in `tools/ksong`, then `bun run ksong:install` |
| YouTube is rate-limiting this network / wants proof that yt-dlp is not a bot     | Try again later: songs saved meanwhile are skipped                                               |
| This video is blocked in your country, age-restricted, or removed                | The next two uploads were tried already; pick another with `--youtube`                           |
| Could not reach LRCLIB for the lyrics.                                           | Check the network, and run the same command again                                                |

## What it saves

Each song becomes the folder bundle `DIR/<Artist> - <Title> [<upload id>].ksong` ([the format](/reference/ksong/)). It is written under a hidden `.saving-*` name in DIR and renamed once complete, so Encore never sees half a bundle: its scan skips hidden folders, and sweeps stale `.saving-*` ones.

| File               | What                                                                                                                |
| :----------------- | :------------------------------------------------------------------------------------------------------------------ |
| `audio.m4a`        | The upload's audio (`assets.baseAudio`), as YouTube serves it when it is AAC, else converted by ffmpeg              |
| `cover.webp`       | The upload's thumbnail (`assets.cover`), as YouTube serves it (or `cover.jpg`); left out when it does not download  |
| `lyrics.json`      | The lyrics (`assets.lyrics`): line-timed, or word-timed as LRCLIB timed them                                        |
| `lyrics.line.json` | For line-timed lyrics, the same file: the source [`ksong separate`](/ksong/word-sync/) aligns from, never rewritten |
| `manifest.json`    | The song ([below](#the-manifest))                                                                                   |

### The manifest

- `id`: a UUID derived from the upload's URL, or the replaced bundle's.
- `title` and `artist` as asked, `album` from the lyrics record, `year`, `decade` and `genres` from a pack, `durationMs` the upload's.
- `lufsGainDb`: the gain that brings the song to -14 LUFS, measured with ffmpeg's EBU R128 filter (left out when it cannot be measured).
- `lyricOffsetMs: 0`, `duetMode` and `singers` (`solo` with singer A, or `duet` with singers A and B).
- `capabilities`: all off but `hasWordSync`, for word-timed lyrics.
- `assets`: each file with its MIME type, size and SHA-256.
- `source`: `{"type": "external_adapter", "reference": "<upload URL>", "lyrics": {"provider": "lrclib", "id": "<record>"}, "importedAt": "<UTC time>"}`.

The download goes to a temporary folder that is deleted once the bundle holds its copy.
