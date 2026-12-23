import { Player, type Stem, type StemUrls } from '@encore/audio-web';
import type { Line, Lyrics, Manifest } from '@encore/protocol';
import { useEffect, useEffectEvent, useRef, useState } from 'react';

import { audioUrl } from './api';
import type { QueueItem } from './room';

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
  engine ??= Player.create(unlockAudio()).then((player) => {
    player.audioDelayMs = storedAudioDelay();
    return player;
  });
  return engine;
}

const AUDIO_DELAY_KEY = 'encore:audio-delay-ms';
/** The Audio delay slider's range, in ms: AirPlay buffers about 2 s. */
export const audioDelayRange = { min: 0, max: 3000 };

/** This device's audio delay (`Player.audioDelayMs`), 0 until set or when unreadable. */
export function storedAudioDelay(): number {
  try {
    const ms = Number(localStorage.getItem(AUDIO_DELAY_KEY));
    return Number.isFinite(ms) ? Math.min(audioDelayRange.max, Math.max(0, ms)) : 0;
  } catch {
    return 0; // storage blocked
  }
}

/** Sets this device's audio delay, for the playing song and every later one. */
export async function setAudioDelay(ms: number): Promise<void> {
  try {
    localStorage.setItem(AUDIO_DELAY_KEY, String(ms));
  } catch {
    // storage blocked: the delay holds until the page reloads
  }
  if (engine) (await engine).audioDelayMs = ms;
}

/** What a song plays from: one track's URL, or a split song's stems and its base audio. */
export type AudioSource = string | (StemUrls & { base: string });

/**
 * Where a queued song's audio comes from: a library song split into stems plays them (they add
 * back up to the mix, so its base audio is only the fallback), any other song its one track.
 */
export function audioSource(item: QueueItem, song: Manifest | undefined): AudioSource {
  const { hasThreeStems, hasTwoStems } = song?.capabilities ?? {};
  if (!song || !(hasThreeStems || hasTwoStems)) return audioUrl(item);
  const stem = (role: Stem) => `/api/v1/songs/${encodeURIComponent(song.id)}/stream/${role}`;
  const urls: AudioSource = {
    instrumental: stem('instrumental'),
    lead: stem('lead'),
    base: audioUrl(item),
  };
  if (hasThreeStems) urls.backing = stem('backing');
  return urls;
}

/** Loads `source` into `player`; a split song whose stems fail to load plays its base audio. */
export async function loadSource(
  player: Pick<Player, 'load' | 'loadStems'>,
  source: AudioSource,
  signal: AbortSignal,
): Promise<void> {
  if (typeof source === 'string') return player.load(source, signal);
  try {
    await player.loadStems(source, signal);
  } catch (cause) {
    if (signal.aborted) throw cause;
    console.warn('The stems did not load; playing the base audio instead.', cause);
    await player.load(source.base, signal);
  }
}

export type Playback = {
  /** Set once the song is loaded and playing. */
  player: Player | undefined;
  playing: boolean;
  error: string | undefined;
  toggle: () => void;
  /** The loaded song's stems and their levels, 0–1; empty for a one-track song. */
  stems: Partial<Record<Stem, number>>;
  /** Sets a stem's level, for this song. */
  setStemGain: (stem: Stem, gain: number) => void;
  /** Whether key and tempo work: false on a page that is not a secure context (plain HTTP). */
  canShift: boolean;
};

/**
 * Loads and plays `source` once per mount (key the component by song): `undefined` waits for it,
 * and later changes are ignored, so a song split into stems while it plays keeps going. Its stems
 * start at `levels`. `onEnded` runs when the song finishes.
 */
