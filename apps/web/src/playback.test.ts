import { describe, expect, mock, test } from 'bun:test';

import type { Lyrics } from '@encore/protocol';

import { lyrics } from './mock';
import { lineProgress, syncVideo, tempoRange, timedLines, visibleLines } from './playback';

const [first] = lyrics.lines;

describe('lineProgress', () => {
  test('is 0 before the line and 1 after it', () => {
    expect(lineProgress(first!, 0)).toBe(0);
    expect(lineProgress(first!, 4000)).toBe(1);
  });

  test('fills word by word, by characters', () => {
    // "Light " (6 of 24 characters) is sung by 1400 ms, then half of "the " (2 more).
    expect(lineProgress(first!, 1400)).toBeCloseTo(6 / 24);
    expect(lineProgress(first!, 1500)).toBeCloseTo(8 / 24);
  });

  test('sweeps evenly through a line-timed line', () => {
    const line = {
      id: 'x',
      singer: 'A' as const,
      lane: 0 as const,
      text: 'la la',
      startMs: 0,
      endMs: 1000,
    };
    expect(lineProgress(line, 250)).toBe(0.25);
  });
});

/** Visible line ids at `ms`, `*` marking the ones being sung. */
const ids = (ms: number) =>
  visibleLines(lyrics.lines, ms).map(({ line, active }) => `${line.id}${active ? '*' : ''}`);

describe('visibleLines', () => {
  test('shows the line being sung and the next one', () => {
    expect(ids(0)).toEqual(['l1']);
    expect(ids(2000)).toEqual(['l1*', 'l2']);
  });

  test('keeps overlapping duet lines in lane order', () => {
    expect(ids(3600)).toEqual(['l1*', 'l2*', 'l3']);
  });

  test('previews the next line through an interlude', () => {
    expect(ids(10_000)).toEqual(['l3']);
  });
});

test('tempoRange matches the protocol Tempo schema', async () => {
  const asyncapi = new URL('../asyncapi.yaml', import.meta.resolve('@encore/protocol'));
  const spec = Bun.YAML.parse(await Bun.file(asyncapi).text()) as {
    components: { schemas: { Tempo: { minimum: number; maximum: number } } };
  };
  const { minimum, maximum } = spec.components.schemas.Tempo;
  expect(tempoRange).toEqual({ min: minimum, max: maximum });
});

describe('timedLines', () => {
  test('spreads unsynced lines over the song by their length', () => {
    const plain: Lyrics = {
      formatVersion: 1,
      timingGranularity: 'plain',
      lines: [
        { id: 'l1', singer: 'A', lane: 0, text: 'abc' },
        { id: 'l2', singer: 'A', lane: 0, text: 'a' },
      ],
    };
    expect(timedLines(plain, 4000).map((l) => [l.startMs, l.endMs])).toEqual([
      [0, 3000],
      [3000, 4000],
    ]);
  });

  test('leaves synced lines alone', () => {
    expect(timedLines(lyrics, 60_000)).toBe(lyrics.lines);
  });
});

const fakeVideo = () => ({
  currentTime: 10,
  paused: true,
  playbackRate: 1,
  play: mock(() => Promise.resolve()),
  pause: mock(() => {}),
});

describe('syncVideo', () => {
  test('plays at the tempo and leaves a small drift alone', () => {
    const v = fakeVideo();
    syncVideo(v, 10_100, true, 0.9);
    expect(v.play).toHaveBeenCalled();
    expect(v.playbackRate).toBe(0.9);
    expect(v.currentTime).toBe(10);
  });

  test('jumps back to the song and pauses with it', () => {
    const v = { ...fakeVideo(), paused: false };
    syncVideo(v, 42_000, false, 1);
    expect(v.pause).toHaveBeenCalled();
    expect(v.currentTime).toBe(42);
  });
});
