import type { Player } from '@encore/audio-web';
import type { Lyrics, Manifest } from '@encore/protocol';
import {
  Button,
  cn,
  DiscArt,
  focusRing,
  LyricLine,
  Slider,
  Switch,
  Tab,
  Tabs,
  TabsList,
  TabsPanel,
  Tooltip,
  useToast,
} from '@encore/ui';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { type CSSProperties, useEffect, useRef, useState } from 'react';

import {
  audioUrl,
  lyricsQuery,
  type OnlineCandidate,
  onlineSearchQuery,
  saveLyricOffset,
  songQuery,
  songSearchQuery,
  systemInfoQuery,
  videoUrl,
} from '../api';
import { Avatar, Cover, ServerStatus } from '../components';
import {
  FolderIcon,
  NextIcon,
  PauseIcon,
  PlayIcon,
  PlusIcon,
  RemoveIcon,
  RestartIcon,
  ScreenIcon,
  SearchIcon,
} from '../icons';
import {
  guestById,
  host,
  itemCover,
  type QueueItem,
  searchLibrary,
  toOnlineQueueItem,
  toQueueItem,
} from '../mock';
import { usePlatform } from '../platform';
import {
  formatTime,
  lineProgress,
  lineSpan,
  type Playback,
  syncVideo,
  tempoRange,
  timedLines,
  unlockAudio,
  usePlayback,
  usePosition,
  visibleLines,
} from '../playback';

export const Route = createFileRoute('/')({ component: Controller });

/** Controller Console: the host's working tool (DESIGN.md, "The three surfaces"). */
function Controller() {
  const platform = usePlatform();
  const toast = useToast();
  const [{ current, queue }, setState] = useState<{ current?: QueueItem; queue: QueueItem[] }>({
    queue: [],
  });

  // Adding with nothing playing starts the song; the click also unlocks audio.
  const add = (item: QueueItem) => {
    unlockAudio();
    setState((s) => (s.current ? { ...s, queue: [...s.queue, item] } : { ...s, current: item }));
    toast.add({
      title: current ? 'Added to queue' : 'Playing now',
      description: item.artist ? `${item.title} by ${item.artist}` : item.title,
    });
  };
  const remove = (item: QueueItem) =>
    setState((s) => ({ ...s, queue: s.queue.filter((i) => i !== item) }));
  const next = () => setState((s) => ({ current: s.queue[0], queue: s.queue.slice(1) }));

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
        <NowPlaying
          item={current}
          hasNext={queue.length > 0}
          onNext={() => {
            unlockAudio();
            next();
          }}
          onEnded={next}
        />
        <Queue items={queue} onRemove={remove} />
      </main>
    </div>
  );
}

const panel = 'flex min-h-0 flex-col rounded-lg border border-line-subtle bg-surface-raised';

type Scope = 'local' | 'online';

