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

import {
  type CatalogEntry,
  catalogCandidatesQuery,
  fetchCatalogEntry,
  jobsQuery,
  lyricsCandidatesQuery,
  removeSong,
  replaceLyrics,
  reviewSong,
  songQuery,
  videoIdFromUrl,
} from './api';
import { MoreIcon } from './icons';
import { formatTime } from './playback';

/** A move of the whole lyrics, e.g. `−1.4 s`. */
const seconds = (ms: number) => `${ms < 0 ? '−' : '+'}${(Math.abs(ms) / 1000).toFixed(1)} s`;

/**
 * Why a song may need a look, a line each: what its last ai-separator run could not do, then how many
 * lines word sync kept, e.g. "53 of 68 lines word-synced; lyrics moved −1.4 s".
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

/** Refetches what a fix changes: the catalog, the jobs, the library and the song's lyrics. */
const refresh = (client: QueryClient, songId: string | undefined) =>
  Promise.all([
    client.invalidateQueries({ queryKey: ['catalog'] }),
    client.invalidateQueries({ queryKey: jobsQuery.queryKey }),
    client.invalidateQueries({ queryKey: ['songs'] }),
    songId && client.invalidateQueries({ queryKey: ['lyrics', songId] }),
  ]);

/**
 * Keeps a playing library song's nudge and lyrics in step: new lyrics (a new `lyricsSha`, whoever
 * loaded the song, e.g. after the ai-separator CLI word-synced them and cleared the nudge) load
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

/** How to word-sync a song's lyrics: the app plays what the ai-separator CLI wrote. */
const SYNC_HINT = 'Word-sync them with ai-separator --resync on the song’s folder.';

const choice = cn(
  'flex w-full items-center gap-3 rounded-md p-2 text-left transition-colors duration-(--encore-duration-fast) hover:bg-surface-raised disabled:opacity-50',
  focusRing,
);

/**
 * The Review sheet of a song (`trigger`, labelled by `children`, opens it): why it may need a
 * look, and the fixes. Looks good marks it checked; Try other lyrics and Use my .lrc replace them,
 * line-timed until the ai-separator CLI word-syncs them.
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
  const song = useQuery({ ...songQuery(songId), enabled: open });
  const candidates = useQuery({ ...lyricsCandidatesQuery(songId), enabled: open && others });
  const file = useRef<HTMLInputElement>(null);
  const queryClient = useQueryClient();
  const toast = useToast();
  const outcome = (done: string, failed: string, description = title) => ({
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
    ...outcome('Saved the new lyrics', 'Couldn’t use these lyrics', SYNC_HINT),
  });
  const busy = review.isPending || replace.isPending;
  const reason = song.data ? reviewReason(song.data) : [];

  return (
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
          To word-sync the lyrics again, run{' '}
          <code className="rounded-xs bg-surface-sunken px-1 font-mono">ai-separator --resync</code>{' '}
          on the song’s folder.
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
                        <span className="truncate font-semibold">{record.album ?? 'No album'}</span>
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
      </SheetContent>
    </Sheet>
  );
}

/**
 * A catalog song's menu, in a sheet: Choose another upload… and Paste a YouTube link… replace its
 * recording, or rescue an entry without one (`songId` unset) whose search found none; Remove from
 * library, once confirmed, moves the song to the music folder's trash.
 */
