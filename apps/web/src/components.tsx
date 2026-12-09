import type { components, Manifest } from '@encore/protocol';
import { cn } from '@encore/ui';
import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';

import { systemInfoQuery } from './api';
import { coverUrl, type Guest } from './mock';

/** Square cover thumbnail; decorative, the row beside it names the song. */
export function Cover({ song, className }: { song: Manifest; className?: string }) {
  return (
    <img
      src={coverUrl(song)}
      alt=""
      className={cn('aspect-square shrink-0 rounded-sm object-cover', className)}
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

const THEME_KEY = 'encore:stage-theme';

function storedTheme(): StageTheme {
  try {
    return localStorage.getItem(THEME_KEY) === 'classic' ? 'classic' : 'lyrics_first';
  } catch {
    return 'lyrics_first'; // storage blocked: the default theme
  }
}

/**
 * The Stage theme, switchable live: a change in one window (the Controller) shows at once in the
 * others (the Stage).
 * shortcut: shared through localStorage, so only between windows of one browser or the desktop
 * app; the room's `stageTheme` setting carries it to every screen with party rooms (Phase 2).
 */
export function useStageTheme(): [StageTheme, (theme: StageTheme) => void] {
  const [theme, setTheme] = useState(storedTheme);
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key === THEME_KEY) setTheme(storedTheme());
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);
  const choose = (next: StageTheme) => {
    try {
      localStorage.setItem(THEME_KEY, next);
    } catch {
      // storage blocked: the theme still changes in this window
    }
    setTheme(next);
  };
  return [theme, choose];
}
