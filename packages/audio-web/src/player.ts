// The package ships no types: this pulls ours into every program that imports the player.
// oxlint-disable-next-line typescript/triple-slash-reference
/// <reference path="./signalsmith-stretch.d.ts" />
import SignalsmithStretch, { type StretchChange } from 'signalsmith-stretch';

/** Song position `input` (seconds) at audio context time `output`, moving at `rate`. */
export type Anchor = { output: number; input: number; rate: number };

/** Song position in seconds at context time `now`. */
export const positionAt = (anchor: Anchor, now: number): number =>
  anchor.input + Math.max(0, now - anchor.output) * anchor.rate;

/** A part of a split song (manifest `assets`), with its own level in the mixer. */
export type Stem = 'instrumental' | 'backing' | 'lead';

/** Stream URLs of a split song's stems; two-stem songs have no backing vocals. */
export type StemUrls = { instrumental: string; lead: string; backing?: string };

/** Stems in the order of their channel pairs in the stretch node. */
const STEMS: Stem[] = ['instrumental', 'backing', 'lead'];

/** The part of a decoded `AudioBuffer` that `channelPairs` reads. */
type Decoded = Pick<AudioBuffer, 'length' | 'numberOfChannels' | 'getChannelData'>;

/**
 * Each track's left and right channels in turn, all cut to the shortest track: the stretch node
 * takes equal-length arrays. A mono track plays on both sides from a copy, never one array twice:
 * dropBuffers transfers old buffers back, and a duplicate in that transfer list throws in the
 * worklet, which then never answers.
 */
export function channelPairs(tracks: Decoded[]): Float32Array[] {
  const length = Math.min(...tracks.map((track) => track.length));
  return tracks.flatMap((track) => {
    const left = track.getChannelData(0).subarray(0, length);
    const right =
      track.numberOfChannels > 1 ? track.getChannelData(1).subarray(0, length) : left.slice();
    return [left, right];
  });
}

/** What a lane plays its channels from: a stretch node, or a `BufferSource`. */
type Source = {
  schedule(change: StretchChange): unknown;
  addBuffers(channels: Float32Array[]): Promise<unknown>;
  dropBuffers(): Promise<unknown>;
  connect(destination: AudioNode): unknown;
  disconnect(): void;
};

/** A source whose channels each go through a gain into the stereo mix. */
type Lane = { node: Source; splitter: ChannelSplitterNode; gains: GainNode[] };

/** A Signalsmith Stretch node; its channel count is fixed when it is built. */
const stretch = (context: BaseAudioContext, channels: number) =>
  SignalsmithStretch(context, {
    numberOfInputs: 1,
    numberOfOutputs: 1,
    outputChannelCount: [channels],
  });

/**
 * Plays a lane's channels from an AudioBufferSourceNode, for pages without AudioWorklet (plain
 * HTTP on a LAN address is not a secure context): same position and levels, no key or tempo.
 */
class BufferSource {
  readonly #context: BaseAudioContext;
  #buffer: AudioBuffer | undefined;
  #destination: AudioNode | undefined;
  #playing: AudioBufferSourceNode | undefined;

  constructor(context: BaseAudioContext) {
    this.#context = context;
  }

  addBuffers(channels: Float32Array<ArrayBuffer>[]): Promise<number> {
    const buffer = new AudioBuffer({
      numberOfChannels: channels.length,
      length: channels[0]!.length,
      sampleRate: this.#context.sampleRate,
    });
    channels.forEach((data, c) => buffer.copyToChannel(data, c));
    this.#buffer = buffer;
    return Promise.resolve(buffer.duration);
  }

  dropBuffers(): Promise<void> {
    this.#stop();
    this.#buffer = undefined;
    return Promise.resolve();
  }

  connect(destination: AudioNode): void {
    this.#destination = destination;
  }

  disconnect(): void {
    this.#stop();
    this.#destination = undefined;
  }

  /** Plays from `input` seconds at context time `output`, or stops; a source node plays once. */
  schedule({ output, input, active }: StretchChange): void {
    this.#stop();
    if (!active || !this.#buffer || !this.#destination) return;
    this.#playing = new AudioBufferSourceNode(this.#context, { buffer: this.#buffer });
    this.#playing.connect(this.#destination);
    this.#playing.start(output, input);
  }

  #stop(): void {
    this.#playing?.stop();
    this.#playing?.disconnect();
    this.#playing = undefined;
  }
}

/** A lane's source for `channels` channels: a stretch node when it can shift, else a buffer. */
const source = (context: BaseAudioContext, channels: number, canShift: boolean): Promise<Source> =>
  canShift ? stretch(context, channels) : Promise.resolve(new BufferSource(context));

/**
 * Plays one song at a time through Signalsmith Stretch, so key and tempo change independently
 * (plan §5.1). Positions are original, unstretched song time: lyrics stay in sync at any tempo.
 * A split song's stems are channel pairs of one stretch node, so they stay sample-aligned at any
 * key and tempo, and each pair has its own gain (`setStemGain`).
 * shortcut: decodes whole files into memory (~85 MB for 4 min of stereo, three stems 3× that, so
 * stem songs skip their baseAudio: the stems add back up to the mix); stream them in chunks with
 * `addBuffers` if phones run short.
 */
