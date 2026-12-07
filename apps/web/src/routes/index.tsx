import type { Manifest } from '@encore/protocol';
import { Button, cn, DiscArt, focusRing, LyricLine, Slider, Tooltip, useToast } from '@encore/ui';
import { createFileRoute } from '@tanstack/react-router';
import { type CSSProperties, useEffect, useRef, useState } from 'react';

import { Avatar, Cover, ServerStatus } from '../components';
import {
  PauseIcon,
  PlayIcon,
  PlusIcon,
  RemoveIcon,
  RestartIcon,
  ScreenIcon,
  SearchIcon,
} from '../icons';
import {
  coverUrl,
  guestById,
  host,
  lyrics,
  nowPlaying,
  nowSinging,
  queue as initialQueue,
  type QueueItem,
  searchLibrary,
  toQueueItem,
} from '../mock';
import { usePlatform } from '../platform';
import { formatTime, lineProgress, useSimulatedClock, visibleLines } from '../playback';

export const Route = createFileRoute('/')({ component: Controller });

/** Controller Console: the host's working tool (DESIGN.md, "The three surfaces"). */
function Controller() {
  const platform = usePlatform();
  const toast = useToast();
  const [queue, setQueue] = useState(initialQueue);

  const add = (song: Manifest) => {
    setQueue((items) => [...items, toQueueItem(song, host)]);
    toast.add({ title: 'Added to queue', description: `${song.title} by ${song.artist}` });
  };
  const remove = (item: QueueItem) => setQueue((items) => items.filter((i) => i !== item));

  return (
    <div className="flex min-h-dvh flex-col lg:h-dvh">
      <header className="flex items-center gap-6 px-6 py-3">
        <span className="font-display text-2xl font-heavy tracking-tight">Encore</span>
        <ServerStatus />
        <Button variant="secondary" size="sm" className="ml-auto" onClick={platform.openStage}>
          <ScreenIcon className="size-4" />
          Open Stage
        </Button>
      </header>
      {/* Tablet landscape: library over queue beside the player; wide screens: three columns. */}
      <main className="grid flex-1 gap-3 px-3 pb-3 lg:min-h-0 lg:grid-cols-[18rem_minmax(0,1fr)] lg:grid-rows-[minmax(0,3fr)_minmax(0,2fr)] lg:[grid-template-areas:'library_now'_'queue_now'] xl:grid-cols-[19rem_minmax(0,1fr)_20rem] xl:grid-rows-1 xl:[grid-template-areas:'library_now_queue']">
        <Library onAdd={add} />
        <NowPlaying />
        <Queue items={queue} onRemove={remove} />
      </main>
    </div>
  );
}

const panel = 'flex min-h-0 flex-col rounded-lg border border-line-subtle bg-surface-raised';

