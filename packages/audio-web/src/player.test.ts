import { afterAll, describe, expect, spyOn, test } from 'bun:test';

import { Player, channelPairs, positionAt } from './player';

describe('positionAt', () => {
  const anchor = { output: 10, input: 30, rate: 1.25 };

  test('moves at the playback rate from the anchor', () => {
    expect(positionAt(anchor, 12)).toBe(32.5);
  });

  test('holds at the anchor before it and while paused', () => {
    expect(positionAt(anchor, 9)).toBe(30);
    expect(positionAt({ ...anchor, rate: 0 }, 100)).toBe(30);
  });
});

/** A decoded track whose channels hold their channel number at every sample. */
const track = (channels: number, length: number) => {
  const data = Array.from({ length: channels }, (_, c) => new Float32Array(length).fill(c));
  return { length, numberOfChannels: channels, getChannelData: (c: number) => data[c]! };
};

describe('channelPairs', () => {
  test('lays out each track as a left and right pair, in order', () => {
    const pairs = channelPairs([track(2, 4), track(2, 4)]);
    expect(pairs.map((channel) => Array.from(channel))).toEqual([
      [0, 0, 0, 0],
      [1, 1, 1, 1],
      [0, 0, 0, 0],
      [1, 1, 1, 1],
    ]);
  });

  test('plays a mono track on both sides from a copy', () => {
    const [left, right] = channelPairs([track(1, 3)]);
    expect(right).toEqual(left!);
    expect(right!.buffer).not.toBe(left!.buffer);
  });

  test('cuts every track to the shortest', () => {
    expect(channelPairs([track(2, 5), track(1, 3)]).map((channel) => channel.length)).toEqual([
      3, 3, 3, 3,
    ]);
  });
});

/** A fake audio node that records what it connects to, and from which output. */
class FakeNode {
  readonly edges: { to: unknown; output: number }[] = [];
  connect(to: unknown, output = 0) {
    this.edges.push({ to, output });
    return to;
  }
  disconnect() {
    this.edges.length = 0;
  }
}

const param = () => ({
  value: 1,
  setTargetAtTime(target: number) {
    this.value = target;
  },
});

class FakeGain extends FakeNode {
  readonly gain = param();
}

class FakeCompressor extends FakeNode {
  readonly threshold = param();
  readonly knee = param();
  readonly ratio = param();
  readonly attack = param();
  readonly release = param();
}

class FakeBuffer {
  readonly channels: Float32Array[];
  readonly length: number;
  readonly sampleRate: number;
  constructor({ numberOfChannels, length, sampleRate }: AudioBufferOptions) {
    this.channels = Array.from({ length: numberOfChannels ?? 1 }, () => new Float32Array(length));
    this.length = length;
    this.sampleRate = sampleRate;
  }
  get numberOfChannels() {
    return this.channels.length;
  }
  get duration() {
    return this.length / this.sampleRate;
  }
  getChannelData(c: number) {
    return this.channels[c]!;
  }
  copyToChannel(data: Float32Array, c: number) {
    this.channels[c]!.set(data);
  }
}

const sources: FakeSource[] = [];
class FakeSource extends FakeNode {
  readonly buffer: FakeBuffer;
  started: number[] = [];
  stopped = false;
  constructor(_: unknown, { buffer }: { buffer: FakeBuffer }) {
    super();
    this.buffer = buffer;
    sources.push(this);
  }
  start(when: number, offset: number) {
    this.started = [when, offset];
  }
  stop() {
    this.stopped = true;
  }
}

Object.assign(globalThis, {
  GainNode: FakeGain,
  ChannelMergerNode: FakeNode,
  ChannelSplitterNode: FakeNode,
  DynamicsCompressorNode: FakeCompressor,
  AudioBuffer: FakeBuffer,
  AudioBufferSourceNode: FakeSource,
});

