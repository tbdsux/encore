import type { Manifest } from '@encore/protocol';
import { cn } from '@encore/ui';
import { useQuery } from '@tanstack/react-query';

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
