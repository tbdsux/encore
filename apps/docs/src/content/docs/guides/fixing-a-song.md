---
title: Fixing a song
description: Review word sync, pick other lyrics, fix timing, swap a wrong recording and remove a song.
sidebar:
  order: 5
---

Lyrics and timing have a button in the app, and a wrong recording a [ksong](/ksong/) command; none needs a folder deleted or the song downloaded again. They change `.ksong` folder bundles only.

## Review

A song that needs a look has a **Needs review** badge in the Library, which says why ("53 of 68 lines word-synced; lyrics moved −1.4 s", or "Word sync failed: …") and opens the Review sheet; **Fix lyrics…** in Now Playing opens it too.

- **Looks good** marks the song reviewed, and the badge goes (`reviewed` in its manifest; new lyrics clear it).
- **Try other lyrics** lists the song's other LRCLIB records within 2 seconds of its length.
- **Use my .lrc** takes an `.lrc` file with `[mm:ss.xx]` stamps.

Either of the last two replaces the lyrics with line-timed ones at once, and [`ksong separate --resync`](/ksong/usage/#--resync) on the song's folder times their words. When ksong finds the lyrics changed while it ran, it keeps the new ones and says to run `--resync` again.

## Timing

- **Nudge:** a nudge in the lyric timing controls is kept in the bundle's manifest too, so it survives a lost index. `ksong separate --resync` aligns the words again from the nudged lines; the nudge then reads 0, as it is part of the timing.
- **Audio delay**, under the timing controls, is set once per device (browser storage) for speakers that play late, such as Bluetooth or AirPlay: every song's lyrics and video wait that long.

## Wrong recording

`ksong uploads "Artist - Title"` lists the other uploads ranked for a song, and `ksong get` with `--replace` saves the one you pick in place of the old bundle, keeping its id, so the library keeps its place and nudge; it has no stems until `ksong separate` runs on it again. See [replace a song](/ksong/get/#replace-a-song).

## Remove a song

**Remove from library** moves a song's bundle into `.encore-trash` in its music folder, which the scan skips; move it back to restore it. To take a whole folder out of the library, remove it in [Music folders](/guides/library/#music-folders): its files stay as they are.

## `lyrics.line.json`

Every bundle keeps the line-timed lyrics its words were aligned from beside `lyrics.json`, so `ksong separate --resync` starts again from them, not from the last alignment; a nudge it made part of the timing moves them too. A bundle word-synced before it existed gets it from the lines of its current lyrics at its first re-sync, or from the record when it takes other lyrics.