/** Each stem URL decodes to a 2 s stereo track whose samples hold its number. */
const stemNumbers: Record<string, number> = { i: 1, b: 2, l: 3 };
const fetchSpy = spyOn(globalThis, 'fetch').mockImplementation(((url) =>
  Promise.resolve(new Response(String(url)))) as typeof fetch);
afterAll(() => fetchSpy.mockRestore());

/** An insecure page's context: it has no `audioWorklet`. */
const clock = {
  currentTime: 0,
  outputLatency: 0,
  sampleRate: 10,
  destination: new FakeNode(),
  decodeAudioData(data: ArrayBuffer) {
    const decoded = new FakeBuffer({ numberOfChannels: 2, length: 20, sampleRate: 10 });
    const n = stemNumbers[new TextDecoder().decode(data)]!;
    decoded.channels.forEach((channel) => channel.fill(n));
    return Promise.resolve(decoded);
  },
};

describe('Player without AudioWorklet', () => {
  test('plays stems from one buffer at their gains, with key and tempo off', async () => {
    const player = await Player.create(clock as unknown as AudioContext);
    expect(player.canShift).toBe(false);
    await player.loadStems({ instrumental: 'i', backing: 'b', lead: 'l' });
    player.setStemGain('lead', 0.25);
    player.setTempo(1.25);
    player.play();

    const source = sources.at(-1)!;
    expect(source.started).toEqual([0, 0]);
    expect(source.buffer.channels.map((channel) => channel[0])).toEqual([1, 1, 2, 2, 3, 3]);
    const splitter = source.edges[0]!.to as FakeNode;
    const levels = splitter.edges.map(({ to, output }) => [output, (to as FakeGain).gain.value]);
    expect(levels).toEqual([
      [0, 1],
      [1, 1],
      [2, 1],
      [3, 1],
      [4, 0.25],
      [5, 0.25],
    ]);

    clock.currentTime = 1;
    expect(player.positionMs).toBe(1000); // still at the song's own speed
    player.seek(1500);
    expect(source.stopped).toBe(true);
    expect(sources.at(-1)!.started).toEqual([1, 1.5]);
    player.pause();
    expect(sources.at(-1)!.stopped).toBe(true);
  });

  test('the audio delay holds the position back, on top of the output latency', async () => {
    const player = await Player.create(clock as unknown as AudioContext);
    await player.load('i');
    clock.currentTime = 10;
    player.play();
    clock.currentTime = 11.5;
    clock.outputLatency = 0.1;
    try {
      expect(player.positionMs).toBeCloseTo(1400);
      player.audioDelayMs = 300;
      expect(player.positionMs).toBeCloseTo(1100);
      // A delay longer than the song has played holds it at the start.
      player.audioDelayMs = 2000;
      expect(player.positionMs).toBe(0);
    } finally {
      clock.outputLatency = 0;
      player.pause();
    }
  });

  test('a pause or resume reaches the position once the delayed sound does', async () => {
    const player = await Player.create(clock as unknown as AudioContext);
    await player.load('i');
    player.audioDelayMs = 500;
    clock.currentTime = 10;
    player.play();
    try {
      clock.currentTime = 11;
      expect(player.positionMs).toBeCloseTo(500);
      // The speakers play out the half second before the pause, as they do before a key or
      // tempo change: the position runs on, not jumping ahead to where the pause came.
      player.pause();
      expect([player.positionMs, player.moving]).toEqual([500, true]);
      clock.currentTime = 11.3;
      expect(player.positionMs).toBeCloseTo(800);
      clock.currentTime = 11.6;
      expect([player.positionMs, player.moving]).toEqual([1000, false]);
      // A resume starts moving once its sound arrives; a video waits for it, not for play().
      clock.currentTime = 12;
      player.play();
      expect([player.positionMs, player.moving]).toEqual([1000, false]);
      clock.currentTime = 12.6;
      expect(player.positionMs).toBeCloseTo(1100);
      expect(player.moving).toBe(true);
    } finally {
      player.pause();
    }
  });
});
