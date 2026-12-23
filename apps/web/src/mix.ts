/** What this device remembers of the mixer: stem levels for every song, key and tempo song by song. */
import type { Stem } from '@encore/audio-web';

import { tempoRange } from './playback';
import type { QueueItem } from './room';

export type StemLevels = Record<Stem, number>;

const LEVELS_KEY = 'encore:stem-levels';
const SONGS_KEY = 'encore:song-mix';

/**
 * The vocals a guest may ask for with a song (plan §7.2), for that song alone. `full_backing`, which
 * the hub gives a request that names none, plays at the host's own levels.
 */
export const VOCAL_PRESETS: Partial<
  Record<QueueItem['vocalPreset'], { label: string; levels: StemLevels }>
> = {
  guide_vocals: { label: 'Guide vocals', levels: { instrumental: 1, backing: 1, lead: 0.3 } },
  acapella: { label: 'Vocals only', levels: { instrumental: 0, backing: 1, lead: 1 } },
};

function read(key: string): Record<string, unknown> {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(key) ?? 'null');
    return saved && typeof saved === 'object' ? { ...saved } : {};
  } catch {
    return {}; // storage blocked or corrupt
  }
}

function write(key: string, value: object) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // storage blocked: the mix lasts as long as the song
  }
}

const within = (value: unknown, min: number, max: number, otherwise: number) =>
  typeof value === 'number' && value >= min && value <= max ? value : otherwise;

/** The stem levels a request starts at: its vocal preset's, else the ones last set here. */
export function stemLevels({ vocalPreset }: Pick<QueueItem, 'vocalPreset'>): StemLevels {
  const saved = read(LEVELS_KEY);
  return (
    VOCAL_PRESETS[vocalPreset]?.levels ?? {
      instrumental: within(saved.instrumental, 0, 1, 1),
      backing: within(saved.backing, 0, 1, 1),
      lead: within(saved.lead, 0, 1, 1),
    }
  );
}

/** Keeps a stem's level for later songs, unless it was moved on a song with a guest's preset. */
export function saveStemLevel(
  { vocalPreset }: Pick<QueueItem, 'vocalPreset'>,
  stem: Stem,
  level: number,
) {
  if (!VOCAL_PRESETS[vocalPreset]) write(LEVELS_KEY, { ...read(LEVELS_KEY), [stem]: level });
}

export type SongMix = { key: number; tempo: number };

const songMixes = () => read(SONGS_KEY) as Record<string, Partial<SongMix> | undefined>;

/** The key and tempo a request starts at: the key its guest picked, else the song's last here. */
export function songMix({ songId, keyShift }: Pick<QueueItem, 'songId' | 'keyShift'>): SongMix {
  const saved = songMixes()[songId];
  return {
    key: keyShift || within(saved?.key, -12, 12, 0),
    tempo: within(saved?.tempo, tempoRange.min, tempoRange.max, 1),
  };
}

/** Keeps a song's key or tempo for the next time it plays here. */
export function saveSongMix(songId: string, change: Partial<SongMix>) {
  const { [songId]: saved, ...others } = songMixes();
  const mix = { key: 0, tempo: 1, ...saved, ...change };
  // A song back at its own key and tempo needs no entry.
  write(SONGS_KEY, mix.key === 0 && mix.tempo === 1 ? others : { ...others, [songId]: mix });
}