function Library({ onAdd }: { onAdd: (item: QueueItem) => void }) {
  const { data: server } = useQuery(systemInfoQuery);
  const canSearchOnline = server?.capabilities.ytDlpAvailable ?? false;
  const [scope, setScope] = useState<Scope>('local');
  const [query, setQuery] = useState('');
  const [onlineQuery, setOnlineQuery] = useState('');
  const platform = usePlatform();
  const queryClient = useQueryClient();
  const toast = useToast();
  const chooseFolder = useMutation({
    mutationFn: async () => (await platform.chooseMusicFolder?.()) ?? null,
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['songs'] }),
    onError: (error) =>
      toast.add({ title: 'Couldn’t scan that folder', description: error.message }),
  });
  const local = useQuery({
    ...songSearchQuery(query),
    enabled: Boolean(server),
    placeholderData: keepPreviousData,
    // Songs show up as the scan finds them.
    refetchInterval: chooseFolder.isPending ? 2000 : false,
  });
  const online = useQuery(onlineSearchQuery(onlineQuery));
  // No server: the demo library, which has no audio.
  const songs = server ? (local.data ?? []) : searchLibrary(query);
  const search = useRef<HTMLInputElement>(null);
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
      <Tabs
        value={scope}
        onValueChange={(value: Scope) => setScope(value)}
        className="flex min-h-0 flex-1 flex-col"
      >
        <div className="grid gap-3 p-4 pb-2">
          <div className="flex items-center justify-between gap-3">
            <h2 id="library-heading" className="font-display text-lg font-bold">
              Library
            </h2>
            {platform.chooseMusicFolder && (
              <Tooltip
                content={chooseFolder.isPending ? 'Scanning your music…' : 'Choose music folder'}
              >
                <Button
                  size="icon"
                  variant="ghost"
                  className="mr-auto size-8"
                  aria-label="Choose music folder"
                  disabled={chooseFolder.isPending}
                  onClick={() => chooseFolder.mutate()}
                >
                  <FolderIcon className="size-4" />
                </Button>
              </Tooltip>
            )}
            {canSearchOnline && (
              <TabsList>
                <Tab value="local">Local</Tab>
                <Tab value="online">Online</Tab>
              </TabsList>
            )}
          </div>
          <form
            className="relative"
            onSubmit={(event) => {
              event.preventDefault();
              if (scope === 'online') setOnlineQuery(query.trim());
            }}
          >
            <SearchIcon className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-fg-muted" />
            <input
              ref={search}
              type="search"
              aria-label={scope === 'online' ? 'Search online' : 'Search songs'}
              aria-keyshortcuts="Meta+K Control+K"
              placeholder={scope === 'online' ? 'Any song, then Enter' : 'Title, artist or lyrics'}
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
          </form>
        </div>
        <TabsPanel value="local" className="flex min-h-0 flex-1 flex-col pt-0">
          {songs.length > 0 ? (
            <SongList songs={songs} onAdd={(song) => onAdd(toQueueItem(song, host))} />
          ) : (
            <div className="grid justify-items-start gap-3 px-4 py-6 text-sm text-fg-secondary">
              <p>
                {query
                  ? `Nothing matches “${query}”. Try part of a title or an artist’s name.`
                  : local.isPending || chooseFolder.isPending
                    ? 'Loading your library…'
                    : platform.chooseMusicFolder
                      ? 'Your library is empty. Choose the folder your music is in.'
                      : 'Your library is empty. Start the server with ENCORE_LIBRARY_DIR set to a music folder.'}
              </p>
              {!query && platform.chooseMusicFolder && !chooseFolder.isPending && (
                <Button size="sm" variant="secondary" onClick={() => chooseFolder.mutate()}>
                  <FolderIcon className="size-4" />
                  Choose music folder
                </Button>
              )}
            </div>
          )}
        </TabsPanel>
        {canSearchOnline && (
          <TabsPanel value="online" className="flex min-h-0 flex-1 flex-col pt-0">
            {online.data?.length ? (
              <OnlineList
                tracks={online.data}
                onAdd={(track) => onAdd(toOnlineQueueItem(track, host))}
              />
            ) : (
              <p className="px-4 py-6 text-sm text-fg-secondary">
                {online.isFetching
                  ? `Searching online for “${onlineQuery}”…`
                  : online.error
                    ? online.error.message
                    : online.data
                      ? `Nothing found online for “${onlineQuery}”.`
                      : 'Search online for any song. Its audio loads when it starts, with lyrics from LRCLIB.'}
              </p>
            )}
          </TabsPanel>
        )}
      </Tabs>
    </section>
  );
}

const row = cn(
  'group flex w-full items-center gap-3 rounded-md p-2 text-left transition-colors duration-(--encore-duration-fast) hover:bg-surface-overlay',
  focusRing,
);

function SongList({ songs, onAdd }: { songs: Manifest[]; onAdd: (song: Manifest) => void }) {
  return (
    <ul className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
      {songs.map((song) => (
        <li key={song.id}>
          <button type="button" onClick={() => onAdd(song)} className={row}>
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
              {song.originalKey && (
                <span>
                  <span className="sr-only">, key </span>
                  {song.originalKey}
                </span>
              )}
            </span>
            <span className="sr-only">, add to queue</span>
            <PlusIcon className="size-4 text-fg-muted opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100" />
          </button>
        </li>
      ))}
    </ul>
  );
}

