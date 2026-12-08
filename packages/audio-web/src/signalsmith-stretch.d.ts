// Types for the untyped signalsmith-stretch package (its README documents this API).
declare module 'signalsmith-stretch' {
  /** A playback change at audio context time `output`; omitted fields keep their value. */
  export type StretchChange = {
    output?: number;
    active?: boolean;
    /** Seconds into the loaded buffers. */
    input?: number;
    rate?: number;
    semitones?: number;
    tonalityHz?: number;
    formantSemitones?: number;
    formantCompensation?: boolean;
    formantBaseHz?: number;
    loopStart?: number;
    loopEnd?: number;
  };

  export interface StretchNode extends AudioWorkletNode {
    /** Seconds into the buffers being played, updated from the worklet. */
    inputTime: number;
    schedule(change: StretchChange): Promise<unknown>;
    start(when?: number): Promise<unknown>;
    stop(when?: number): Promise<unknown>;
    /** Appends one equal-length array per channel; resolves to the new end in seconds. */
    addBuffers(channels: Float32Array[]): Promise<number>;
    dropBuffers(toSeconds?: number): Promise<{ start: number; end: number }>;
    latency(): Promise<number>;
    setUpdateInterval(seconds: number, callback?: (inputTime: number) => void): Promise<unknown>;
  }

  export default function SignalsmithStretch(
    context: BaseAudioContext,
    options?: AudioWorkletNodeOptions,
  ): Promise<StretchNode>;
}
