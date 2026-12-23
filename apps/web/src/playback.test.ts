import { describe, expect, mock, spyOn, test } from 'bun:test';

import type { Lyrics, Manifest } from '@encore/protocol';
import lyricsFixture from '@encore/protocol/fixtures/lyrics.json';
import { renderHook } from '@testing-library/react';

import { library } from './mock';
import {
  audioSource,
  countdownDots,
  lineProgress,
  loadSource,
  setAudioDelay,
  shownSinger,
  storedAudioDelay,
  syncVideo,
  tempoRange,
  timedLines,
  usePlayback,
  useSongKeys,
  visibleLines,
} from './playback';
import type { QueueItem } from './room';

const lyrics = lyricsFixture as Lyrics;
const nowPlaying = library[0]!;

/** A request for a library song. */
const queued = (song: Manifest): QueueItem => ({
  id: 'q1',
  guestId: 'g1',
  singerName: 'Host',
  songId: song.id,
  title: song.title,
  keyShift: 0,
  vocalPreset: 'full_backing',
});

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

/** A line sung by `singer`. */
const sungBy = (singer: 'A' | 'B' | 'both' | 'backing') => ({
  id: singer,
  singer,
  lane: 0 as const,
  text: '',
});

describe('shownSinger', () => {
  test('marks no singer in a solo song, all tagged "A", but keeps backing lines', () => {
    const solo = [sungBy('A'), sungBy('backing')];
    expect(shownSinger(solo[0]!, solo)).toBeUndefined();
    expect(shownSinger(solo[1]!, solo)).toBe('backing');
  });

  test('marks every singer once a second singer or both sing', () => {
    for (const other of ['B', 'both'] as const) {
      const duet = [sungBy('A'), sungBy(other)];
      expect(shownSinger(duet[0]!, duet)).toBe('A');
      expect(shownSinger(duet[1]!, duet)).toBe(other);
    }
  });
});

describe('countdownDots', () => {
  // The fixture's lines end at 6500 ms and start again at 14000 ms: a 7.5 s break.
  test('counts down the last three seconds of a long break', () => {
    expect(countdownDots(lyrics.lines, 10_900)).toBe(0);
    expect(countdownDots(lyrics.lines, 11_000)).toBe(3);
    expect(countdownDots(lyrics.lines, 12_500)).toBe(2);
    expect(countdownDots(lyrics.lines, 13_999)).toBe(1);
    expect(countdownDots(lyrics.lines, 14_000)).toBe(0);
  });

  test('stays dark through short breaks and the song’s short intro', () => {
    expect(countdownDots(lyrics.lines, 500)).toBe(0); // the first line starts at 1 s
    expect(countdownDots(lyrics.lines, 3000)).toBe(0); // still singing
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

/** The fixture song, split into stems or not. */
const split = (hasThreeStems: boolean, hasTwoStems: boolean) => ({
  ...nowPlaying,
  capabilities: { ...nowPlaying.capabilities, hasThreeStems, hasTwoStems },
});
/** The fixture song's stream URL for an asset. */
const stream = (role: string) =>
  `/api/v1/songs/${encodeURIComponent(nowPlaying.id)}/stream/${role}`;

describe('audioSource', () => {
  test('plays a library song split into three stems from them', () => {
    const song = split(true, false);
    expect(audioSource(queued(song), song)).toEqual({
      instrumental: stream('instrumental'),
      backing: stream('backing'),
      lead: stream('lead'),
      base: stream('base'),
    });
  });

  test('leaves the backing vocals out of a two-stem song', () => {
    const song = split(false, true);
    expect(audioSource(queued(song), song)).toEqual({
      instrumental: stream('instrumental'),
      lead: stream('lead'),
      base: stream('base'),
    });
  });

  test('plays one track for unsplit and unloaded songs', () => {
    const song = split(false, false);
    expect(audioSource(queued(song), song)).toBe(stream('base'));
    expect(audioSource(queued(song), undefined)).toBe(stream('base'));
  });
});

/** A player whose stems never load. */
const fakePlayer = () => ({
  load: mock((_url: string, _signal?: AbortSignal) => Promise.resolve()),
  loadStems: mock(() => Promise.reject(new Error('404 Not Found'))),
});

describe('loadSource', () => {
  const urls = { instrumental: 'i', lead: 'l', base: 'b' };

  test('plays the base audio when the stems fail to load', async () => {
    const player = fakePlayer();
    const warn = spyOn(console, 'warn').mockImplementation(() => {});
    const { signal } = new AbortController();
    await loadSource(player, urls, signal);
    expect(player.load).toHaveBeenCalledWith('b', signal);
    expect(warn).toHaveBeenCalledTimes(1);
    warn.mockRestore();
  });

  test('stops there when the load was aborted', async () => {
    const player = fakePlayer();
    const abort = new AbortController();
    abort.abort();
    await expect(loadSource(player, urls, abort.signal)).rejects.toThrow('404 Not Found');
    expect(player.load).not.toHaveBeenCalled();
  });
});

/** Whether key and tempo show as working before any song loads. */
const canShiftUnloaded = () =>
  renderHook(() => usePlayback(undefined, () => {}, { instrumental: 1, backing: 1, lead: 1 }))
    .result.current.canShift;

/** Presses a key on an element; false when something handled it. */
const press = (key: string, on: Element = document.body, init: KeyboardEventInit = {}) =>
  on.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init }));

test('Space plays and pauses and the arrows skip 10 s, unless a control wants the key', () => {
  const player = { positionMs: 30_000, seek: mock((_ms: number) => {}) };
  const toggle = mock(() => {});
  const { unmount } = renderHook(() => useSongKeys(player, toggle));
  document.body.innerHTML =
    '<input /><button>Add</button><div role="dialog"><p tabindex="0">Sheet</p></div>';
  const [field, button, sheet] = ['input', 'button', 'p'].map((s) => document.querySelector(s)!);

  expect(press(' ')).toBe(false); // handled: the page doesn't scroll
  press(' ', document.body, { repeat: true }); // held down
  press('ArrowLeft');
  press('ArrowRight', button);
  expect(toggle).toHaveBeenCalledTimes(1);
  expect(player.seek.mock.calls).toEqual([[20_000], [40_000]]);

  for (const on of [field!, sheet!]) for (const key of [' ', 'ArrowLeft']) press(key, on);
  press(' ', button); // presses the button
  press('ArrowLeft', document.body, { metaKey: true }); // the browser's Back
  unmount();
  press(' ');
  expect(toggle).toHaveBeenCalledTimes(1);
  expect(player.seek).toHaveBeenCalledTimes(2);
  document.body.innerHTML = '';
});

test('key and tempo are off before a song loads on an insecure page, so they never flicker on', () => {
  expect(canShiftUnloaded()).toBe(true); // no secure-context flag: not a browser
  Object.defineProperty(globalThis, 'isSecureContext', { value: false, configurable: true });
  try {
    expect(canShiftUnloaded()).toBe(false); // plain HTTP: the player has no worklet for them
  } finally {
    delete (globalThis as { isSecureContext?: boolean }).isSecureContext;
  }
});

test('the audio delay is 0 until set on this device, and stays within its range', async () => {
  expect(storedAudioDelay()).toBe(0);
  await setAudioDelay(250);
  expect(storedAudioDelay()).toBe(250);
  for (const [stored, ms] of [
    ['soon', 0],
    ['-40', 0],
    ['99999', 3000],
  ] as const) {
    localStorage.setItem('encore:audio-delay-ms', stored);
    expect(storedAudioDelay()).toBe(ms);
  }
});