function OnlineList({
  tracks,
  onAdd,
}: {
  tracks: OnlineCandidate[];
  onAdd: (track: OnlineCandidate) => void;
}) {
  return (
    <ul className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
      {tracks.map((track) => (
        <li key={track.id}>
          <button type="button" onClick={() => onAdd(track)} className={row}>
            <img
              src={track.thumbnailUrl}
              alt=""
              className="aspect-video h-11 shrink-0 rounded-sm bg-surface-sunken object-cover"
            />
            <span className="grid min-w-0 flex-1">
              <span className="line-clamp-2 text-sm font-semibold">{track.title}</span>
              {track.channel && (
                <span className="truncate text-sm text-fg-secondary">
                  <span className="sr-only">, </span>
                  {track.channel}
                </span>
              )}
            </span>
            {track.durationMs !== undefined && (
              <span className="text-xs text-fg-muted tabular-nums">
                <span className="sr-only">, </span>
                {formatTime(track.durationMs)}
              </span>
            )}
            <span className="sr-only">, add to queue</span>
            <PlusIcon className="size-4 text-fg-muted opacity-0 transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100" />
          </button>
        </li>
      ))}
    </ul>
  );
}

const nowPanel =
  '@container relative isolate order-1 flex min-h-[36rem] flex-col overflow-hidden rounded-lg border border-line-subtle lg:order-none lg:min-h-0 lg:[grid-area:now]';

type NowPlayingProps = {
  item: QueueItem | undefined;
  hasNext: boolean;
  onNext: () => void;
  onEnded: () => void;
};

function NowPlaying({ item, ...props }: NowPlayingProps) {
  if (!item) {
    return (
      <section
        aria-label="Now playing"
        className={cn(
          nowPanel,
          'items-center justify-center gap-4 bg-surface-raised p-8 text-center',
        )}
      >
        <p className="font-display text-2xl font-bold">Nothing playing</p>
        <p className="max-w-sm text-fg-secondary">
          Pick a song from the library and it starts right away. Songs you add after that wait in
          the queue.
        </p>
        {props.hasNext && (
          <Button onClick={props.onNext}>
            <PlayIcon />
            Play next song
          </Button>
        )}
      </section>
    );
  }
  // Keyed by song, so each one loads fresh and key and tempo reset.
  return <Playing key={item.id} item={item} {...props} />;
}

