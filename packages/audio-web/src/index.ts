/** Loudness target for party normalization (plan §3.4). */
export const TARGET_LUFS = -14;

/** Playback-rate ratio for a key shift, e.g. +12 semitones → 2. */
export const semitonesToPitchRatio = (semitones: number): number => 2 ** (semitones / 12);

/** Linear amplitude gain for a dB value, e.g. -6 dB → ~0.5. */
export const dbToGain = (db: number): number => 10 ** (db / 20);

/** dB value for a linear amplitude gain; 0 → -Infinity. */
export const gainToDb = (gain: number): number => 20 * Math.log10(gain);

/**
 * Normalization offset that brings a track measured at `integratedLufs` to the target: the
 * manifest's `lufsGainDb`. Apply it with `dbToGain`.
 */
export const lufsGainDb = (integratedLufs: number, targetLufs = TARGET_LUFS): number =>
  targetLufs - integratedLufs;

export { detectPitch, hzToMidi, Mic } from './mic';
export { type Anchor, Player, positionAt, type Stem, type StemUrls } from './player';
