---
title: The party room
description: The Stage display, the guest remote, singers taking turns, the host PIN and the same-site rule.
sidebar:
  order: 6
---

Opening the Controller starts the party room (`POST /api/v1/rooms`), or rejoins it after a reload: the queue lives there, so it survives the reload and shows guests' requests. A server runs one room, kept in memory until it stops.

## Stage

**Open Stage** (a window of its own in the desktop app), or `/stage` in a TV's browser, follows the room: the song being sung, its lyrics on the Controller's clock (play, pause, seek, tempo and lyric timing), Up next, the room code, and a QR code that opens the guest Remote. The Controller's Classic / Modern buttons switch its theme.

Its screen stays on as long as the Stage is open. In a TV's browser that needs a [secure connection](/guides/lan-https/); over plain HTTP, turn the TV's own screen saver off.

## Guests

Guests scan the code (or open **Guest remote**'s address), pick a name and an avatar, search the library and queue songs; no account. Songs on an unplugged drive show dimmed and can't be queued. A phone that wakes from its lock screen reconnects by itself.

A tap on a song queues it as it is. Its options button sets how to sing it first, for that request alone:

- **Key:** up to 12 semitones up or down.
- **Vocals**, on a song with stems: as the host has them, **Guide vocals** (the lead sings along quietly) or **Vocals only**.
- **Sing with:** a duet partner among the room's guests. The Stage and the queue name you both; it counts as your turn, not theirs.

## The queue

The host moves requests up and down and removes any, in the Controller's **Up next** or, on a phone that hosts, in its queue. Guests remove their own requests, and move one ahead of their earlier ones; nobody else's turn changes.

The QR code names this computer's address on the LAN, with the port the Controller was opened on. The desktop app serves phones on port 8080 of every interface (another free port when that one is taken).

:::tip
In development, phones reach the web dev server only when it listens on the LAN: `bun run --cwd apps/web dev --host`.
:::

## Singers take turns

On by default: each request goes after every other singer's earlier turns, round-robin by singer name. Off, requests queue in the order they come.

## Host PIN

Off by default: with it off, every device on the LAN may host and change the library. The host turns it on, changes it or turns it off beside **Singers take turns**.

With it on, only a host:

- skips songs, removes or moves other people's requests, and changes the party's settings;
- changes the library or the server: deleting songs, adding, removing or browsing [music folders](/guides/library/#music-folders), lyric fixes and timing.

A guest hosts from the Remote with **Host? Enter PIN**. Entering the PIN gets a host token that lasts a day, renews itself while the screen is in use, and outlives a restart, so the host doesn't type the PIN again. Five wrong PINs within a minute lock that address out for five minutes. The server keeps the PIN, hashed, and the key that signs host tokens in its library index.

## Same site

A browser may change things, or open the room's socket, only from Encore's own pages (or the desktop app's), so a page elsewhere can't drive the party from a guest's phone. Apps and tools that send no `Origin` header are let through.
