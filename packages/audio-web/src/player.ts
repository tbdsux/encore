// The package ships no types: this pulls ours into every program that imports the player.
// oxlint-disable-next-line typescript/triple-slash-reference
/// <reference path="./signalsmith-stretch.d.ts" />
import SignalsmithStretch, { type StretchNode } from 'signalsmith-stretch';

/** Song position `input` (seconds) at audio context time `output`, moving at `rate`. */
export type Anchor = { output: number; input: number; rate: number };

/** Song position in seconds at context time `now`. */
export const positionAt = (anchor: Anchor, now: number): number =>
  anchor.input + Math.max(0, now - anchor.output) * anchor.rate;

/**
 * Plays one song at a time through Signalsmith Stretch, so key and tempo change independently
 * (plan §5.1). Positions are original, unstretched song time: lyrics stay in sync at any tempo.
 * shortcut: decodes the whole file into memory (~50 MB for 4 min of stereo); stream it in
 * chunks with `addBuffers` if phones run short.
 */
export class Player {
  readonly #context: AudioContext;
  readonly #node: StretchNode;
  readonly #gain: GainNode;
  readonly #limiter: DynamicsCompressorNode;
  #anchor: Anchor = { output: 0, input: 0, rate: 0 };
  #duration = 0;
  #playing = false;
  #rate = 1;
  #semitones = 0;
  #endTimer: ReturnType<typeof setTimeout> | undefined;
  /** Called when playback reaches the end of the song. */
  onEnded: (() => void) | undefined;

  private constructor(context: AudioContext, node: StretchNode) {
    this.#context = context;
    this.#node = node;
    this.#gain = new GainNode(context);
    this.#limiter = new DynamicsCompressorNode(context);
    node.connect(this.#gain).connect(this.#limiter).connect(context.destination);
    this.setLoudness(undefined);
  }

  /**
   * Builds the engine. Create and `resume()` the context inside a click handler: browsers only
   * start audio after a user gesture.
   */
  static async create(context: AudioContext): Promise<Player> {
    return new Player(context, await SignalsmithStretch(context));
  }

  /** Fetches and decodes a whole song, replacing the current one; it waits paused at the start. */
  async load(url: string, signal?: AbortSignal): Promise<void> {
    this.pause();
    const response = await fetch(url, { signal });
    if (!response.ok) throw new Error(await problemDetail(response));
    const audio = await this.#context.decodeAudioData(await response.arrayBuffer());
    signal?.throwIfAborted();
    await this.#node.dropBuffers();
    // The node is stereo: a mono file plays on both channels. Copy it, never pass one array twice:
    // dropBuffers transfers old buffers back, and a duplicate in that transfer list throws in the
    // worklet, which then never answers.
    const left = audio.getChannelData(0);
    const right = audio.numberOfChannels > 1 ? audio.getChannelData(1) : left.slice();
    await this.#node.addBuffers([left, right]);
    this.#duration = audio.duration;
    this.#update(0);
  }

  get durationMs(): number {
    return this.#duration * 1000;
  }

  get playing(): boolean {
    return this.#playing;
  }

  /** Song position being heard now, in ms. */
  get positionMs(): number {
    // outputLatency: time from the context's clock to the speakers (Safari does not report it).
    const heard = this.#context.currentTime - (this.#context.outputLatency || 0);
    return Math.min(positionAt(this.#anchor, heard), this.#duration) * 1000;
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

  /** Playback speed, 0.75–1.25 in the UI; the key stays put. */
  setTempo(rate: number): void {
    this.#rate = rate;
    this.#update();
  }

  /** Key shift in semitones; the tempo stays put. */
  setKey(semitones: number): void {
    this.#semitones = semitones;
    this.#update();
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

  #now(): number {
    return Math.min(positionAt(this.#anchor, this.#context.currentTime), this.#duration);
  }

  #update(input = this.#now()): void {
    const output = this.#context.currentTime;
    const playing = this.#playing;
    this.#anchor = { output, input, rate: playing ? this.#rate : 0 };
    void this.#node.schedule({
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
