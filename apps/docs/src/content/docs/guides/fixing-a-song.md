---
title: Fixing a song
description: Review word sync, pick other lyrics, fix timing and swap a wrong recording.
sidebar:
  order: 5
---

Each bad result has a button in the app; none needs a folder deleted or the song downloaded again. They change `.ksong` folder bundles only.

## Review

A **Needs review** row says why ("53 of 68 lines word-synced; lyrics moved −1.4 s", or "Word sync failed: …") under the song, and its **Needs review** badge opens the Review sheet; **Fix lyrics…** in Now Playing opens it too.

- **Looks good** marks the song reviewed, so it counts as ready (`reviewed` in its manifest; new lyrics clear it).
- **Try other lyrics** lists the song's other LRCLIB records within 2 seconds of its length.
- **Use my .lrc** takes an `.lrc` file with `[mm:ss.xx]` stamps.

Either of the last two replaces the lyrics with line-timed ones at once, and [`ai-separator --resync`](/ai-separator/usage/#--resync) on the song's folder times their words. When the CLI finds the lyrics changed while it ran, it keeps the new ones and says to run `--resync` again.

## Timing

- **Nudge:** a nudge in the lyric timing controls is kept in the bundle's manifest too, so it survives a lost index. `ai-separator --resync` aligns the words again from the nudged lines; the nudge then reads 0, as it is part of the timing.
- **Audio delay**, under the timing controls, is set once per device (browser storage) for speakers that play late, such as Bluetooth or AirPlay: every song's lyrics and video wait that long.

## Wrong recording, or gone

A catalog row with a song, or one whose fetch found no upload or broke, has a **More** menu:

- **Choose another upload…** lists the other ranked uploads, and **Paste a YouTube link…** takes any upload's link; either downloads it and saves a new bundle in place of the old, without stems until `ai-separator` runs on it again.
- **Remove from library** (for a song) cancels its pending downloads (a new upload picked for it, say) and moves its bundle into `.encore-trash` in its folder (which the scan skips; move it back to restore it), and the entry shows **Get** again.

## `lyrics.line.json`

Every bundle keeps the line-timed lyrics its words were aligned from beside `lyrics.json`, so `ai-separator --resync` starts again from them, not from the last alignment; a nudge it made part of the timing moves them too. A bundle word-synced before it existed gets it from the lines of its current lyrics at its first re-sync, or from the record when it takes other lyrics.
