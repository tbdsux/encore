import { Player } from '@encore/audio-web';
import type { Line, Lyrics } from '@encore/protocol';
import { useEffect, useRef, useState } from 'react';

/** Tempo range of the protocol's `Tempo` schema (asyncapi.yaml); the hub rejects values outside it. */
export const tempoRange = { min: 0.75, max: 1.25 };

/** Start and end of a line, from the line itself or its first and last word. */
export function lineSpan(line: Line): [start: number, end: number] | undefined {
  const start = line.startMs ?? line.tokens?.[0].startMs;
  const end = line.endMs ?? line.tokens?.at(-1)?.endMs;
  return start === undefined || end === undefined ? undefined : [start, end];
}

/**
 * How much of `line` is sung at `ms`, 0–1, for LyricLine's sweep. Word-timed lines fill by the
 * characters of each word as it is sung; line-timed lines get an even, estimated sweep.
 */
export function lineProgress(line: Line, ms: number): number {
  const span = lineSpan(line);
  if (!span || ms <= span[0]) return 0;
  if (ms >= span[1]) return 1;
  if (!line.tokens) return (ms - span[0]) / (span[1] - span[0]);
  let sung = 0;
  let total = 0;
  for (const token of line.tokens) {
    total += token.text.length;
    const length = token.endMs - token.startMs;
    const part = length > 0 ? (ms - token.startMs) / length : Number(ms >= token.endMs);
    sung += token.text.length * Math.min(1, Math.max(0, part));
  }
  return total === 0 ? 0 : sung / total;
}

let context: AudioContext | undefined;
let engine: Promise<Player> | undefined;

/** Starts the page's audio. Call it in click handlers: browsers only play sound after a gesture. */
export function unlockAudio(): AudioContext {
  context ??= new AudioContext();
  void context.resume();
  return context;
}

/** The page's one player, built on first use. */
export function audioPlayer(): Promise<Player> {
  engine ??= Player.create(unlockAudio());
  return engine;
}

export type Playback = {
  /** Set once the song is loaded and playing. */
  player: Player | undefined;
  playing: boolean;
  error: string | undefined;
  toggle: () => void;
};

/**
 * Loads and plays the audio at `url`, once per mount (key the component by song). `onEnded` runs
 * when the song finishes.
 */
export function usePlayback(url: string, onEnded: () => void): Playback {
  const [loaded, setLoaded] = useState<Player>();
  const [playing, setPlaying] = useState(false);
  const [error, setError] = useState<string>();
  const ended = useRef(onEnded);
  useEffect(() => {
    ended.current = onEnded;
  });

  useEffect(() => {
    const abort = new AbortController();
    void (async () => {
      try {
        const p = await audioPlayer();
        await p.load(url, abort.signal);
        if (abort.signal.aborted) return;
        p.onEnded = () => {
          setPlaying(false);
          ended.current();
        };
        p.play();
        setLoaded(p);
        setPlaying(true);
      } catch (cause) {
        if (!abort.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      }
    })();
    return () => {
      abort.abort();
      void engine?.then((p) => p.pause());
    };
  }, [url]);

  const toggle = () => {
    if (!loaded) return;
    unlockAudio();
    if (loaded.playing) loaded.pause();
    else loaded.play();
    setPlaying(loaded.playing);
  };
  return { player: loaded, playing, error, toggle };
}

/** The player's song position in ms, updated every frame. */
export function usePosition(player: Player | undefined): number {
  const [ms, setMs] = useState(0);
  useEffect(() => {
    if (!player) return;
    // Runs while paused too, so a seek shows; an unchanged value does not re-render.
    let frame = requestAnimationFrame(function tick() {
      setMs(player.positionMs);
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [player]);
  return ms;
}

/**
 * Song position in ms, looping over `durationMs` while `playing`.
 * shortcut: a simulated clock for the Stage until it follows the room's playback over the WebSocket.
 */
export function useSimulatedClock(durationMs: number, playing = true): number {
  const position = useRef(0);
  const [ms, setMs] = useState(0);

  useEffect(() => {
    if (!playing) return;
    let last = performance.now();
    let frame = requestAnimationFrame(function tick(now) {
      position.current = (position.current + now - last) % durationMs;
      last = now;
      setMs(position.current);
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [durationMs, playing]);

  return ms;
}

/** The part of a video element `syncVideo` drives. */
export type VideoLike = Pick<
  HTMLVideoElement,
  'currentTime' | 'paused' | 'playbackRate' | 'play' | 'pause'
>;

/** How far a video may drift from the audio before it is moved back, in seconds. */
const VIDEO_DRIFT = 0.15;

/**
 * Keeps a muted video on the audio clock (plan §1.4, "Audio Clock Is King"): it plays, pauses and
 * runs at the tempo with the song, and jumps back to the song's position when it drifts. Call it
 * every frame.
 */
export function syncVideo(video: VideoLike, positionMs: number, playing: boolean, tempo: number) {
  if (video.playbackRate !== tempo) video.playbackRate = tempo;
  if (playing && video.paused) void video.play().catch(() => {}); // autoplay refused: stays still
  if (!playing && !video.paused) video.pause();
  const at = positionMs / 1000;
  if (Math.abs(video.currentTime - at) > VIDEO_DRIFT) video.currentTime = at;
}

/** `m:ss` for timecodes. */
export function formatTime(ms: number): string {
  const seconds = Math.floor(ms / 1000);
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}

/**
 * The lyrics' lines, all timed. Plain (unsynced) lyrics get spans spread over the song by their
 * length in characters, so they scroll along at an even pace (plan §3.3, Tier 3).
 */
export function timedLines(lyrics: Lyrics, durationMs: number): Line[] {
  if (lyrics.timingGranularity !== 'plain' || durationMs <= 0) return lyrics.lines;
  const total = lyrics.lines.reduce((sum, line) => sum + line.text.length, 0) || 1;
  let at = 0;
  return lyrics.lines.map((line) => {
    const startMs = Math.round(at);
    at += (line.text.length / total) * durationMs;
    return { ...line, startMs, endMs: Math.round(at) };
  });
}

/** Lines to show at `ms`: every line being sung (top lane first), then the next one to come. */
export function visibleLines(lines: Line[], ms: number): { line: Line; active: boolean }[] {
  const timed = lines
    .flatMap((line) => {
      const span = lineSpan(line);
      return span ? [{ line, start: span[0], end: span[1] }] : [];
    })
    .toSorted((a, b) => a.start - b.start || a.line.lane - b.line.lane);
  const active = timed.filter(({ start, end }) => start <= ms && ms < end);
  const next = timed.find(({ start }) => start > ms);
  return [
    ...active.map(({ line }) => ({ line, active: true })),
    ...(next ? [{ line: next.line, active: false }] : []),
  ];
}