function Library({ onAdd }: { onAdd: (song: Manifest) => void }) {
  const [query, setQuery] = useState('');
  const search = useRef<HTMLInputElement>(null);
  const results = searchLibrary(query);
  const shortcut = navigator.userAgent.includes('Mac') ? '⌘K' : 'Ctrl K';

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        search.current?.select();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  return (
    <section
      aria-labelledby="library-heading"
      className={cn(panel, 'order-2 lg:order-none lg:[grid-area:library]')}
    >
      <div className="grid gap-3 p-4 pb-2">
        <h2 id="library-heading" className="font-display text-lg font-bold">
          Library
        </h2>
        <div className="relative">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-fg-muted" />
          <input
            ref={search}
            type="search"
            aria-label="Search songs"
            aria-keyshortcuts="Meta+K Control+K"
            placeholder="Title or artist"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className={cn(
              'h-10 w-full rounded-full border border-line-strong bg-surface-sunken pr-16 pl-10 text-md placeholder:text-fg-muted',
              focusRing,
            )}
          />
          {!query && (
            <kbd className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 rounded-xs border border-line-strong px-1.5 font-sans text-xs text-fg-muted">
              {shortcut}
            </kbd>
          )}
        </div>
      </div>
      {results.length === 0 ? (
        <p className="px-4 py-6 text-sm text-fg-secondary">
          Nothing matches “{query}”. Try part of a title or an artist’s name.
        </p>
      ) : (
        <ul className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
          {results.map((song) => (
            <li key={song.id}>
              <button
                type="button"
                onClick={() => onAdd(song)}
                className={cn(
                  'group flex w-full items-center gap-3 rounded-md p-2 text-left transition-colors duration-(--encore-duration-fast) hover:bg-surface-overlay',
                  focusRing,
                )}
              >
                <Cover song={song} className="size-11" />
                <span className="grid min-w-0 flex-1">
                  <span className="truncate font-semibold">{song.title}</span>
                  <span className="flex min-w-0 items-center gap-2 text-sm text-fg-secondary">
                    <span className="truncate">
                      <span className="sr-only">, </span>
                      {song.artist}
                    </span>
                    {song.capabilities.hasThreeStems && (
                      <span className="shrink-0 rounded-xs border border-line-strong px-1 text-xs">
                        <span className="sr-only">, </span>Stems
                      </span>
                    )}
                  </span>
                </span>
                <span className="grid justify-items-end text-xs text-fg-muted tabular-nums">
                  <span>
                    <span className="sr-only">, </span>
                    {formatTime(song.durationMs)}
                  </span>
                  <span>
                    <span className="sr-only">, key </span>
                    {song.originalKey}
                  </span>
                </span>
                <span className="sr-only">, add to queue</span>
                <PlusIcon className="size-4 text-fg-muted opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function NowPlaying() {
  const song = nowPlaying;
  const [playing, setPlaying] = useState(true);
  const [restarts, setRestarts] = useState(0);
  const stems = song.capabilities.hasThreeStems;

  return (
    <section
      aria-label="Now playing"
      className="@container relative isolate order-1 flex min-h-[36rem] flex-col overflow-hidden rounded-lg border border-line-subtle lg:order-none lg:min-h-0 lg:[grid-area:now]"
    >
      {/* The cover tints the room: blurred and dimmed behind everything. */}
      <img
        src={coverUrl(song)}
        alt=""
        className="absolute inset-0 -z-10 size-full scale-125 object-cover opacity-30 blur-3xl"
      />
      <div className="absolute inset-0 -z-10 bg-linear-to-b from-surface-base/40 to-surface-base" />

      <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,2fr)_minmax(0,3fr)] items-center gap-6 py-6 pr-6 @3xl:gap-10 @3xl:pr-10">
        {/* Partly off the panel's edge, like a record half out of its sleeve. */}
        <DiscArt
          label={`${song.title} by ${song.artist}`}
          src={coverUrl(song)}
          playing={playing}
          className="-ml-[38%] w-[138%]"
        />
        <div className="grid min-w-0 gap-6">
          <div className="grid gap-2">
            <h1 className="font-display text-3xl leading-tight font-heavy text-balance @3xl:text-4xl">
              {song.title}
            </h1>
            <p className="text-lg text-fg-secondary">{song.artist}</p>
            <p className="flex items-center gap-2 text-sm text-fg-secondary">
              <span className="flex -space-x-1.5">
                {nowSinging.map((guest) => (
                  <Avatar key={guest.id} guest={guest} className="size-6 text-sm" />
                ))}
              </span>
              {nowSinging.map((guest) => guest.nickname).join(' and ')} singing
            </p>
          </div>
          <SongProgress key={restarts} playing={playing} />
          <div className="flex items-center gap-2">
            <Button
              size="icon"
              className="size-12"
              aria-label={playing ? 'Pause' : 'Play'}
              onClick={() => setPlaying(!playing)}
            >
              {playing ? <PauseIcon /> : <PlayIcon />}
            </Button>
            <Tooltip content="Restart song">
              <Button
                size="icon"
                variant="ghost"
                aria-label="Restart song"
                onClick={() => setRestarts(restarts + 1)}
              >
                <RestartIcon />
              </Button>
            </Tooltip>
          </div>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-x-8 gap-y-4 border-t border-line-subtle bg-surface-raised/85 px-6 py-5 backdrop-blur-md @lg:grid-cols-6">
        <Slider
          label="Key"
          className="@lg:col-span-3"
          min={-12}
          max={12}
          defaultValue={0}
          format={{ signDisplay: 'exceptZero' }}
        />
        <Slider
          label="Tempo"
          className="@lg:col-span-3"
          min={0.5}
          max={1.5}
          step={0.05}
          defaultValue={1}
          format={{ style: 'percent' }}
        />
        <Slider label="Lead vocal" disabled={!stems} defaultValue={1} {...gain} />
        <Slider label="Backing vocals" disabled={!stems} defaultValue={1} {...gain} />
        <Slider label="Instrumental" disabled={!stems} defaultValue={1} {...gain} />
        {!stems && (
          <p className="col-span-full text-sm text-fg-muted">
            Vocal and instrumental levels unlock once this song is split into stems.
          </p>
        )}
      </div>
    </section>
  );
}

const gain = {
  min: 0,
  max: 1,
  step: 0.01,
  format: { style: 'percent' },
  className: '@lg:col-span-2',
} as const;

/** Lyric preview and timeline; owns the clock so only this part re-renders every frame. */
function SongProgress({ playing }: { playing: boolean }) {
  const duration = nowPlaying.durationMs;
  const ms = useSimulatedClock(duration, playing);

  return (
    <div className="grid gap-4">
      <div
        className="grid min-h-[5.5rem] content-start gap-1"
        style={{ '--encore-lyric-modern-size': 'var(--encore-font-size-xl)' } as CSSProperties}
      >
        {visibleLines(lyrics.lines, ms).map(({ line, active }) => (
          <LyricLine
            key={line.id}
            theme="modern"
            text={line.text}
            singer={line.singer}
            active={active}
            progress={active ? lineProgress(line, ms) : 0}
          />
        ))}
      </div>
      <div className="flex items-center gap-3 text-xs text-fg-muted tabular-nums">
        <span>{formatTime(ms)}</span>
        {/* The times either side say the same thing in text. */}
        <div
          aria-hidden="true"
          className="h-1 flex-1 overflow-hidden rounded-full bg-fg-primary/15"
        >
          <div className="h-full bg-accent-solid" style={{ width: `${(ms / duration) * 100}%` }} />
        </div>
        <span>{formatTime(duration)}</span>
      </div>
    </div>
  );
}

function Queue({ items, onRemove }: { items: QueueItem[]; onRemove: (item: QueueItem) => void }) {
  return (
    <section
      aria-labelledby="queue-heading"
      className={cn(panel, 'order-3 lg:order-none lg:[grid-area:queue]')}
    >
      <div className="flex items-baseline justify-between p-4 pb-2">
        <h2 id="queue-heading" className="font-display text-lg font-bold">
          Up next
        </h2>
        <span className="text-sm text-fg-muted">
          {items.length} {items.length === 1 ? 'song' : 'songs'}
        </span>
      </div>
      {items.length === 0 ? (
        <p className="px-4 py-6 text-sm text-fg-secondary">
          The queue is empty. Add a song from the library, or let guests scan the code on the Stage.
        </p>
      ) : (
        <ol className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
          {items.map((item, index) => {
            const guest = guestById(item.guestId) ?? host;
            return (
              <li key={item.id} className="flex items-center gap-3 rounded-md p-2">
                <span className="w-4 text-center text-sm text-fg-muted tabular-nums">
                  {index + 1}
                </span>
                <div className="grid min-w-0 flex-1">
                  <span className="truncate font-semibold">{item.title}</span>
                  <span className="flex items-center gap-1.5 truncate text-sm text-fg-secondary">
                    <Avatar guest={guest} className="size-5 text-xs" />
                    <span className="truncate">
                      {item.singerName}
                      {item.keyShift !== 0 && (
                        <span className="text-fg-muted tabular-nums">
                          {`, key ${item.keyShift > 0 ? '+' : ''}${item.keyShift}`}
                        </span>
                      )}
                    </span>
                  </span>
                </div>
                <Tooltip content="Remove from queue">
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={`Remove ${item.title}`}
                    onClick={() => onRemove(item)}
                  >
                    <RemoveIcon className="size-4" />
                  </Button>
                </Tooltip>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}
