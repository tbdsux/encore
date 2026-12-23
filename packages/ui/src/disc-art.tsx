import { cn } from './cn';
import { CoverArt } from './cover-art';

export type DiscArtProps = {
  /** Accessible name, e.g. "Dancing Queen by ABBA". */
  label: string;
  /** Cover art URL: the vinyl's centre label, or the CD's printed face. */
  src?: string;
  /** Shown when `src` does not load (see `CoverArt`). */
  fallback?: string;
  variant?: 'vinyl' | 'cd';
  /** Spins at 33⅓ rpm while true; pausing keeps the current angle. */
  playing?: boolean;
  className?: string;
};

// Black vinyl and the CD's rainbow sheen are materials, not theme colours, so they stay literal.
const GROOVES =
  'bg-[repeating-radial-gradient(circle,oklch(0.19_0_0)_0_1px,oklch(0.11_0_0)_1.5px_3px)]';
const SHEEN = {
  vinyl:
    'bg-[conic-gradient(from_20deg,transparent,oklch(1_0_0/0.14)_8%,transparent_18%,transparent_50%,oklch(1_0_0/0.09)_58%,transparent_68%)]',
  cd: 'bg-[conic-gradient(from_90deg,oklch(0.9_0.12_0/0.3),oklch(0.92_0.12_90/0.3),oklch(0.9_0.12_180/0.3),oklch(0.9_0.12_270/0.3),oklch(0.9_0.12_0/0.3))] mix-blend-screen',
};
// Spindle hole cut with a mask, so the backdrop shows through (4% of the diameter for an LP, 12.5% for a CD).
const HOLE = {
  vinyl: '[mask-image:radial-gradient(circle_closest-side,transparent_4%,black_4.5%)]',
  cd: '[mask-image:radial-gradient(circle_closest-side,transparent_12.5%,black_13%)]',
};

/** The now-playing disc: vinyl with the cover as its label, or a CD with the cover printed across it. */
export function DiscArt({
  label,
  src,
  fallback,
  variant = 'vinyl',
  playing = false,
  className,
}: DiscArtProps) {
  const art =
    src || fallback ? <CoverArt src={src} fallback={fallback} className="size-full" /> : null;
  return (
    <div
      // A stack of layers (only some rotate), named as one image.
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role
      role="img"
      aria-label={label}
      data-variant={variant}
      data-playing={playing || undefined}
      className={cn('relative aspect-square w-full', className)}
    >
      <div
        className={cn(
          'absolute inset-0 animate-disc-spin overflow-hidden rounded-full ring-1 ring-line-subtle [animation-play-state:paused] motion-reduce:animate-none',
          playing && '[animation-play-state:running]',
          HOLE[variant],
          variant === 'vinyl' ? GROOVES : 'bg-surface-overlay',
        )}
      >
        {variant === 'vinyl' ? (
          <div className="absolute inset-[33%] overflow-hidden rounded-full bg-glow">{art}</div>
        ) : (
          <>
            <div className="absolute inset-0">{art}</div>
            <div className="absolute inset-[36%] rounded-full border border-line-strong bg-fg-primary/15 backdrop-blur-sm" />
          </>
        )}
      </div>
      {/* The light reflection stays put while the disc turns under it. */}
      <div
        className={cn(
          'pointer-events-none absolute inset-0 rounded-full',
          HOLE[variant],
          SHEEN[variant],
        )}
      />
    </div>
  );
}