export function SongOptions({ entry, songId }: { entry: CatalogEntry; songId?: string }) {
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<'menu' | 'uploads' | 'link'>('menu');
  const [confirm, setConfirm] = useState(false);
  const [link, setLink] = useState('');
  const [badLink, setBadLink] = useState(false);
  const uploads = useQuery({
    ...catalogCandidatesQuery(entry.id),
    enabled: open && step === 'uploads',
  });
  const queryClient = useQueryClient();
  const toast = useToast();
  const repick = useMutation({
    mutationFn: (videoId: string) => fetchCatalogEntry(entry.id, videoId),
    onSuccess: () => {
      toast.add({ title: 'Getting that upload', description: entry.title });
      setOpen(false);
    },
    onError: (error) =>
      toast.add({ title: 'Couldn’t get that upload', description: error.message }),
    onSettled: () => refresh(queryClient, songId),
  });
  const remove = useMutation({
    mutationFn: () => removeSong(songId!), // offered only with a song
    onSuccess: () => toast.add({ title: 'Removed from your library', description: entry.title }),
    onError: (error) =>
      toast.add({ title: 'Couldn’t remove this song', description: error.message }),
    onSettled: () => refresh(queryClient, songId),
  });

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={(next) => {
          if (next) {
            setStep('menu');
            setLink('');
            setBadLink(false);
          }
          setOpen(next);
        }}
      >
        <SheetTrigger
          render={
            <Button
              size="sm"
              variant="ghost"
              className="px-2"
              aria-label={`More for ${entry.title}`}
            />
          }
        >
          <MoreIcon className="size-4" />
        </SheetTrigger>
        <SheetContent title={entry.title} description={entry.artist}>
          {step === 'menu' ? (
            <div className="grid gap-2">
              <Button variant="secondary" onClick={() => setStep('uploads')}>
                Choose another upload…
              </Button>
              <Button variant="secondary" onClick={() => setStep('link')}>
                Paste a YouTube link…
              </Button>
              {songId && (
                <Button
                  variant="ghost"
                  className="text-danger"
                  onClick={() => {
                    setOpen(false);
                    setConfirm(true);
                  }}
                >
                  Remove from library
                </Button>
              )}
            </div>
          ) : step === 'uploads' ? (
            <section aria-label="Other uploads" className="grid gap-1">
              {uploads.data?.length ? (
                <ul>
                  {uploads.data.map((upload) => (
                    <li key={upload.id}>
                      <button
                        type="button"
                        className={choice}
                        disabled={repick.isPending}
                        onClick={() => repick.mutate(upload.id)}
                      >
                        <span className="grid min-w-0 flex-1">
                          <span className="line-clamp-2 text-sm font-semibold">{upload.title}</span>
                          <span className="truncate text-sm text-fg-secondary">
                            <span className="sr-only">, </span>
                            {[
                              upload.channel,
                              upload.durationMs !== undefined && formatTime(upload.durationMs),
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                          </span>
                        </span>
                        <span className="sr-only">, get this upload</span>
                      </button>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-sm text-fg-secondary">
                  {uploads.isPending
                    ? 'Looking for other uploads…'
                    : uploads.error
                      ? uploads.error.message
                      : 'No other uploads of this song were found.'}
                </p>
              )}
            </section>
          ) : (
            <form
              className="grid gap-2"
              onSubmit={(event) => {
                event.preventDefault();
                const id = videoIdFromUrl(link);
                setBadLink(id === undefined);
                if (id) repick.mutate(id);
              }}
            >
              <input
                type="text"
                inputMode="url"
                aria-label="YouTube link"
                aria-invalid={badLink}
                placeholder="https://www.youtube.com/watch?v=…"
                value={link}
                onChange={(event) => setLink(event.target.value)}
                className={cn(
                  'h-10 w-full rounded-full border border-line-strong bg-surface-sunken px-4 text-md placeholder:text-fg-muted',
                  focusRing,
                )}
              />
              {badLink && (
                <p role="alert" className="text-sm text-danger">
                  That isn’t a link to a YouTube video.
                </p>
              )}
              <Button type="submit" disabled={repick.isPending}>
                Get this upload
              </Button>
            </form>
          )}
        </SheetContent>
      </Sheet>
      <Dialog open={confirm} onOpenChange={setConfirm}>
        <DialogContent
          title={`Remove ${entry.title}?`}
          description="Its folder moves to .encore-trash in your music folder, and the catalog offers Get again."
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
