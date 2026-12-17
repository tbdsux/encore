---
title: The .ksong format
description: The open song bundle every Encore app plays, its manifest and its files.
sidebar:
  order: 1
---

A `.ksong` bundle is one song with everything needed to sing it: audio, optional stems and video, timed lyrics, pitch notes and cover art. It is a folder, or an uncompressed zip, named `<something>.ksong`, with `manifest.json` at its root. Every other file is listed in the manifest's `assets` with its bundle-relative path and SHA-256.

```text
Paper Lanterns.ksong/
├── manifest.json
├── audio.opus
├── lyrics.json
├── pitch.json
└── art/cover.jpg
```

The [ksong toolkit](/ksong/) writes them: [`ksong get`](/ksong/get/) saves folder bundles, and [`ksong separate`](/ksong/output/) adds stems and word timing to them in place. Encore reads them from its music folders and writes only a song's lyric fixes and timing into them.

## Schemas

The format is defined by JSON Schema 2020-12 files in [`packages/protocol/schemas`](https://github.com/tbdsux/encore/tree/main/packages/protocol/schemas), with one valid example of each in [`packages/protocol/fixtures`](https://github.com/tbdsux/encore/tree/main/packages/protocol/fixtures) (a short word-timed duet):

| File            | Schema                                                                                                              | What it holds                                           |
| :-------------- | :------------------------------------------------------------------------------------------------------------------ | :------------------------------------------------------ |
| `manifest.json` | [`manifest.schema.json`](https://github.com/tbdsux/encore/blob/main/packages/protocol/schemas/manifest.schema.json) | Song identity, capabilities, singers and the asset list |
| `lyrics.json`   | [`lyrics.schema.json`](https://github.com/tbdsux/encore/blob/main/packages/protocol/schemas/lyrics.schema.json)     | Line- or word-timed lyrics, with each line's singer     |
| `pitch.json`    | [`pitch.schema.json`](https://github.com/tbdsux/encore/blob/main/packages/protocol/schemas/pitch.schema.json)       | Pitch notes for scoring and pitch bars                  |

## The manifest

Required fields:

| Field           | What it is                                                                        |
| :-------------- | :-------------------------------------------------------------------------------- |
| `schemaVersion` | Bundle spec version, for safe forward migrations                                  |
| `id`            | Stable track id (ULID or lowercase UUID) shared by every device                   |
| `title`         | Song title                                                                        |
| `artist`        | Main artist; `featuredArtists` lists the rest                                     |
| `durationMs`    | Exact original media duration                                                     |
| `lyricOffsetMs` | The timing nudge saved from the Controller, applied live to lyrics and pitch bars |
| `duetMode`      | Whether the song is solo or a duet                                                |
| `singers`       | Singer slots that lyric lines and pitch notes refer to                            |
| `capabilities`  | What the bundle can do: stems, word sync, pitch map, video, burned-in lyrics      |
| `assets`        | Every file in the bundle, keyed by role, with path, MIME type, size and SHA-256   |

Optional fields include `album`, `year`, `decade`, `genres`, `languages`, `romanizedAliases` (for search), `bpm`, `originalKey`, `lufsGainDb` (loudness offset to -14 LUFS), `source` (where the song came from, e.g. its LRCLIB record), `reviewed` and `warnings` (what the last `ksong separate` run could not do).

### Assets

`assets` keys each file by its role: `baseAudio`, `instrumental`, `backing`, `lead`, `lyrics`, `pitch`, `cover` and `video`. Each entry has:

```json
{
  "path": "audio.opus",
  "mimeType": "audio/ogg",
  "sizeBytes": 384000,
  "sha256": "e3aa4ebd4769cf0763d98a43143cd99d682241f0dda7d5412f5d186b1e3be32a"
}
```

`path` is a bundle-relative POSIX path: no leading `/`, no `.` or `..` segments, no backslashes. Readers must still resolve it safely inside the bundle.

## Versioning

The `.ksong` files carry their own `schemaVersion` / `formatVersion`, separate from the [API's protocol version](/reference/api/).
