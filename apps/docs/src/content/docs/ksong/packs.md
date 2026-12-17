---
title: Packs
description: The curated song packs, pack files of your own, and getting either with ksong get.
sidebar:
  order: 4
---

A pack is a list of songs to get in one go. ksong ships curated packs of well-known songs, and reads pack files of your own.

```console
$ ksong packs
classics	Karaoke Classics	39 songs
duets	Duets	25 songs
80s	80s Hits	40 songs
90s	90s Hits	37 songs
2000s	2000s Hits	38 songs
2010s	2010s Hits	38 songs
$ ksong packs duets
Elton John & Kiki Dee - Don't Go Breaking My Heart (1976), duet
Kenny Rogers & Dolly Parton - Islands in the Stream (1983), duet
$ ksong get --into ~/Music --pack 80s duets
```

- `ksong packs` lists the curated packs: name, title and song count, tab-separated.
- `ksong packs NAME_OR_FILE` lists the songs of one pack, or of a pack file, which it checks as `get` does.
- `ksong get --into DIR --pack NAME_OR_FILE...` gets their songs ([getting songs](/ksong/get/)), skipping those the folder has. Duets are saved with two singers, and a pack's years and genres go into each song's manifest.

The curated packs live in [`tools/ksong/src/ksong/packs/`](https://github.com/tbdsux/encore/tree/main/tools/ksong/src/ksong/packs) and ship with ksong.

## Pack files

A pack file is JSON in the shape of the curated packs, as Encore's pack **Export** wrote them, so those files work as they are:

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

- **`title`** (required): 1 to 60 characters. `id` and `description` may be there too.
- **`songs`** (required): 1 to 1000 songs, each once (same artist and title, letter case and punctuation aside).
- Each song has a **`title`** and an **`artist`** (required, at most 200 characters each, with a letter or a digit) and, if known, a **`year`** (1900 to this year), **`genres`** (up to 10, each a name of at most 40 characters), a **`language`** (a two-letter code in lower case, like `"en"`) and **`duet`** (`true` or `false`).

A file with anything wrong stops the run before anything is fetched, and ksong says what (exit code `2`): not JSON, more than one pack, an unknown field, a field of the wrong type, or any rule above, naming the song:

```console
$ ksong get --into ~/Music --pack friday.json
usage: ksong get [-h] --into DIR ...
ksong get: error: Song 2 ("Africa" by "Toto"): it is in the pack twice.
```