function Playing({ item, hasNext, onNext, onEnded }: NowPlayingProps & { item: QueueItem }) {
  const playback = usePlayback(audioUrl(item), onEnded);
  const { data: lyrics } = useQuery(lyricsQuery(item));
  const [key, setKey] = useState(item.keyShift);
  const [tempo, setTempo] = useState(1);
  const { player } = playback;
  useEffect(() => player?.setKey(key), [player, key]);
  useEffect(() => player?.setTempo(tempo), [player, tempo]);
  const toast = useToast();
  const { data: song } = useQuery({
    ...songQuery(item.songId ?? ''),
    enabled: item.songId !== undefined,
  });
  // Online tracks have no measured loudness: the player compresses them gently instead.
  const gainDb = song?.lufsGainDb;
  useEffect(() => player?.setLoudness(gainDb), [player, gainDb]);
  const video = item.songId && song?.capabilities.hasVideo ? videoUrl(item.songId) : undefined;
  // Karaoke videos show their own lyrics: ours would double them (plan §3.2, priority 3).
  const [videoLyricsSet, setVideoLyrics] = useState<boolean>();
  const videoLyrics =
    video !== undefined && (videoLyricsSet ?? song?.capabilities.videoHasBurnedLyrics ?? false);
  const [nudged, setNudged] = useState<number>();
  const offset = nudged ?? song?.lyricOffsetMs ?? 0;
  // Library songs keep the nudge; an online track's lasts while it plays.
  const nudge = (ms: number) => {
    const value = Math.min(maxOffsetMs, Math.max(-maxOffsetMs, offset + ms));
    setNudged(value);
    if (item.songId) {
      saveLyricOffset(item.songId, value).catch((cause: unknown) =>
        toast.add({
          title: 'Couldn’t save the lyric timing',
          description: cause instanceof Error ? cause.message : String(cause),
        }),
      );
    }
  };
  const cover = itemCover(item);
  const singer = guestById(item.guestId) ?? host;

  return (
    <section aria-label="Now playing" className={nowPanel}>
      {/* The cover tints the room: blurred and dimmed behind everything. */}
      <img
        src={cover}
        alt=""
        className="absolute inset-0 -z-10 size-full scale-125 object-cover opacity-30 blur-3xl"
      />
      <div className="absolute inset-0 -z-10 bg-linear-to-b from-surface-base/40 to-surface-base" />

      <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,2fr)_minmax(0,3fr)] items-center gap-6 py-6 pr-6 @3xl:gap-10 @3xl:pr-10">
        {/* Partly off the panel's edge, like a record half out of its sleeve. */}
        {video ? (
          <SongVideo
            src={video}
            player={player}
            tempo={tempo}
            label={`${item.title} video`}
            className="bg-black ml-6 aspect-video w-[calc(100%-1.5rem)] rounded-md object-contain"
          />
        ) : (
          <DiscArt
            label={item.artist ? `${item.title} by ${item.artist}` : item.title}
            src={cover}
            playing={playback.playing}
            className="-ml-[38%] w-[138%]"
          />
        )}
        <div className="grid min-w-0 gap-6">
          <div className="grid gap-2">
            <h1 className="font-display text-3xl leading-tight font-heavy text-balance @3xl:text-4xl">
              {item.title}
            </h1>
            {item.artist && <p className="text-lg text-fg-secondary">{item.artist}</p>}
            <p className="flex items-center gap-2 text-sm text-fg-secondary">
              <Avatar guest={singer} className="size-6 text-sm" />
              {item.singerName} singing
            </p>
          </div>
          <SongProgress
            playback={playback}
            lyrics={lyrics}
            offsetMs={offset}
            videoLyrics={videoLyrics}
            online={Boolean(item.onlineCandidate)}
          />
          <div className="flex items-center gap-2">
            <Button
              size="icon"
              className="size-12"
              aria-label={playback.playing ? 'Pause' : 'Play'}
              disabled={!player}
              onClick={playback.toggle}
            >
              {playback.playing ? <PauseIcon /> : <PlayIcon />}
            </Button>
            <Tooltip content="Restart song">
              <Button
                size="icon"
                variant="ghost"
                aria-label="Restart song"
                disabled={!player}
                onClick={() => player?.seek(0)}
              >
                <RestartIcon />
              </Button>
            </Tooltip>
            <Tooltip content="Next song">
              <Button
                size="icon"
                variant="ghost"
                aria-label="Next song"
                disabled={!hasNext}
                onClick={onNext}
              >
                <NextIcon />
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
          value={key}
          onValueChange={(value) => setKey(value as number)}
          format={{ signDisplay: 'exceptZero' }}
        />
        <Slider
          label="Tempo"
          className="@lg:col-span-3"
          {...tempoRange}
          step={0.05}
          value={tempo}
          onValueChange={(value) => setTempo(value as number)}
          format={{ style: 'percent' }}
        />
        <LyricTiming offsetMs={offset} onNudge={nudge} />
        {video && (
          <Switch
            label="Video has lyrics"
            className="col-span-full"
            checked={videoLyrics}
            onCheckedChange={setVideoLyrics}
          />
        )}
        {/* shortcut: stems arrive with the AI worker (plan §4); every song is one track for now. */}
        <Slider label="Lead vocal" disabled defaultValue={1} {...gain} />
        <Slider label="Backing vocals" disabled defaultValue={1} {...gain} />
        <Slider label="Instrumental" disabled defaultValue={1} {...gain} />
        <p className="col-span-full text-sm text-fg-muted">
          Vocal and instrumental levels unlock once this song is split into stems.
        </p>
      </div>
    </section>
  );
}

