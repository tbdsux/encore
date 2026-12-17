---
title: Word sync
description: How ksong separate times each word of LRCLIB's line-timed lyrics against the vocal stems, and how well it does.
sidebar:
  order: 6
---

LRCLIB times lines, not words, so the player sweeps each line evenly and drifts from fast and slow words. After the stems, [`align.py`](https://github.com/tbdsux/encore/blob/main/tools/ksong/src/ksong/align.py) aligns the bundle's known lyrics to the isolated vocals: the lead and backing stems summed, since group choruses and the echoes LRCLIB writes in parentheses are in the backing stem. It is forced alignment of the words it already has, not transcription.

## Steps

1. **Input:** `lyrics.line.json` beside `lyrics.json` (`timingGranularity: line`): the source line timing, which every run aligns from, so a re-sync starts from LRCLIB's stamps (or the user's own lyrics), not from the last run's words. [`ksong get`](/ksong/get/) and Encore's lyric fixes write it with line-timed lyrics; a bundle without one gets it on its first run, a copy of `lyrics.json` when that is line-timed. Word-timed lyrics with no source (LRCLIB's own word timing) stay as they are, except with `--resync`, which first takes their line stamps and text as the source. Plain lyrics have no stamps to anchor on and are left alone.
2. **Nudge:** every source stamp first moves by `lyricOffsetMs`, so the user's nudge becomes part of the timing. Once the aligned lyrics are in place, the run takes the nudge off `lyricOffsetMs` and moves the stamps in `lyrics.line.json` by the same amount, so the next run starts from the nudged stamps.
3. **Whole-record offset:** LRCLIB records are often timed to another master of the song, so every stamp is off by the same few seconds. Each line is first aligned in a wide window (4 s around its stamps); when at least 3 lines align steadily and the median distance of their offsets from their median is at most 500 ms (so up to half may disagree), every stamp moves by that median, the lines that will not align too.
4. **One line at a time:** each line is then aligned in its own window, from 1 s before its stamp to 1 s after the next line's, so one bad line cannot derail the rest. CTC star tokens at both ends absorb the neighbouring lines' singing inside the margins.
5. **Confidence:** the model's letter probabilities say little about singing (correct chorus lines scored as low as wrong ones), so each line is aligned three times, with the model hearing 0, 1 and 2 s more audio around the window. Each word takes the middle of the three answers. A line is kept only when the three agree (word starts on average within 150 ms of that middle), it starts by its stamp plus 1 s, and none of its words starts after the next line's stamp, except words in parentheses: a backing echo may run into the next line, up to the 1 s margin.
6. **Fallback:** a line that fails keeps its stamps and gets one token spanning the whole line, which the player sweeps exactly as before. If no line aligns, or alignment fails outright (a download, the model), `lyrics.json` is left as it was (and so is the nudge) and the run still succeeds with its stems, with the warning "Word sync failed: " and why: "no line matched the singing." or the error.

## Output

`lyrics.json`, written through a `.partial` file, with `timingGranularity: word` and every line carrying:

- `tokens`: each word's `text` with its trailing space or punctuation, `startMs` and `endMs`;
- `timing`: `word` when it aligned, `line` when it kept its even sweep;
- every other line field as it was. An aligned line's `startMs` moves earlier when its first word comes before the stamp, and its `endMs` becomes the end of its last word.

The manifest gets the file as `assets.lyrics`, `capabilities.hasWordSync` and `alignment`:

| Field     | What it counts                                                                                                     |
| :-------- | :----------------------------------------------------------------------------------------------------------------- |
| `lines`   | The lines it tried: those with letters to align, so not `♪` or empty lines                                         |
| `aligned` | The lines it kept                                                                                                  |
| `shiftMs` | How far every stamp moved before the lines were aligned: the nudge plus the whole-record offset; positive is later |

Encore shows a song as **Needs review** when fewer than 80% were kept. When no line aligns, it gets none of the three. Lyrics already word-timed (LRCLIB's own, or by an earlier run stopped before it wrote the manifest) are recorded as `assets.lyrics` with `hasWordSync`, without `alignment`.

## Scripts

uroman romanizes the text, so any script aligns. Han, kana and Hangul align per character (small kana and `ー` stay with the character before), which gives CJK songs syllable-level timing. Latin words are not split into syllables. Punctuation, digits and `♪` have no letters to align and ride with the word before.

## How well it does

Measured with the full path (`ksong get`: LRCLIB lyrics and the matched upload; then `ksong separate`: both separation passes and alignment) on an Apple M5 Pro, as lines aligned out of lines tried, first on the lead stem alone with stamps taken as written, then with every step above:

| Song                                                      | Lead stem, stamps as written |     Now |
| :-------------------------------------------------------- | ---------------------------: | ------: |
| a-ha, _Take On Me_ (record about 3 s late for the upload) |                       7 / 34 | 31 / 34 |
| ABBA, _Dancing Queen_ (record about 2 s early)            |                      25 / 35 | 34 / 35 |
| Adele, _Rolling in the Deep_ (call-and-response chorus)   |                      29 / 68 | 53 / 68 |

Most lines still left are chorus lines whose backing part overlaps the next line by more than the 1 s margin, or whose three passes disagree. An earlier lead-only run, checked by hand against 13 word onsets read off the lead stem's spectrogram, put 12 within 50 ms (median error 10 ms); LRCLIB's own stamps for the same lines were 290–550 ms late.

## Known limits

- uroman reads kanji with Chinese readings (`君` as `jun`, not `kimi`), so kanji-heavy Japanese lines align worse and more of them fall back; a dictionary-based reading (kanji to kana) would fix it.
- Lines whose backing part overlaps another sung line can still fall back when the three passes disagree.

When a song falls back too much, [fixing a song](/guides/fixing-a-song/) covers picking other lyrics, your own `.lrc`, and nudging the timing before a `--resync`.
