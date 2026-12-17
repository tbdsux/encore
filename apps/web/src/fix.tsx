import type { components, Manifest } from '@encore/protocol';
import {
  Button,
  cn,
  Dialog,
  DialogClose,
  DialogContent,
  focusRing,
  Sheet,
  SheetContent,
  SheetTrigger,
  useToast,
} from '@encore/ui';
import { type QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';

import { lyricsCandidatesQuery, removeSong, replaceLyrics, reviewSong, songQuery } from './api';
import { withCode } from './components';
import { formatTime } from './playback';

/** A move of the whole lyrics, e.g. `−1.4 s`. */
const seconds = (ms: number) => `${ms < 0 ? '−' : '+'}${(Math.abs(ms) / 1000).toFixed(1)} s`;

/**
 * Why a song may need a look, a line each: what its last `ksong separate` run could not do, then
 * how many lines word sync kept, e.g. "53 of 68 lines word-synced; lyrics moved −1.4 s".
 */
export function reviewReason(song: Manifest): string[] {
  const { alignment, warnings = [] } = song;
  if (alignment) {
    const moved = alignment.shiftMs ? `; lyrics moved ${seconds(alignment.shiftMs)}` : '';
    return [...warnings, `${alignment.aligned} of ${alignment.lines} lines word-synced${moved}`];
  }
  if (warnings.length > 0) return warnings;
  if (!song.assets.lyrics) return ['This song has no lyrics.'];
  return song.capabilities.hasWordSync ? [] : ['The lyrics aren’t word-synced.'];
}

/**
 * Whether a folder bundle `ksong separate` split shows Needs review: nobody checked it (Looks
 * good), and its word sync failed or kept fewer than 80% of the lines it tried to align.
 */
export function needsReview(song: Manifest): boolean {
  const { alignment: a, capabilities: caps } = song;
  if (song.source?.type !== 'external_adapter' || song.reviewed) return false;
  if (!caps.hasThreeStems && !caps.hasTwoStems) return false; // ksong hasn't split it yet
  if (song.warnings?.some((warning) => warning.startsWith('Word sync failed'))) return true;
  const kept = !a || a.lines === 0 || 5 * a.aligned >= 4 * a.lines;
  return song.assets.lyrics !== undefined && !(caps.hasWordSync && kept);
}

/** Refetches what a fix changes: the library and the song's lyrics. */
const refresh = (client: QueryClient, songId: string) =>
  Promise.all([
    client.invalidateQueries({ queryKey: ['songs'] }),
    client.invalidateQueries({ queryKey: ['lyrics', songId] }),
  ]);

/**
 * Keeps a playing library song's nudge and lyrics in step: new lyrics (a new `lyricsSha`, whoever
 * loaded the song, e.g. after `ksong separate --resync` word-synced them and cleared the nudge) load
 * with it. A cleared nudge read with the lyrics it was cleared for would count twice, or not at
 * all.
 */
export function useSongInStep(songId: string | undefined, lyricsSha: string | undefined) {
  const queryClient = useQueryClient();
  const sha = useRef(lyricsSha);
  useEffect(() => {
    if (songId && sha.current !== undefined && lyricsSha !== sha.current) {
      void queryClient.invalidateQueries(
        { queryKey: ['lyrics', songId] },
        { cancelRefetch: false },
      );
    }
    sha.current = lyricsSha;
  }, [lyricsSha, songId, queryClient]);
}

/** How to word-sync a song's lyrics: the app plays what ksong wrote. */
const SYNC_HINT = 'Word-sync them with `ksong separate --resync` on the song’s folder.';

const choice = cn(
  'flex w-full items-center gap-3 rounded-md p-2 text-left transition-colors duration-(--encore-duration-fast) hover:bg-surface-raised disabled:opacity-50',
  focusRing,
);

/**
 * The Review sheet of a folder bundle (`trigger`, labelled by `children`, opens it): why it may
 * need a look, and the fixes. Looks good marks it checked; Try other lyrics and Use my .lrc
 * replace them, line-timed until `ksong separate --resync` word-syncs them. Remove from library,
 * once confirmed, moves the bundle to `.encore-trash` in its music folder.
 */
export function ReviewSheet({
  songId,
  title,
  trigger,
  children,
}: {
  songId: string;
  title: string;
  trigger: ReactElement;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [others, setOthers] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const song = useQuery({ ...songQuery(songId), enabled: open });
  const candidates = useQuery({ ...lyricsCandidatesQuery(songId), enabled: open && others });
  const file = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const outcome = (done: string, failed: string, description: ReactNode = title) => ({
    onSuccess: () => {
      toast.add({ title: done, description });
      setOpen(false);
    },
    onError: (error: Error) => toast.add({ title: failed, description: error.message }),
    onSettled: () => refresh(queryClient, songId),
  });
  const review = useMutation({
    mutationFn: () => reviewSong(songId),
    ...outcome('Marked as checked', 'Couldn’t mark this song as checked'),
  });
  const replace = useMutation({
    mutationFn: (body: components['schemas']['LyricsReplace']) => replaceLyrics(songId, body),
    ...outcome('Saved the new lyrics', 'Couldn’t use these lyrics', withCode(SYNC_HINT)),
  });
  const remove = useMutation({
    mutationFn: () => removeSong(songId),
    ...outcome('Removed from your library', 'Couldn’t remove this song'),
  });
  const busy = review.isPending || replace.isPending || remove.isPending;
  const reason = song.data ? reviewReason(song.data) : [];

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={(next) => {
          if (next) setOthers(false);
          setOpen(next);
        }}
      >
        <SheetTrigger render={trigger}>{children}</SheetTrigger>
        <SheetContent
          title={`Review ${title}`}
          description={
            song.error
              ? song.error.message
              : reason.length > 0 &&
                reason.map((line) => (
                  <span key={line} className="block">
                    {line}
                  </span>
                ))
          }
        >
          <div className="grid grid-cols-2 gap-2">
            <Button className="col-span-2" disabled={busy} onClick={() => review.mutate()}>
              Looks good
            </Button>
            <Button
              variant="secondary"
              aria-expanded={others}
              disabled={busy}
              onClick={() => setOthers(!others)}
            >
              Try other lyrics
            </Button>
            <Button variant="secondary" disabled={busy} onClick={() => file.current?.click()}>
              Use my .lrc
            </Button>
          </div>
          <p className="text-sm text-fg-secondary">
            {withCode(
              'To word-sync the lyrics again, run `ksong separate --resync` on the song’s folder.',
            )}
          </p>
          <input
            ref={file}
            type="file"
            accept=".lrc,text/plain"
            hidden
            aria-label="Your .lrc file"
            onChange={(event) => {
              const lrc = event.target.files?.[0];
              event.target.value = ''; // so choosing the same file again is a change too
              if (lrc) void lrc.text().then((text) => replace.mutate({ lrc: text }));
            }}
          />
          {others && (
            <section aria-label="Other lyrics" className="grid gap-1">
              {candidates.data?.length ? (
                <ul>
                  {candidates.data.map((record) => (
                    <li key={record.lrclibId}>
                      <button
                        type="button"
                        className={choice}
                        disabled={busy || record.current}
                        onClick={() => replace.mutate({ lrclibId: record.lrclibId })}
                      >
                        <span className="grid min-w-0 flex-1">
                          <span className="truncate font-semibold">
                            {record.album ?? 'No album'}
                          </span>
                          <span className="text-sm text-fg-secondary">
                            <span className="sr-only">, </span>
                            {formatTime(record.durationMs)} · {record.lines} lines
                            {record.hasWordSync && ' · word-timed'}
                            {record.current && ' · in use'}
                          </span>
                        </span>
                        <span className="sr-only">, use these lyrics</span>
                      </button>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-sm text-fg-secondary">
                  {candidates.isPending
                    ? 'Looking on LRCLIB…'
                    : candidates.error
                      ? candidates.error.message
                      : 'LRCLIB has no other lyrics this long.'}
                </p>
              )}
            </section>
          )}
          <Button
            variant="ghost"
            className="text-danger"
            disabled={busy}
            onClick={() => {
              setOpen(false);
              setConfirm(true);
            }}
          >
            Remove from library
          </Button>
        </SheetContent>
      </Sheet>
      <Dialog open={confirm} onOpenChange={setConfirm}>
        <DialogContent
          title={`Remove ${title}?`}
          description="Its folder moves to .encore-trash in its music folder, and it leaves your library."
        >
          <div className="flex justify-end gap-2">
            <DialogClose render={<Button variant="ghost" />}>Cancel</DialogClose>
            <DialogClose render={<Button variant="danger" />} onClick={() => remove.mutate()}>
              Remove
            </DialogClose>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
