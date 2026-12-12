/** Lowest and highest pitch a singing voice reaches, in Hz. */
const VOICE_HZ = { min: 70, max: 1100 };
/** Quieter than this (RMS) is silence: a mic's noise floor, not singing. */
const MIN_RMS = 0.01;
/** YIN's threshold: lower finds fewer pitches, but surer ones. */
const YIN_THRESHOLD = 0.15;

/** MIDI note for a frequency, fractional: 440 Hz → 69. */
export const hzToMidi = (hz: number): number => 69 + 12 * Math.log2(hz / 440);

/**
 * The pitch sung in `samples`, in Hz, by YIN (de Cheveigné and Kawahara, 2002); `undefined`
 * when they are too quiet or hold no clear pitch (breath, consonants, noise).
 */
export function detectPitch(samples: Float32Array, sampleRate: number): number | undefined {
  let energy = 0;
  for (const s of samples) energy += s * s;
  if (Math.sqrt(energy / samples.length) < MIN_RMS) return undefined;

  const maxTau = Math.min(Math.floor(sampleRate / VOICE_HZ.min), samples.length >> 1);
  const minTau = Math.max(2, Math.floor(sampleRate / VOICE_HZ.max));
  const width = samples.length - maxTau;
  // Cumulative mean normalized difference: how unlike the signal is to itself `tau` samples on.
  const d = new Float32Array(maxTau + 1);
  let total = 0;
  for (let tau = 1; tau <= maxTau; tau++) {
    let sum = 0;
    for (let i = 0; i < width; i++) {
      const delta = samples[i]! - samples[i + tau]!;
      sum += delta * delta;
    }
    total += sum;
    d[tau] = total > 0 ? (sum * tau) / total : 1;
  }
  for (let tau = minTau; tau < maxTau; tau++) {
    if (d[tau]! >= YIN_THRESHOLD) continue;
    while (tau + 1 < maxTau && d[tau + 1]! < d[tau]!) tau++;
    // A parabola through the dip and its neighbours finds the period between samples.
    const [a, b, c] = [d[tau - 1]!, d[tau]!, d[tau + 1]!];
    const shift = a - 2 * b + c === 0 ? 0 : (a - c) / (2 * (a - 2 * b + c));
    return sampleRate / (tau + shift);
  }
  return undefined;
}

/** The microphone, listened to for the pitch being sung; nothing it hears is played back. */
export class Mic {
  readonly #stream: MediaStream;
  readonly #analyser: AnalyserNode;
  readonly #samples: Float32Array<ArrayBuffer>;
  readonly #sampleRate: number;

  private constructor(context: AudioContext, stream: MediaStream) {
    this.#stream = stream;
    this.#sampleRate = context.sampleRate;
    // 2048 samples (~43 ms at 48 kHz) hold a few periods of the lowest voice.
    this.#analyser = new AnalyserNode(context, { fftSize: 2048 });
    this.#samples = new Float32Array(this.#analyser.fftSize);
    // Some browsers only run nodes that reach the speakers: a silent gain gets it there.
    new MediaStreamAudioSourceNode(context, { mediaStream: stream })
      .connect(this.#analyser)
      .connect(new GainNode(context, { gain: 0 }))
      .connect(context.destination);
  }

  /**
   * Asks for the microphone. Echo cancellation stays on, so the song from the speakers counts as
   * little as the browser can manage; other processing is off, as it flattens a sung tone.
   */
  static async open(context: AudioContext): Promise<Mic> {
    if (!navigator.mediaDevices) {
      throw new Error('The mic needs a secure (HTTPS) connection on this device.');
    }
    const audio = { echoCancellation: true, noiseSuppression: false, autoGainControl: false };
    return new Mic(context, await navigator.mediaDevices.getUserMedia({ audio }));
  }

  /** The MIDI note being sung now, fractional; `undefined` when nothing pitched is heard. */
  midi(): number | undefined {
    this.#analyser.getFloatTimeDomainData(this.#samples);
    const hz = detectPitch(this.#samples, this.#sampleRate);
    return hz === undefined ? undefined : hzToMidi(hz);
  }

  /** Lets go of the microphone. */
  close(): void {
    for (const track of this.#stream.getTracks()) track.stop();
    this.#analyser.disconnect();
  }
}
