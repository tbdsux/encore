import type { components, Manifest } from '@encore/protocol';
import { cn, CoverArt } from '@encore/ui';
import { useQuery } from '@tanstack/react-query';

import { systemInfoQuery } from './api';
import type { Guest } from './room';

const HUES = [32, 215, 330, 150, 85, 265, 10, 190];

/** The picture of a song without a cover: a gradient of its own. */
function gradient(songId: string): string {
  let hash = 0;
  for (const char of songId) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  const hue = HUES[hash % HUES.length] ?? 0;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><defs><linearGradient id="g" x2="1" y2="1"><stop offset="0" stop-color="oklch(0.74 0.16 ${hue})"/><stop offset="1" stop-color="oklch(0.34 0.13 ${hue + 40})"/></linearGradient></defs><rect width="100" height="100" fill="url(#g)"/><circle cx="70" cy="32" r="20" fill="oklch(0.96 0.06 ${hue + 20} / 0.5)"/><path d="M0 78 Q30 62 55 76 T100 70 V100 H0Z" fill="oklch(0.2 0.05 ${hue} / 0.45)"/></svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

/** What `CoverArt` and `DiscArt` show for a song: its cover, else (none, or no server) its gradient. */
export const songCover = (songId: string) => ({
  src: `/api/v1/songs/${encodeURIComponent(songId)}/stream/cover`,
  fallback: gradient(songId),
});

/** Shows the `backticked` commands of a hint as code. */
export const withCode = (text: string) =>
  text.split('`').map((part, i) =>
    i % 2 ? (
      <code key={part} className="rounded-xs bg-surface-sunken px-1 font-mono">
        {part}
      </code>
    ) : (
      part
    ),
  );

/** Square cover thumbnail, for the row that names the song. */
export function Cover({ song, className }: { song: Manifest; className?: string }) {
  return (
    <CoverArt
      {...songCover(song.id)}
      className={cn('aspect-square shrink-0 rounded-sm', className)}
    />
  );
}

/** Emoji avatar on the guest's colour. */
export function Avatar({ guest, className }: { guest: Pick<Guest, 'avatar'>; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn('grid size-8 shrink-0 place-items-center rounded-full text-md', className)}
      style={{ backgroundColor: `color-mix(in oklab, ${guest.avatar.color} 35%, transparent)` }}
    >
      {guest.avatar.emoji}
    </span>
  );
}

/** Whether an Encore server answers `GET /system/info`, with its version. */
export function ServerStatus({ className }: { className?: string }) {
  const { data, isPending } = useQuery(systemInfoQuery);
  const label = isPending
    ? 'Looking for the Encore server…'
    : data
      ? `Server ${data.serverVersion}`
      : 'No server: demo library';
  return (
    <output className={cn('inline-flex items-center gap-2 text-sm text-fg-secondary', className)}>
      <span
        aria-hidden="true"
        className={cn(
          'size-2 rounded-full',
          isPending ? 'bg-fg-muted' : data ? 'bg-success' : 'bg-warning',
        )}
      />
      {label}
    </output>
  );
}

/** `3 · 2 · 1` before the singing comes back after a long break: one dot goes out each second. */
export function Countdown({ dots, className }: { dots: number; className?: string }) {
  if (dots <= 0) return null;
  return (
    <div aria-hidden="true" className={cn('flex gap-[0.6em]', className)}>
      {[3, 2, 1].map((n) => (
        <span
          key={n}
          className={cn(
            'size-[0.7em] rounded-full bg-accent-solid transition-opacity duration-(--encore-duration-fast)',
            n > dots && 'opacity-15',
          )}
        />
      ))}
    </div>
  );
}

/** The Stage themes the renderer draws so far (plan §6.2). */
export type StageTheme = Extract<components['schemas']['StageTheme'], 'classic' | 'lyrics_first'>;

export const STAGE_THEMES: { value: StageTheme; label: string }[] = [
  { value: 'classic', label: 'Classic' },
  { value: 'lyrics_first', label: 'Modern' },
];