/** A muted video that follows the player's clock, tempo and pauses. */
function SongVideo({
  src,
  player,
  tempo,
  label,
  className,
}: {
  src: string;
  player: Player | undefined;
  tempo: number;
  label: string;
  className?: string;
}) {
  const ref = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    if (!player) return;
    let frame = requestAnimationFrame(function tick() {
      if (ref.current) syncVideo(ref.current, player.positionMs, player.playing, tempo);
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [player, tempo]);
  return (
    <video
      ref={ref}
      src={src}
      muted
      playsInline
      preload="auto"
      aria-label={label}
      className={className}
    />
  );
}

/** The server's bound on a saved nudge (`maxLyricOffsetMs` in core/api). */
const maxOffsetMs = 60_000;

const NUDGES = [
  { ms: -500, text: '−0.5s', label: 'Lyrics half a second earlier' },
  { ms: -50, text: '−50ms', label: 'Lyrics 50 milliseconds earlier' },
  { ms: 50, text: '+50ms', label: 'Lyrics 50 milliseconds later' },
  { ms: 500, text: '+0.5s', label: 'Lyrics half a second later' },
];

/** Timing nudge for lyrics that run ahead of or behind the singer (plan §3.4). */
function LyricTiming({ offsetMs, onNudge }: { offsetMs: number; onNudge: (ms: number) => void }) {
  return (
    <fieldset className="col-span-full text-sm">
      {/* A float: a legend cannot be a flex item. */}
      <legend className="float-left mr-4 leading-8 text-fg-secondary">Lyric timing</legend>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <output aria-live="polite" className="font-semibold tabular-nums">
          {offsetMs === 0
            ? 'On time'
            : `${Math.abs(offsetMs) / 1000}s ${offsetMs > 0 ? 'later' : 'earlier'}`}
        </output>
        <div className="ml-auto flex gap-1">
          {NUDGES.map((nudge) => (
            <Tooltip key={nudge.ms} content={nudge.label}>
              <Button
                size="sm"
                variant="secondary"
                className="tabular-nums"
                aria-label={nudge.label}
                onClick={() => onNudge(nudge.ms)}
              >
                {nudge.text}
              </Button>
            </Tooltip>
          ))}
        </div>
      </div>
    </fieldset>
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
function SongProgress({
  playback,
  lyrics,
  offsetMs,
  videoLyrics,
  online,
}: {
  playback: Playback;
  lyrics: Lyrics | null | undefined;
  /** Lyric nudge: positive shows lyrics later. */
  offsetMs: number;
  /** The video shows the lyrics, so the text ones stay hidden. */
  videoLyrics: boolean;
  online: boolean;
}) {
  const ms = usePosition(playback.player);
  const lyricMs = ms - offsetMs;
  const duration = playback.player?.durationMs ?? 0;
  const status = playback.error
    ? `Couldn’t play this song: ${playback.error}`
    : !playback.player
      ? online
        ? 'Fetching the audio, this takes a few seconds…'
        : 'Loading the song…'
      : videoLyrics
        ? 'Sing along with the lyrics in the video.'
        : lyrics === null
          ? 'No lyrics found for this song.'
          : undefined;
  // Unsynced lyrics scroll at an even pace, each line lit whole: a sweep would claim a timing
  // nobody knows.
  const plain = lyrics?.timingGranularity === 'plain';
  const lines = visibleLines(lyrics ? timedLines(lyrics, duration) : [], lyricMs);
  // In intros and instrumental breaks only the next line shows: count down to it, so the wait
  // does not look stuck.
  const next = lines[0]?.active === false ? lines[0].line : undefined;
  const wait = next ? (lineSpan(next)?.[0] ?? lyricMs) - lyricMs : 0;

  return (
    <div className="grid gap-4">
      <div
        className="grid min-h-[5.5rem] content-start gap-1"
        style={{ '--encore-lyric-modern-size': 'var(--encore-font-size-xl)' } as CSSProperties}
      >
        {status ? (
          <output className={cn('block', playback.error ? 'text-danger' : 'text-fg-secondary')}>
            {status}
          </output>
        ) : (
          <>
            {plain ? (
              <p className="text-sm text-fg-muted">
                These lyrics aren’t synced: they scroll evenly.
              </p>
            ) : (
              wait > 3000 && (
                <p className="text-sm text-fg-muted tabular-nums">
                  Next line in {formatTime(wait + 999)}
                </p>
              )
            )}
            {lines.map(({ line, active }) => (
              <LyricLine
                key={line.id}
                theme="modern"
                text={line.text}
                singer={line.singer}
                active={active}
                progress={active ? (plain ? 1 : lineProgress(line, lyricMs)) : 0}
              />
            ))}
          </>
        )}
      </div>
      <div className="flex items-center gap-3 text-xs text-fg-muted tabular-nums">
        <span>{formatTime(ms)}</span>
        {/* The times either side say the same thing in text. */}
        <div
          aria-hidden="true"
          className="h-1 flex-1 overflow-hidden rounded-full bg-fg-primary/15"
        >
          <div
            className="h-full bg-accent-solid"
            style={{ width: `${duration ? (ms / duration) * 100 : 0}%` }}
          />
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
