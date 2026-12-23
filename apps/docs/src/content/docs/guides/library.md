---
title: Your library
description: The music folders Encore plays from, external drives included, the songs, lyrics and videos in them, and scoring.
sidebar:
  order: 1
---

Encore plays what is in your music folders, and keeps scanning them. It downloads nothing itself: the [ksong toolkit](/ksong/) gets songs into a music folder, and Encore picks them up.

## Music folders

The Library's folder button opens **Music folders**: every folder Encore scans, how many songs each holds, and whether it is connected.

- **Add folder** picks a folder with the system's dialog in the [desktop app](/start/desktop/). In a browser it opens a browser of the folders on the computer Encore runs on (the server's, not the phone's or laptop's you are holding): your home folder, each drive, and the whole computer to start from. The folder is scanned at once.
- A folder inside another one of the list, or holding one, is refused, so no song is listed twice. So is a whole disk (`/`, `C:\`): pick the folder your music is in.
- **Remove** takes a folder's songs out of the library. Its files stay as they are.
- **Set at startup:** folders given to the [server](/start/server/) with `-library-dir` or `ENCORE_LIBRARY_DIR` show first and can't be removed in the app, since they would come back at the next start.
- With the [Host PIN](/guides/party-room/#host-pin) on, only the host adds, removes or browses folders.

### External drives

A folder on a drive that is unplugged shows **Drive not connected**. Its songs stay in the library, dimmed with the same label, and can't be played or queued; guests see them that way too. Plug the drive back in and they play again within 10 seconds, with nothing scanned from scratch, as long as the drive mounts at the same path (the same drive name on macOS, the same mount point on Linux, the same letter on Windows).

## Songs

- **Audio:** mp3, m4a, aac, flac, ogg, opus and wav files, read with `ffprobe` (title and artist tags, else `Artist - Title.mp3` names).
- **Video:** mp4, m4v, mov and webm videos, whose audio `ffmpeg` copies out on first play while the video plays muted beside it.
- **MP3+CDG:** an mp3 with a `.cdg` file of its name plays as MP3+CDG karaoke, its graphics drawn in the browser, and so does each such pair in a `.zip`: a zipped song or a whole pack, played from the zip as it is.
- **`.ksong` bundles:** a folder, or an uncompressed zip, with a `manifest.json` ([the format](/reference/ksong/)).

`ffmpeg` also measures each song's loudness so all play at -14 LUFS, and genre and date tags feed the Library's filter pills.

Every folder is rescanned every 10 seconds, skipping unchanged files, so songs added, changed or removed show up on their own; a folder that turns up empty (an unplugged drive) keeps its songs.

### Covers

A bundle brings its own cover (`ksong get` saves the upload's thumbnail). For any other song Encore takes, in this order:

1. The picture beside it with its name (`Artist - Title.jpg`), or the one an UltraStar song's `#COVER` names.
2. The picture in its tags.
3. A picture named `cover` or `folder` in its folder.

Pictures are jpg, png or webp files. A song without one gets a gradient of its own, as do videos with no picture beside them and songs in a `.zip`. `ffmpeg` makes a small copy of each cover the first time it shows.

## Playing

- **Move through the song:** drag the timeline, or press the left and right arrow keys to skip 10 seconds. Space plays and pauses.
- **Key, tempo and stem levels:** the device remembers each song's key and tempo, and its stem levels for every song, so a lead vocal turned down stays down. A guest's own choices ([the party room](/guides/party-room/#guests)) apply to their request alone.
- **Screen:** it stays on while a song plays. In a browser that needs a secure connection: see [LAN playback and HTTPS](/guides/lan-https/).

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
