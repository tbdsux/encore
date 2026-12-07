import { describe, expect, test } from 'bun:test';

import { TARGET_LUFS, dbToGain, gainToDb, lufsGainDb, semitonesToPitchRatio } from './index';

describe('semitonesToPitchRatio', () => {
  test.each([
    [0, 1],
    [12, 2],
    [-12, 0.5],
    [7, 1.4983070768766815],
  ])('%p semitones → %p', (semitones, ratio) => {
    expect(semitonesToPitchRatio(semitones)).toBeCloseTo(ratio, 12);
  });
});

describe('dB ↔ gain', () => {
  test.each([
    [0, 1],
    [20, 10],
    [-20, 0.1],
    [-6, 0.5011872336272722],
  ])('%p dB ↔ %p', (db, gain) => {
    expect(dbToGain(db)).toBeCloseTo(gain, 12);
    expect(gainToDb(gain)).toBeCloseTo(db, 12);
  });

  test('silence is -Infinity dB', () => {
    expect(gainToDb(0)).toBe(-Infinity);
  });
});

describe('lufsGainDb', () => {
  test('targets -14 LUFS by default', () => {
    expect(TARGET_LUFS).toBe(-14);
    expect(lufsGainDb(-20)).toBe(6);
    expect(lufsGainDb(-8)).toBe(-6);
    expect(dbToGain(lufsGainDb(TARGET_LUFS))).toBe(1);
  });

  test('accepts another target', () => {
    expect(lufsGainDb(-20, -16)).toBe(4);
  });
});
