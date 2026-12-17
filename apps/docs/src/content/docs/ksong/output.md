---
title: What separate writes
description: The stems, lyrics and manifest fields ksong separate writes into each bundle, and how it keeps them safe.
sidebar:
  order: 5
---

`ksong separate` writes into each bundle in place (what `ksong get` saves is in [getting songs](/ksong/get/#what-it-saves)). Into each bundle, each file through a temporary file in the bundle that then replaces it, so a failed run never leaves half a file:

| File                                                               | When                                                                       |
| :----------------------------------------------------------------- | :------------------------------------------------------------------------- |
| `stems/instrumental.opus`, `stems/backing.opus`, `stems/lead.opus` | Always, unless intact stems are reused ([stems](#stems))                   |
| `lyrics.json` (`assets.lyrics`), word-timed                        | When its words aligned ([word sync](/ksong/word-sync/))                    |
| `lyrics.line.json`                                                 | When the bundle has none yet: the source line timing every run aligns from |
| `manifest.json`                                                    | Always ([below](#the-manifest))                                            |

## The manifest

`manifest.json` is read again right before it is written, with every field the run does not set kept as it was, including ones this tool does not know. The fields it sets ([the format](/reference/ksong/#the-manifest)):

- **`assets`:** the run's stems replace all three stem entries, so two stems drop `backing`. Except when the lead and backing split failed and the manifest lists three stems whose files are intact: then they stay, with the warning "The lead and backing split failed; the song kept its earlier three stems." `assets.lyrics` is set when `lyrics.json` is word-timed; a `sha256` that changed clears `reviewed` (the user reviewed other lyrics).
- **`capabilities`:** `hasThreeStems` and `hasTwoStems` as the stems are, `hasWordSync` when the lyrics are word-timed. The other flags stay.
- **`alignment`**, when words were aligned: `lines`, `aligned`, `shiftMs`.
- **`warnings`:** replaced with what this run could not do, and dropped when it did everything.
- **`lyricOffsetMs`:** aligning bakes the song's nudge into the word timing, so the nudge comes off. What is left is any nudge made in Encore during the run (the manifest's value now, less the one baked in). Then the stamps in `lyrics.line.json` move by the nudge baked in (clamped at 0), so the next `--resync` keeps it.

:::caution[Lyrics changed during the run]
If Encore replaced the song's lyrics during the run (**Try other lyrics** or **Use my .lrc**, which rewrite `lyrics.line.json` and `lyrics.json`), the run keeps its stems but drops its aligned lyrics, leaves the nudge alone and warns "The lyrics changed during the run; run --resync again."
:::

## Stems

- **Format:** Opus in Ogg (`audio/ogg`), 128 kbps, 48 kHz stereo, all three from the same 44.1 kHz separation so they stay sample-aligned for the mixer. Stems are not normalized, so they add back up to the original mix.
- **Two stems:** if pass 2 fails (a download, the model, memory), the run still succeeds with two stems: `instrumental` and `lead`, which then holds all the vocals, and `hasTwoStems: true`, and the warning "The lead and backing split failed; this song has two stems."
- **Failure:** if pass 1 fails, or the bundle's `assets.baseAudio` is missing, outside the bundle or not audio ffmpeg reads, the bundle fails and its manifest is left as it was.
- **Reuse:** when the manifest already lists `instrumental` and `lead` (and maybe `backing`) and every one of them is in the bundle with its `sha256`, the run reuses them and skips separation. Otherwise it separates again, `--resync` or not.
- **Safe writes:** each stem is written to a `.partial` file first and renamed, so a failed run never leaves half a stem where a good one was.
