/**
 * Demo library, for the Controller when no Encore server answers, the design showcase and tests:
 * the protocol's fixture duet plus made-up songs that reuse its timing.
 */
import type { Manifest } from '@encore/protocol';
import manifestFixture from '@encore/protocol/fixtures/manifest.json';

const fixture = manifestFixture as Manifest;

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

/** Local search over the demo library; the server does this with `GET /songs/search`. */
export function searchLibrary(query: string): Manifest[] {
  const q = query.trim().toLowerCase();
  if (!q) return library;
  return library.filter((song) => `${song.title} ${song.artist}`.toLowerCase().includes(q));
}
