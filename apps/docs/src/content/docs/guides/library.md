---
title: Your library
description: The songs, lyrics and videos Encore plays from your music folder, scoring, and online tracks.
sidebar:
  order: 1
---

Encore plays what is in your music folder (`-library-dir` on the [server](/start/server/), the folder button in the [desktop app](/start/desktop/)), and keeps scanning it.

## Songs

- **Audio:** mp3, m4a, aac, flac, ogg, opus and wav files, read with `ffprobe` (title and artist tags, else `Artist - Title.mp3` names).
- **Video:** mp4, m4v, mov and webm videos, whose audio `ffmpeg` copies out on first play while the video plays muted beside it.
- **MP3+CDG:** an mp3 with a `.cdg` file of its name plays as MP3+CDG karaoke, its graphics drawn in the browser, and so does each such pair in a `.zip`: a zipped song or a whole pack, played from the zip as it is.
- **`.ksong` bundles:** a folder, or an uncompressed zip, with a `manifest.json` ([the format](/reference/ksong/)).

`ffmpeg` also measures each song's loudness so all play at -14 LUFS, and genre and date tags feed the Library's filter pills.

The folder is rescanned every 10 seconds, skipping unchanged files, so songs added, changed or removed show up on their own; a folder that turns up empty (an unmounted drive) keeps its songs.

## Lyrics

Encore looks for a song's lyrics in this order:

1. A lyrics file next to the song with its name (`Artist - Title.lrc`): LRC, with word timing when it has `<mm:ss.xx>` stamps, `.ass`/`.ssa` karaoke, or `.txt` (an UltraStar song, duets included, or plain text). An UltraStar `.txt` may also name its audio with `#MP3`.
2. Lyrics in the file's tags.
3. A lookup on [lrclib.net](https://lrclib.net), which sends the song's title and artist there; its answers are kept in the index.

The Controller's lyric timing buttons save a nudge per song. When lyrics are off, see [fixing a song](/guides/fixing-a-song/).

## Scoring

An UltraStar song's notes score your singing. Turn on **Score my singing** in the Controller (it stays on for later songs) and the browser listens to this device's mic, never playing it back.

- A song scores up to 10,000 points: the share of each note held within a semitone of its pitch, in any octave, with golden notes counting double. Freestyle and rap notes don't count.
- When a scored song ends, its score stays up until **Next song**.
- Echo cancellation keeps out what it can of the song playing from the speakers. Headphones keep it out entirely.

:::note
The mic, like key and tempo, needs a secure connection: see [LAN playback and HTTPS](/guides/lan-https/).
:::

## Online

With `yt-dlp` on `PATH`, the Online tab searches YouTube for karaoke videos, or for original songs to play with LRCLIB lyrics.

- A picked track is fetched once into `<data-dir>/online/` (a few seconds; a karaoke video's picture, at most 720p, follows a little later and plays muted beside the audio). Searches are reused for 10 minutes.
- **Save offline** copies the playing track into the music folder as a `.ksong` bundle (audio, the karaoke video if any, LRCLIB lyrics matched to its length), the layout the [ai-separator CLI](/ai-separator/) reads. A track already in the library says "Already in your library" and makes no second folder.
