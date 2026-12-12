import { describe, expect, test } from 'bun:test';

import type { Pitch } from '@encore/protocol';

import { MAX_SCORE, Scorer } from './score';

const pitch: Pitch = {
  sampleIntervalMs: 20,
  vocalRangeMidi: { minMidi: 60, maxMidi: 64 },
  notes: [
    { startMs: 0, endMs: 1000, midiNote: 60, singer: 'A' },
    { startMs: 1000, endMs: 1500, midiNote: 64, singer: 'A', isGoldenNote: true },
  ],
};

/** Sings `midi` from `from` to `to` ms in 20 ms steps. */
function sing(scorer: Scorer, from: number, to: number, midi: number | undefined, key = 0) {
  for (let ms = from; ms <= to; ms += 20) scorer.sample(ms, midi, key);
}

describe('Scorer', () => {
  test('gives every point for the whole melody on pitch', () => {
    const scorer = new Scorer(pitch);
    sing(scorer, 0, 1000, 60.4);
    sing(scorer, 1020, 1500, 64);
    expect(scorer.score).toBe(MAX_SCORE);
  });

  test('counts golden notes double, by how long each is held', () => {
    const scorer = new Scorer(pitch);
    sing(scorer, 1000, 1500, 64); // 2 × 500 of the 1000 + 2 × 500 weighted ms
    expect(scorer.score).toBe(MAX_SCORE / 2);
  });

  test('takes any octave, and nothing a semitone and more off', () => {
    const scorer = new Scorer(pitch);
    sing(scorer, 0, 1000, 48); // an octave down
    expect(scorer.score).toBe(MAX_SCORE / 2);
    const off = new Scorer(pitch);
    sing(off, 0, 1000, 61.5);
    sing(off, 1020, 1500, undefined); // silence
    expect(off.score).toBe(0);
  });

  test('follows the key shift', () => {
    const scorer = new Scorer(pitch);
    sing(scorer, 0, 1000, 62, 2);
    expect(scorer.score).toBe(MAX_SCORE / 2);
  });

  test('counts a note sung twice, or a seek across it, once', () => {
    const scorer = new Scorer(pitch);
    sing(scorer, 0, 1000, 60);
    sing(scorer, 0, 1000, 60);
    expect(scorer.score).toBe(MAX_SCORE / 2);
    const jumped = new Scorer(pitch);
    jumped.sample(0, 60, 0);
    jumped.sample(900, 60, 0); // a seek, not 900 ms of singing
    expect(jumped.score).toBe(0);
  });
});
