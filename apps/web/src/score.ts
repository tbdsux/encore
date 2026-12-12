import { Mic, type Player } from '@encore/audio-web';
import type { Note, Pitch } from '@encore/protocol';
import { useEffect, useMemo, useState } from 'react';

import { unlockAudio } from './playback';

/** Points for a song sung on pitch from start to end. */
export const MAX_SCORE = 10_000;
/** How far from a note, in semitones, a sung pitch still hits it. */
const TOLERANCE = 1;
/** A longer step between two samples is a seek or a stall, not singing. */
const MAX_STEP_MS = 250;

const weight = (note: Note) => (note.isGoldenNote ? 2 : 1);

/**
 * Tallies how long the singer holds each note on pitch; golden notes count double. The octave
 * does not count: a voice sings the melody wherever it sits. A note sung twice (after a seek
 * back) counts once.
 * shortcut: one mic scores every note, so one singer on a duet can't reach the top score; score
 * each singer apart once there are two mics.
 */
export class Scorer {
  readonly #notes: Note[];
  readonly #held: number[];
  readonly #total: number;
  #last: number | undefined;

  constructor(pitch: Pitch) {
    this.#notes = pitch.notes;
    this.#held = pitch.notes.map(() => 0);
    this.#total = pitch.notes.reduce((sum, n) => sum + weight(n) * (n.endMs - n.startMs), 0);
  }

  /** Records `midi` (undefined: nothing sung) heard at song position `ms`, the key moved by `key`. */
  sample(ms: number, midi: number | undefined, key: number): void {
    const step = this.#last === undefined ? 0 : ms - this.#last;
    this.#last = ms;
    if (midi === undefined || step <= 0 || step > MAX_STEP_MS) return;
    const at = ms - step / 2; // the step goes to the note sung through most of it
    this.#notes.forEach((note, i) => {
      if (at < note.startMs || at >= note.endMs) return;
      // Distance to the note in the nearest octave, -6 to 6 semitones.
      const off = ((((midi - note.midiNote - key) % 12) + 18) % 12) - 6;
      if (Math.abs(off) <= TOLERANCE) {
        this.#held[i] = Math.min(note.endMs - note.startMs, this.#held[i]! + step);
      }
    });
  }

  /** Points so far, 0 to `MAX_SCORE`. */
  get score(): number {
    const held = this.#notes.reduce((sum, note, i) => sum + weight(note) * this.#held[i]!, 0);
    return this.#total > 0 ? Math.round((MAX_SCORE * held) / this.#total) : 0;
  }
}

const SCORE_KEY = 'encore:score';

/** Whether to score singing, remembered on this device; off until chosen, as it takes the mic. */
export function useScoring(): [boolean, (on: boolean) => void] {
  const [on, setOn] = useState(() => {
    try {
      return localStorage.getItem(SCORE_KEY) === 'on';
    } catch {
      return false; // storage blocked
    }
  });
  const choose = (next: boolean) => {
    try {
      localStorage.setItem(SCORE_KEY, next ? 'on' : 'off');
    } catch {
      // storage blocked: holds until the page reloads
    }
    setOn(next);
  };
  return [on, choose];
}

function micProblem(cause: unknown): string {
  const name = cause instanceof DOMException ? cause.name : '';
  if (name === 'NotAllowedError') return 'Allow the mic for this page to score your singing.';
  if (name === 'NotFoundError') return 'No mic found: plug one in to score your singing.';
  return cause instanceof Error ? cause.message : String(cause);
}

export type Score = {
  /** Points so far while the mic listens, else `undefined`. */
  points: () => number | undefined;
  /** Why the mic could not listen. */
  error: string | undefined;
};

/**
 * While `on` and the song has notes (`pitch`), listens to the mic and scores what is sung against
 * the notes heard now: `offsetMs` is the lyric nudge (notes move with the lyrics), `keyShift` the
 * key the song plays in.
 */
export function useScore(
  player: Player | undefined,
  pitch: Pitch | null | undefined,
  on: boolean,
  keyShift: number,
  offsetMs: number,
): Score {
  const scorer = useMemo(() => (pitch ? new Scorer(pitch) : undefined), [pitch]);
  const [mic, setMic] = useState<Mic>();
  const [error, setError] = useState<string>();
  const listen = on && scorer !== undefined;

  useEffect(() => {
    if (!listen) return;
    let open: Mic | undefined;
    let done = false;
    void (async () => {
      try {
        const m = await Mic.open(unlockAudio());
        if (done) return m.close();
        open = m;
        setMic(m);
        setError(undefined);
      } catch (cause) {
        if (!done) setError(micProblem(cause));
      }
    })();
    return () => {
      done = true;
      open?.close();
      setMic(undefined);
    };
  }, [listen]);

  useEffect(() => {
    if (!player || !scorer || !mic) return;
    let frame = requestAnimationFrame(function tick() {
      if (player.moving) scorer.sample(player.positionMs - offsetMs, mic.midi(), keyShift);
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [player, scorer, mic, keyShift, offsetMs]);

  return { points: () => (mic && scorer ? scorer.score : undefined), error };
}
