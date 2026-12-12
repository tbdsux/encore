import { describe, expect, test } from 'bun:test';

import { detectPitch, hzToMidi } from './mic';

const RATE = 48_000;

/** 2048 samples of a tone at `hz`, with a second harmonic like a voice has. */
const tone = (hz: number, amplitude = 0.3) =>
  Float32Array.from({ length: 2048 }, (_, i) => {
    const t = (2 * Math.PI * hz * i) / RATE;
    return amplitude * (Math.sin(t) + 0.5 * Math.sin(2 * t));
  });

describe('detectPitch', () => {
  test.each([82.41, 220, 440, 880])('finds %p Hz within a few cents', (hz) => {
    expect(hzToMidi(detectPitch(tone(hz), RATE)!)).toBeCloseTo(hzToMidi(hz), 1);
  });

  test('hears nothing in silence or a whisper', () => {
    expect(detectPitch(new Float32Array(2048), RATE)).toBeUndefined();
    expect(detectPitch(tone(220, 0.002), RATE)).toBeUndefined();
  });

  test('finds no pitch in noise', () => {
    let seed = 1;
    const noise = Float32Array.from({ length: 2048 }, () => {
      seed = (seed * 16807) % 2147483647; // fixed pseudo-random sequence
      return seed / 2147483647 - 0.5;
    });
    expect(detectPitch(noise, RATE)).toBeUndefined();
  });
});

test('hzToMidi', () => {
  expect(hzToMidi(440)).toBe(69);
  expect(hzToMidi(261.63)).toBeCloseTo(60, 2);
});
