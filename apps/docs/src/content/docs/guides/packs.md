---
title: Your own packs
description: Make, fill, export and import Catalog packs of your own.
sidebar:
  order: 3
---

**New pack**, at the end of the [Catalog](/guides/catalog/)'s pack pills, asks for a title of up to 60 characters that none of your other packs has, then opens the new, empty pack.

## Fill a pack

- **A catalog song:** pick **All**, find the song, and press its **Packs…** button (shown once you have a pack). Each pack of yours is a toggle there: on puts the song in, off takes it out.
- **A song from LRCLIB:** with your pack picked, search for the song and press **Get** under **More songs (LRCLIB)**. The song is added to the catalog (in My songs), put in your pack and fetched.

## Manage a pack

With your pack picked, each song has **Remove**, and the row of buttons under the filters has:

- **Get pack**, which fetches every song of the pack that is not in the library yet, as for a curated pack.
- **Rename**, with the same title rules as **New pack**.
- **Export**, which downloads the pack as a JSON file named after its title (My songs has **Export** and **Remove** too).
- **Delete pack**, which asks first.

## Import a pack

**Import pack**, next to **New pack**, makes a pack from such a file. It takes the files Export writes and the curated pack files in [`core/catalog/packs/`](https://github.com/tbdsux/encore/tree/main/core/catalog/packs) as they are: a title, a list of songs, each with a title and an artist and, if known, a year, genres, a two-letter language code and whether it is a duet.

A song the catalog has (same artist and title) keeps its own details; any other becomes a new catalog song, looked up on LRCLIB and YouTube only when you get it, so a song with no match shows as unavailable then.

A file with anything wrong is not imported at all, and Encore says what: not JSON, an unknown field, a title another of your packs has, no songs or more than 1000, a song without a title or artist, with a year outside 1900 to this year, or listed twice. Files are limited to 1 MB.

## Your library is never touched

Removing a song, or deleting a pack, takes songs out of the pack only. A song then left in no pack (curated, My songs or yours) and not in your library leaves the catalog, and its queued download is cancelled; get it again from **More songs** or a pack file. A song in your library stays in the catalog, linked to its library song.

Packs and their songs are kept in the index (`<data-dir>`), so they stay across restarts and updates, and songs a later release drops from the curated packs stay in yours.

## API

| Request                                              | What it does                                           |
| :--------------------------------------------------- | :----------------------------------------------------- |
| `GET /api/v1/catalog/packs`                          | Lists the packs; the ones you made have `"user": true` |
| `POST /api/v1/catalog/packs` with `{"title": "…"}`   | Makes a pack                                           |
| `PATCH /api/v1/catalog/packs/{pack}` with a title    | Renames it                                             |
| `PUT /api/v1/catalog/packs/{pack}/entries/{id}`      | Puts a catalog song in it                              |
| `DELETE /api/v1/catalog/packs/{pack}/entries/{id}`   | Takes a catalog song out (works on pack `mine` too)    |
| `DELETE /api/v1/catalog/packs/{pack}`                | Deletes the pack                                       |
| `GET /api/v1/catalog/packs/{pack}/export`            | Downloads a pack file                                  |
| `POST /api/v1/catalog/packs/import` with a pack file | Makes a pack from it                                   |
