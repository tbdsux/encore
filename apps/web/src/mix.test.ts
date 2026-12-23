import { expect, test } from 'bun:test';

import { saveSongMix, saveStemLevel, songMix, stemLevels } from './mix';

const mine = { vocalPreset: 'full_backing' } as const;
const guided = { vocalPreset: 'guide_vocals' } as const;

test('stem levels hold for later songs, but not those of a guest’s preset', () => {
  expect(stemLevels(mine)).toEqual({ instrumental: 1, backing: 1, lead: 1 });
  saveStemLevel(mine, 'lead', 0);
  saveStemLevel(mine, 'backing', 0.6);
  expect(stemLevels(mine)).toEqual({ instrumental: 1, backing: 0.6, lead: 0 });

  expect(stemLevels(guided)).toEqual({ instrumental: 1, backing: 1, lead: 0.3 });
  saveStemLevel(guided, 'lead', 0.8);
  expect(stemLevels(mine).lead).toBe(0);
});

test('key and tempo come back with their song; the key a guest picked goes first', () => {
  const africa = { songId: 'africa', keyShift: 0 };
  saveSongMix('africa', { key: -3 });
  saveSongMix('africa', { tempo: 0.9 });
  expect(songMix(africa)).toEqual({ key: -3, tempo: 0.9 });
  expect(songMix({ songId: 'rosanna', keyShift: 0 })).toEqual({ key: 0, tempo: 1 });
  // A guest's key plays, and moving only the tempo doesn't keep it as the song's.
  expect(songMix({ ...africa, keyShift: 2 }).key).toBe(2);
  saveSongMix('africa', { tempo: 1 });
  expect(songMix(africa)).toEqual({ key: -3, tempo: 1 });

  saveSongMix('africa', { key: 0 });
  expect(localStorage.getItem('encore:song-mix')).toBe('{}'); // as it was: nothing to keep
});

test('a corrupt or out-of-range mix falls back to the song as it is', () => {
  localStorage.setItem('encore:stem-levels', '{"lead":"loud","backing":7}');
  expect(stemLevels(mine)).toEqual({ instrumental: 1, backing: 1, lead: 1 });
  localStorage.setItem('encore:song-mix', '{"africa":{"key":40,"tempo":9}}');
  expect(songMix({ songId: 'africa', keyShift: 0 })).toEqual({ key: 0, tempo: 1 });
  localStorage.setItem('encore:song-mix', 'nonsense');
  expect(songMix({ songId: 'africa', keyShift: 0 })).toEqual({ key: 0, tempo: 1 });
});