export function usePlayback(
  source: AudioSource | undefined,
  onEnded: () => void,
  levels: Record<Stem, number>,
): Playback {
  const [loaded, setLoaded] = useState<Player>();
  const [playing, setPlaying] = useState(false);
  const [error, setError] = useState<string>();
  const [stems, setStems] = useState<Playback['stems']>({});
  const [chosen, setChosen] = useState(source);
  if (chosen === undefined && source !== undefined) setChosen(source);
  const latest = useRef({ onEnded, levels });
  useEffect(() => {
    latest.current = { onEnded, levels };
  });

  useEffect(() => {
    if (chosen === undefined) return;
    const abort = new AbortController();
    void (async () => {
      try {
        const p = await audioPlayer();
        if (abort.signal.aborted) return;
        for (const stem of ['instrumental', 'backing', 'lead'] as const) {
          p.setStemGain(stem, latest.current.levels[stem]);
        }
        await loadSource(p, chosen, abort.signal);
        if (abort.signal.aborted) return;
        p.onEnded = () => {
          setPlaying(false);
          latest.current.onEnded();
        };
        // A song this page didn't start (the room's, after a reload) waits for a click: browsers
        // play no sound before one.
        if (context?.state !== 'suspended') p.play();
        setLoaded(p);
        setStems(p.stems);
        setPlaying(p.playing);
      } catch (cause) {
        if (!abort.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      }
    })();
    return () => {
      abort.abort();
      void engine?.then((p) => p.pause());
    };
  }, [chosen]);

  const toggle = () => {
    if (!loaded) return;
    unlockAudio();
    if (loaded.playing) loaded.pause();
    else loaded.play();
    setPlaying(loaded.playing);
  };
  const setStemGain = (stem: Stem, gain: number) => {
    if (stems[stem] === undefined) return;
    loaded?.setStemGain(stem, gain);
    setStems({ ...stems, [stem]: gain });
  };
  // Until a song loads, go by the page: the worklet key and tempo need exists only in a secure
  // context, so the controls never flicker on and off (undefined outside a browser).
  const canShift = loaded?.canShift ?? globalThis.isSecureContext !== false;
  return { player: loaded, playing, error, toggle, stems, setStemGain, canShift };
}

/** How far an arrow key moves through the song. */
const SKIP_MS = 10_000;

/** Space plays and pauses, and the left and right arrows skip back and ahead, anywhere on the page. */
export function useSongKeys(
  player: Pick<Player, 'positionMs' | 'seek'> | undefined,
  toggle: () => void,
) {
  const onKeyDown = useEffectEvent((event: KeyboardEvent) => {
    const on = event.target instanceof Element ? event.target : undefined;
    // Fields, sliders and dialogs have their own use for these keys, and Space presses a button.
    if (!player || event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
    if (on?.closest('input, textarea, select, [role="dialog"]')) return;
    if (event.key === ' ') {
      if (on?.closest('button, a, [role="button"], [role="switch"]')) return;
      if (!event.repeat) toggle();
    } else if (event.key === 'ArrowLeft') player.seek(player.positionMs - SKIP_MS);
    else if (event.key === 'ArrowRight') player.seek(player.positionMs + SKIP_MS);
    else return;
    event.preventDefault(); // Space would scroll the page
  });
  useEffect(() => {
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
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

/** A break in the singing longer than this gets countdown dots before it ends (plan §12.2). */
const COUNTDOWN_BREAK_MS = 6000;

/**
 * Countdown dots to show at `ms`: 3, 2 and 1 over the last three seconds before singing comes back
 * after a long break (or a long intro), else 0 (plan §6.1).
 * shortcut: breaks come from the gaps between lines; a document's `interludes` are not read.
 */
export function countdownDots(lines: Line[], ms: number): number {
  let sungUntil = 0;
  let next = Infinity;
  for (const line of lines) {
    const span = lineSpan(line);
    if (!span) continue;
    if (span[0] > ms) next = Math.min(next, span[0]);
    else sungUntil = Math.max(sungUntil, span[1]);
  }
  const left = next - ms;
  if (ms < sungUntil || next - sungUntil <= COUNTDOWN_BREAK_MS || left > 3000) return 0;
  return Math.ceil(left / 1000);
}

/**
 * The singer a line shows. Solo songs tag every line "A", a badge and colour that tell nobody
 * apart, so they show none and keep the preset's colours; backing lines keep their own look.
 */
export function shownSinger(line: Line, lines: Line[]): Line['singer'] | undefined {
  const duet = lines.some(({ singer }) => singer === 'B' || singer === 'both');
  return duet || line.singer === 'backing' ? line.singer : undefined;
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