export class Player {
  /**
   * Whether `setKey` and `setTempo` work. They need AudioWorklet, which only secure contexts
   * (HTTPS, localhost) have; without it the player plays plain buffers at the song's own speed.
   */
  readonly canShift: boolean;
  readonly #context: AudioContext;
  /** Sources by channel count, built on first use: 2 for one track, 2 per stem. */
  readonly #lanes = new Map<number, Promise<Lane>>();
  #lane: Lane;
  readonly #mix: ChannelMergerNode;
  readonly #gain: GainNode;
  readonly #limiter: DynamicsCompressorNode;
  /** The loaded song's stems in channel-pair order; empty for a one-track song. */
  #stems: Stem[] = [];
  /** Stem levels; they carry over to the next song, so a lead vocal turned down stays down. */
  readonly #stemGains: Record<Stem, number> = { instrumental: 1, backing: 1, lead: 1 };
  /**
   * The latest anchors, oldest first: the speakers play what was scheduled `outputLatency` and
   * `audioDelayMs` ago, maybe on an anchor a key, tempo, pause or seek has replaced since.
   */
  #anchors: Anchor[] = [{ output: 0, input: 0, rate: 0 }];
  #duration = 0;
  #playing = false;
  #rate = 1;
  #semitones = 0;
  #endTimer: ReturnType<typeof setTimeout> | undefined;
  /** Called when playback reaches the end of the song. */
  onEnded: (() => void) | undefined;
  /**
   * How much later than the context reports the sound reaches the room, in ms: Bluetooth and
   * AirPlay speakers buffer far more than `outputLatency` admits. A per-device setting.
   */
  audioDelayMs = 0;

  private constructor(context: AudioContext, canShift: boolean, node: Source) {
    this.canShift = canShift;
    this.#context = context;
    this.#mix = new ChannelMergerNode(context, { numberOfInputs: 2 });
    this.#gain = new GainNode(context);
    this.#limiter = new DynamicsCompressorNode(context);
    this.#mix.connect(this.#gain).connect(this.#limiter).connect(context.destination);
    this.#lane = this.#route(node, 2);
    node.connect(this.#lane.splitter);
    this.#lanes.set(2, Promise.resolve(this.#lane));
    this.setLoudness(undefined);
  }

  /**
   * Builds the engine. Create and `resume()` the context inside a click handler: browsers only
   * start audio after a user gesture.
   */
  static async create(context: AudioContext): Promise<Player> {
    // The attribute is missing outside secure contexts, whatever the types say.
    const canShift = Boolean(context.audioWorklet);
    return new Player(context, canShift, await source(context, 2, canShift));
  }

  /** Fetches and decodes a whole song, replacing the current one; it waits paused at the start. */
  load(url: string, signal?: AbortSignal): Promise<void> {
    return this.#load([url], [], signal);
  }

  /** Like `load`, for a split song: its stems play together at their `setStemGain` levels. */
  loadStems(urls: StemUrls, signal?: AbortSignal): Promise<void> {
    const stems = STEMS.filter((stem) => urls[stem] !== undefined);
    return this.#load(
      stems.map((stem) => urls[stem]!),
      stems,
      signal,
    );
  }

  get durationMs(): number {
    return this.#duration * 1000;
  }

  get playing(): boolean {
    return this.#playing;
  }

