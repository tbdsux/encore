---
title: The Catalog
description: Get well-known songs as the original recording with timed lyrics, the job queue, and how a song is picked.
sidebar:
  order: 2
---

The Library's Catalog tab lists curated packs of well-known songs (classics, duets, the 80s to the 2010s), loaded into the index at startup.

**Get** fetches one song, or a whole pack, one song a second: the YouTube upload of the original recording and LRCLIB lyrics timed to it ([how a song is picked](#how-a-song-is-picked)), saved into the music folder as a `.ksong` bundle. A song with no synced lyrics or no matching upload is marked unavailable. Duets are saved with two singers, so they show under the Library's Duets filter.

A fetched song plays right away with its line-timed lyrics. Stems and word-timed lyrics come from the [ai-separator CLI](/ai-separator/), run on the music folder.

**More songs (LRCLIB)** gets songs outside the packs ([any song](#any-song-more-songs)), and **New pack** makes a [pack of your own](/guides/packs/).

## What Encore needs

The Catalog tab says what Encore itself is missing:

| Notice                      | What to do                                                                                                                        |
| :-------------------------- | :-------------------------------------------------------------------------------------------------------------------------------- |
| Install yt-dlp to get songs | `brew install yt-dlp`. Get is off until then; no restart needed.                                                                  |
| Choose a music folder       | Catalog songs are saved into it: pick one with **Choose folder** (desktop) or `-library-dir` (server), or plug its drive back in. |
| yt-dlp &lt;version&gt;      | All set.                                                                                                                          |

## The job queue

Fetches run one at a time, from a queue that survives restarts (`GET /api/v1/jobs`). A strip at the top of the Catalog tab shows what runs and how many songs wait, with about how long they take.

- **Order:** a song you **Get** on its own goes ahead of the songs of a pack. **Get** on a pack first says how many songs it will get and about how long that takes.
- **Cancel:** each waiting or running row has **Cancel**, and **Stop all** empties the queue (`POST /api/v1/jobs/{id}/cancel`, `POST /api/v1/jobs/cancel`, with `{"pack": "80s"}` for one pack's songs).
- **Retry failed (N)** queues the failed songs again (`POST /api/v1/jobs/retry-failed`).
- **Waiting, not failing:** what is not the song's fault makes its job wait, with the reason in its row, and continue by itself:
  - the music folder is not connected (an unplugged drive): fetches wait until it is back, and its songs stay in the library;
  - a network error, LRCLIB being busy or YouTube's rate limit: one more try after 5 minutes.

  A job Encore crashed during three times fails instead of starting again; quitting does not count.

- **Keeping at it:** while jobs wait or run, the desktop app keeps the computer from sleeping (checked every 30 seconds). Closing its window leaves it running until the queue is done, then it quits; quitting asks first, and what is left continues at the next start. On macOS, encore-server runs `caffeinate -i` for the same purpose.

## How a song is picked

- **Recording:** LRCLIB's synced records of the song are grouped by length (within 2 seconds), one group per recording, the group with the most records first. When the full artist credit finds none, the first credited artist is tried alone (credits split at `feat.`, `ft.`, `featuring`, `&`, `,`, `x` and `with`), then a free-text search for the title and that artist.
- **Upload:** for each recording in turn, two YouTube searches (`Artist - Title`, `Artist Title audio`) are ranked against its length; the first recording with a match wins. An upload must be within 2 seconds of it, have every word of the song's title, and be by a credited artist: on their channel (`- Topic` and VEVO channels first) or named at the start of its title. Karaoke, instrumental, cover, live, remix, sped-up and similar uploads are skipped, and so are soundalikes and re-recordings ("originally performed by", "in the style of", "made famous by", "tribute", "re-recorded", "soundalike"), unless the song's own title has the word. When a download fails (say, blocked in this country), the next two uploads are tried.
- **Lyrics:** within a recording, word-timed records come first, then the one whose line stamps agree best with the others, then the one with the most lines. A word-timed record is saved as it is when the upload is within 1 second of it, and the ai-separator CLI keeps its timing; otherwise its synced lines are saved and the CLI times the words. The bundle's manifest names the record (`source.lyrics`, e.g. `{"provider": "lrclib", "id": "123"}`).
- **No twins:** an upload already in the library (saved offline, or by an earlier Get) is linked instead of saved again. A catalog entry links to a song already in the library only when it is a bundle saved from an online upload, without video and without karaoke, live or similar words in its title, so a karaoke MP3 of a catalog song in the music folder does not stop Get from fetching the original.
- **Cache:** a fetched upload leaves `<data-dir>/online/` once its bundle is saved, and at startup files in `<data-dir>/online/` and `<data-dir>/audio/` (the audio of video songs) unused for 30 days are deleted.

## Any song: More songs

Type at least two letters into the Catalog search: under the results, **More songs (LRCLIB)** lists songs LRCLIB has synced lyrics for (`GET /api/v1/catalog/more?q=`), with their length and a **Words** badge when the record is word-timed.

**Get** adds one to the catalog in the pack **My songs** (`POST /api/v1/catalog/entries` with `{"lrclibId": "123"}`) and fetches it like a catalog song, trying the record you picked first. A song already in the catalog shows **In catalog** instead. Your songs stay in My songs across restarts.
