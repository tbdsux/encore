/**
 * Demo data until the Go core serves `/api/v1` and the room WebSocket (Step 5): the protocol's
 * fixture duet plus made-up songs that reuse its timing. Screens read only these exports, so each
 * one can be swapped for a query or a room event without touching the screens' markup.
 */
import type { components, Lyrics, Manifest } from '@encore/protocol';
import lyricsFixture from '@encore/protocol/fixtures/lyrics.json';
import manifestFixture from '@encore/protocol/fixtures/manifest.json';

type Avatar = components['schemas']['Avatar'];
type OnlineCandidate = components['schemas']['OnlineCandidate'];

/** Mirrors `QueueItem` in asyncapi.yaml; use the generated type once room payloads are generated. */
export type QueueItem = {
  id: string;
  guestId: string;
  singerName: string;
  sourceType: 'local' | 'online_live';
  songId?: string;
  onlineCandidate?: OnlineCandidate;
  title: string;
  artist?: string;
  keyShift: number;
  vocalPreset: 'full_backing' | 'guide_vocals' | 'acapella';
};

/** Mirrors `Guest` in asyncapi.yaml. */
export type Guest = { id: string; nickname: string; avatar: Avatar };

const fixture = manifestFixture as Manifest;
export const lyrics = lyricsFixture as Lyrics;

const extra: [title: string, artist: string, minutes: number, key: string, stems: boolean][] = [
  ['Neon Harbor', 'The Late Arrivals', 3.7, 'A', true],
  ['Velvet Hour', 'Mira Sol', 4.1, 'F#m', true],
  ['Second Verse', 'June & the Kites', 3.2, 'D', false],
  ['Gold Record Summer', 'Harbor Lights', 3.5, 'E', true],
  ['Slow Dance Static', 'Night Bus', 4.4, 'Bbm', false],
  ['Overture for Two', 'Coral Avenue', 2.9, 'G', true],
  ['Last Train Home', 'Static Bloom', 3.9, 'Cm', false],
];

function mockSong(
  [title, artist, minutes, originalKey, hasThreeStems]: (typeof extra)[number],
  index: number,
): Manifest {
  return {
    ...fixture,
    id: `mock-${index + 1}`,
    title,
    artist,
    featuredArtists: [],
    durationMs: Math.round(minutes * 60_000),
    originalKey,
    duetMode: 'solo',
    capabilities: { ...fixture.capabilities, hasThreeStems },
  };
}

export const library: Manifest[] = [fixture, ...extra.map(mockSong)];

const HUES = [32, 215, 330, 150, 85, 265, 10, 190];

/** Cover art URL. shortcut: generated gradients; real covers stream from `/songs/{id}/stream/cover`. */
export function coverUrl(song: Pick<Manifest, 'id'>): string {
  let hash = 0;
  for (const char of song.id) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  const hue = HUES[hash % HUES.length] ?? 0;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><defs><linearGradient id="g" x2="1" y2="1"><stop offset="0" stop-color="oklch(0.74 0.16 ${hue})"/><stop offset="1" stop-color="oklch(0.34 0.13 ${hue + 40})"/></linearGradient></defs><rect width="100" height="100" fill="url(#g)"/><circle cx="70" cy="32" r="20" fill="oklch(0.96 0.06 ${hue + 20} / 0.5)"/><path d="M0 78 Q30 62 55 76 T100 70 V100 H0Z" fill="oklch(0.2 0.05 ${hue} / 0.45)"/></svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

/** A queued song's cover: the online thumbnail, or the generated one. */
export const itemCover = (item: QueueItem): string =>
  item.onlineCandidate?.thumbnailUrl ?? coverUrl({ id: item.songId ?? item.id });

export const guestById = (id: string) => [host, ...guests].find((guest) => guest.id === id);

export const nowPlaying = fixture;

/** Songs the host adds from the Controller are queued under this profile. */
export const host: Guest = {
  id: 'host',
  nickname: 'Host',
  avatar: { emoji: '🎤', color: '#f6c159' },
};

export const guests: Guest[] = [
  { id: 'g-ada', nickname: 'Ada', avatar: { emoji: '🦊', color: '#fa8746' } },
  { id: 'g-ben', nickname: 'Ben', avatar: { emoji: '🐙', color: '#68cbfb' } },
  { id: 'g-cleo', nickname: 'Cleo', avatar: { emoji: '🌻', color: '#f6c159' } },
];

/** The duet being sung right now. */
export const nowSinging: Guest[] = [guests[0]!, guests[1]!];

let lastId = 0;

/** A local song requested by `guest`; the server assigns ids and rotation order (`queue.add`). */
export const toQueueItem = (song: Manifest, guest: Guest): QueueItem => ({
  // Not crypto.randomUUID(): guests reach the LAN server over plain http, which is not a secure context.
  id: `local-${++lastId}`,
  guestId: guest.id,
  singerName: guest.nickname,
  sourceType: 'local',
  songId: song.id,
  title: song.title,
  artist: song.artist,
  keyShift: 0,
  vocalPreset: 'full_backing',
});

/** An online track requested by `guest`; its audio is fetched when it starts playing. */
export const toOnlineQueueItem = (candidate: OnlineCandidate, guest: Guest): QueueItem => ({
  id: `online-${++lastId}`,
  guestId: guest.id,
  singerName: guest.nickname,
  sourceType: 'online_live',
  onlineCandidate: candidate,
  title: candidate.title,
  artist: candidate.channel,
  keyShift: 0,
  vocalPreset: 'full_backing',
});

export const queue: QueueItem[] = [
  toQueueItem(library[1]!, guests[1]!),
  { ...toQueueItem(library[3]!, guests[2]!), keyShift: -2 },
  toQueueItem(library[5]!, guests[0]!),
];

/** Local search over the demo library; the server does this with `GET /songs/search`. */
export function searchLibrary(query: string): Manifest[] {
  const q = query.trim().toLowerCase();
  if (!q) return library;
  return library.filter((song) => `${song.title} ${song.artist}`.toLowerCase().includes(q));
}