  /** The loaded song's stems and their levels; empty for a one-track song. */
  get stems(): Partial<Record<Stem, number>> {
    return Object.fromEntries(this.#stems.map((stem) => [stem, this.#stemGains[stem]]));
  }

  /** Song position being heard now, in ms. */
  get positionMs(): number {
    const heard = this.#heard();
    return Math.min(positionAt(this.#heardAnchor(heard), heard), this.#duration) * 1000;
  }

  /**
   * Whether the song heard now moves: it plays, and what the speakers play is past the start or
   * resume (a pause or seek still plays out for the delay). What follows the sound, such as a
   * video, should move only then.
   */
  get moving(): boolean {
    return this.#heardAnchor(this.#heard()).rate > 0;
  }

  play(): void {
    if (!this.#duration) return;
    const at = this.#now();
    this.#playing = true;
    this.#update(at >= this.#duration ? 0 : at);
  }

  pause(): void {
    this.#playing = false;
    this.#update();
  }

  seek(ms: number): void {
    this.#update(Math.min(Math.max(0, ms / 1000), this.#duration));
  }

  /** Playback speed, 0.75–1.25 in the UI; the key stays put. Does nothing without `canShift`. */
  setTempo(rate: number): void {
    if (!this.canShift) return;
    this.#rate = rate;
    this.#update();
  }

  /** Key shift in semitones; the tempo stays put. Does nothing without `canShift`. */
  setKey(semitones: number): void {
    if (!this.canShift) return;
    this.#semitones = semitones;
    this.#update();
  }

  /** A stem's level, linear 0–1; it holds for later stem songs too. */
  setStemGain(stem: Stem, gain: number): void {
    this.#stemGains[stem] = gain;
    this.#applyStemGains();
  }

  /**
   * Levels the song to the party loudness (plan §3.4): `gainDb` is its manifest's `lufsGainDb`,
   * behind a limiter that keeps the boost from clipping. Songs of unknown loudness (online
   * streams) play through a gentle compressor instead, which tames the loud masters most are.
   */
  setLoudness(gainDb: number | undefined): void {
    const known = gainDb !== undefined;
    this.#gain.gain.value = 10 ** ((gainDb ?? 0) / 20); // dbToGain; index.ts imports this file
    const limiter = this.#limiter;
    limiter.threshold.value = known ? -1 : -18;
    limiter.knee.value = known ? 0 : 12;
    limiter.ratio.value = known ? 20 : 3;
    limiter.attack.value = known ? 0.002 : 0.01;
    limiter.release.value = 0.25;
  }

  async #load(urls: string[], stems: Stem[], signal?: AbortSignal): Promise<void> {
    this.pause();
    const tracks = await Promise.all(urls.map((url) => this.#decode(url, signal)));
    const lane = await this.#laneFor(tracks.length * 2);
    signal?.throwIfAborted();
    const previous = this.#lane;
    await previous.node.dropBuffers();
    if (lane !== previous) {
      // An idle node leaves the graph, so the browser can stop processing it.
      previous.node.disconnect();
      lane.node.connect(lane.splitter);
      this.#lane = lane;
    }
    this.#stems = stems;
    this.#applyStemGains();
    await lane.node.addBuffers(channelPairs(tracks));
    this.#duration = Math.min(...tracks.map((track) => track.duration));
    this.#anchors = []; // the last song's: none of it plays on
    this.#update(0);
  }

  async #decode(url: string, signal?: AbortSignal): Promise<AudioBuffer> {
    const response = await fetch(url, { signal });
    if (!response.ok) throw new Error(await problemDetail(response));
    return this.#context.decodeAudioData(await response.arrayBuffer());
  }

  #laneFor(channels: number): Promise<Lane> {
    let lane = this.#lanes.get(channels);
    if (!lane) {
      lane = source(this.#context, channels, this.canShift).then((node) =>
        this.#route(node, channels),
      );
      this.#lanes.set(channels, lane);
    }
    return lane;
  }

  /** Splits a node's channels into gains feeding the mix: even channels left, odd right. */
  #route(node: Source, channels: number): Lane {
    const splitter = new ChannelSplitterNode(this.#context, { numberOfOutputs: channels });
    const gains = Array.from({ length: channels }, (_, c) => {
      const gain = new GainNode(this.#context);
      splitter.connect(gain, c).connect(this.#mix, 0, c % 2);
      return gain;
    });
    return { node, splitter, gains };
  }

  #applyStemGains(): void {
    const now = this.#context.currentTime;
    this.#lane.gains.forEach((gain, c) => {
      const stem = this.#stems[Math.floor(c / 2)];
      // A short glide: a jump in level clicks.
      gain.gain.setTargetAtTime(stem ? this.#stemGains[stem] : 1, now, 0.01);
    });
  }

  #now(): number {
    return Math.min(positionAt(this.#anchors.at(-1)!, this.#context.currentTime), this.#duration);
  }

  /** The context time whose sound the speakers play now. */
  #heard(): number {
    // outputLatency: time from the context's clock to the speakers (Safari does not report it).
    return (
      this.#context.currentTime - (this.#context.outputLatency || 0) - this.audioDelayMs / 1000
    );
  }

  /** The anchor the sound scheduled at context time `heard` followed. */
  #heardAnchor(heard: number): Anchor {
    return this.#anchors.findLast((anchor) => anchor.output <= heard) ?? this.#anchors[0]!;
  }

  #update(input = this.#now()): void {
    const output = this.#context.currentTime;
    const playing = this.#playing;
    // Older anchors go once the speakers play past them.
    const heard = this.#anchors.indexOf(this.#heardAnchor(this.#heard()));
    this.#anchors = [
      ...this.#anchors.slice(heard),
      { output, input, rate: playing ? this.#rate : 0 },
    ];
    void this.#lane.node.schedule({
      output,
      input,
      active: playing,
      rate: this.#rate,
      semitones: this.#semitones,
    });
    clearTimeout(this.#endTimer);
    if (playing) {
      // A timer, not the animation frame, so a song still ends in a background tab.
      this.#endTimer = setTimeout(
        () => {
          this.pause();
          this.onEnded?.();
        },
        ((this.#duration - input) / this.#rate) * 1000,
      );
    }
  }
}

/** The RFC 9457 `detail` of a failed API response, or its status line. */
async function problemDetail(response: Response): Promise<string> {
  const body: unknown = await response.json().catch(() => null);
  const detail = body && typeof body === 'object' && 'detail' in body ? body.detail : null;
  return typeof detail === 'string' ? detail : `${response.status} ${response.statusText}`;
}
