import type { CSSProperties } from 'react';

import { cn } from './cn';

/** Singer slot of a lyric line (`singer` in lyrics.schema.json). */
export type Singer = 'A' | 'B' | 'both' | 'backing';

export type LyricLineProps = {
  text: string;
  /** How much of the line has been sung, 0–1; the fill sweeps left to right. */
  progress?: number;
  /** Lyric theme preset from @encore/tokens. */
  theme?: 'classic' | 'modern';
  /** Duet singer: their colour replaces the preset's sung colour. */
  singer?: Singer;
  /** Lines other than the one being sung step back: sharp but uncoloured, dimmed in Classic. */
  active?: boolean;
  className?: string;
};

const BADGES: Partial<Record<Singer, { text: string; spoken: string }>> = {
  A: { text: 'A', spoken: 'Singer A' },
  B: { text: 'B', spoken: 'Singer B' },
  both: { text: 'A+B', spoken: 'Both singers' },
};

export function LyricLine({
  text,
  progress = 0,
  theme = 'classic',
  singer,
  active = true,
  className,
}: LyricLineProps) {
  const token = (name: string) => `var(--encore-lyric-${theme}-${name})`;
  const sung = singer ? `var(--encore-color-duet-${singer.toLowerCase()})` : token('sung');
  const badge = singer && BADGES[singer];
  const halo = `drop-shadow(0 0 ${token('outline-width')} ${token('outline')})`;
  // Only --lyric-progress changes per frame; the `lyric-sweep` utility in styles.css draws the fill.
  const style = {
    '--lyric-progress': Number.isFinite(progress) ? Math.min(1, Math.max(0, progress)) : 0,
    '--lyric-sung': sung,
    '--lyric-unsung': token('unsung'),
    '--lyric-feather': token('feather'),
    fontFamily: token('font-family'),
    fontWeight: token('font-weight'),
    fontSize: singer === 'backing' ? `calc(${token('size')} * 0.75)` : token('size'),
    opacity: active ? 1 : token('inactive-opacity'),
    // A drop-shadow halo, not text-stroke: stroke exposes overlapping contours in variable fonts.
    filter: `${halo} ${halo}`,
  } as CSSProperties;

  return (
    <p
      data-lyric-theme={theme}
      aria-current={active || undefined}
      className={cn(
        'leading-snug text-balance transition-opacity duration-(--encore-duration-slow) ease-standard motion-reduce:transition-none',
        theme === 'classic' ? 'text-center' : 'text-left',
        singer === 'backing' && 'italic',
        className,
      )}
      style={style}
    >
      {badge && (
        <>
          <span
            aria-hidden="true"
            className="mr-[0.4em] inline-block rounded-xs px-[0.35em] align-middle font-sans text-[0.4em] leading-normal font-bold text-fg-on-accent"
            // Only the line being sung wears the singer's colour; a waiting line's badge stays neutral.
            style={{ backgroundColor: active ? sung : 'var(--encore-color-fg-muted)' }}
          >
            {badge.text}
          </span>
          <span className="sr-only">{badge.spoken}: </span>
        </>
      )}
      <span className="lyric-sweep">{text}</span>
    </p>
  );
}
