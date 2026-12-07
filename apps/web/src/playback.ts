import type { Line } from '@encore/protocol';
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

/**
 * Song position in ms, looping over `durationMs` while `playing`.
 * shortcut: a simulated clock; swap for the media clock (@encore/audio-web, `playback.state`) when audio lands.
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

/** `m:ss` for timecodes. */
export function formatTime(ms: number): string {
  const seconds = Math.floor(ms / 1000);
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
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
