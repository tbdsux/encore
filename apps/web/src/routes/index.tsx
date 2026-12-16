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
import { type ReactNode, useEffect, useRef, useState } from 'react';

import {
  aiWorker,
  lyricsQuery,
  type OnlineCandidate,
  type OnlineMode,
  onlineSearchQuery,
  pitchQuery,
  resyncSong,
  saveLyricOffset,
  saveOffline,
  savedTitle,
  type SongFilter,
  songQuery,
  songSearchQuery,
  systemInfoQuery,
  videoUrl,
} from '../api';
import { CatalogPanel, SplitSync, withCode, workerProblem } from '../catalog';
import { Cdg, CDG_HEIGHT, CDG_WIDTH } from '../cdg';
import { Avatar, Countdown, Cover, itemCover, ServerStatus, STAGE_THEMES } from '../components';
import { ReviewSheet, useSongInStep } from '../fix';
import { HostLock, HostPinSetting } from '../host';
import {
  DownloadIcon,
  FolderIcon,
  NextIcon,
  PauseIcon,
  PhoneIcon,
  PlayIcon,
  PlusIcon,
  RemoveIcon,
  RestartIcon,
  ScreenIcon,
  SearchIcon,
} from '../icons';
import { searchLibrary } from '../mock';
import { usePlatform } from '../platform';
import {
  audioDelayRange,
  audioSource,
  countdownDots,
  formatTime,
  lineProgress,
  lineSpan,
  type Playback,
  setAudioDelay,
  shownSinger,
  storedAudioDelay,
  syncVideo,
  tempoRange,
  timedLines,
  unlockAudio,
  usePlayback,
  usePosition,
  visibleLines,
} from '../playback';
import {
  guestById,
  type QueueAdd,
  type QueueItem,
  type RoomHandle,
  updateRoomSettings,
  usePublishPlayback,
  useRoom,
} from '../room';
import { MAX_SCORE, useScore, useScoring } from '../score';

export const Route = createFileRoute('/')({ component: Controller });

/** Controller Console: the host's working tool (DESIGN.md, "The three surfaces"). */
function Controller() {
  const platform = usePlatform();
  const toast = useToast();
  const { data: server } = useQuery(systemInfoQuery);
  // The queue lives in the party room, so it outlives a reload and shows guests' requests.
  const room = useRoom('host');
  const { state, session, send } = room;
  const current = state?.current ?? undefined;
  const queue = state?.queue ?? [];
  const sent = (type: string, payload: unknown) => {
    if (send(type, payload)) return true;
    toast.add(
      server
        ? { title: 'Reconnecting to the party…', description: 'Try again in a moment.' }
        : { title: 'No Encore server', description: 'The demo library has no audio.' },
    );
    return false;
  };

  // Adding with nothing playing starts the song; the click also unlocks audio.
  const add = (request: QueueAdd, title: string, artist?: string) => {
    unlockAudio();
    if (!sent('queue.add', request)) return;
    toast.add({
      title: current ? 'Added to queue' : 'Playing now',
      description: artist ? `${title} by ${artist}` : title,
    });
  };
  const settings = useMutation({
    mutationFn: (body: Parameters<typeof updateRoomSettings>[1]) =>
      session
        ? updateRoomSettings(session, body)
        : Promise.reject(new Error('Not in the party yet.')),
    onError: (error) =>
      toast.add({ title: 'Couldn’t change the party’s settings', description: error.message }),
  });
  const remove = (item: QueueItem) => sent('queue.remove', { queueItemId: item.id });
  // A scored song stays on its score until the host moves on.
  const [score, setScore] = useState<number>();
  const next = () => {
    setScore(undefined);
    sent('playback.command', { action: 'next' });
  };

  return (
    <div className="flex min-h-dvh flex-col lg:h-dvh">
      <header className="flex flex-wrap items-center gap-x-6 gap-y-2 px-6 py-3">
        <span className="font-display text-2xl font-heavy tracking-tight">Encore</span>
        <ServerStatus />
        <HostLock room={room} />
        {state && room.room && (
          <div className="ml-auto flex flex-wrap items-center gap-3">
            <fieldset className="flex gap-1 rounded-full border border-line-subtle p-0.5">
              <legend className="sr-only">Stage theme</legend>
              {STAGE_THEMES.map(({ value, label }) => {
                const on = (settings.variables?.stageTheme ?? state.settings.stageTheme) === value;
                return (
                  <Button
                    key={value}
                    size="sm"
                    variant={on ? 'secondary' : 'ghost'}
                    aria-pressed={on}
                    onClick={() => settings.mutate({ stageTheme: value })}
                  >
                    {label}
                  </Button>
                );
              })}
            </fieldset>
            <Tooltip content={`Guests open ${room.room.joinUrl}, or scan the code on the Stage`}>
              <Button
                variant="ghost"
                size="sm"
                nativeButton={false}
                render={
                  <a
                    href={room.room.joinUrl}
                    target="_blank"
                    rel="noreferrer"
                    aria-label={`Guest remote, room ${room.room.code}`}
                  />
                }
              >
                <PhoneIcon className="size-4" />
                Guest remote
                <span className="font-semibold tracking-wide">{room.room.code}</span>
              </Button>
            </Tooltip>
            <Button variant="secondary" size="sm" onClick={platform.openStage}>
              <ScreenIcon className="size-4" />
              Open Stage
            </Button>
          </div>
        )}
      </header>
      {/* Tablet landscape: library over queue beside the player; wide screens: three columns. */}
      <main className="grid flex-1 gap-3 px-3 pb-3 lg:min-h-0 lg:grid-cols-[18rem_minmax(0,1fr)] lg:grid-rows-[minmax(0,3fr)_minmax(0,2fr)] lg:[grid-template-areas:'library_now'_'queue_now'] xl:grid-cols-[19rem_minmax(0,1fr)_20rem] xl:grid-rows-1 xl:[grid-template-areas:'library_now_queue']">
        <Library onAdd={add} />
        <NowPlaying
          item={current}
          room={room}
          score={score}
          hasNext={queue.length > 0}
          onNext={() => {
            unlockAudio();
            next();
          }}
          onEnded={(points) => (points === undefined ? next() : setScore(points))}
        />
        <Queue
          room={room}
          onRemove={remove}
          settings={
            state && (
              <>
                <Switch
                  label="Singers take turns"
                  className="px-4 pb-2"
                  checked={settings.variables?.fairRotation ?? state.settings.fairRotation}
                  onCheckedChange={(fairRotation) => settings.mutate({ fairRotation })}
                />
                <HostPinSetting session={session} enabled={state.settings.hostPinEnabled} />
              </>
            )
          }
        />
      </main>
    </div>
  );
}

const panel = 'flex min-h-0 flex-col rounded-lg border border-line-subtle bg-surface-raised';

type Scope = 'local' | 'online' | 'catalog';

function Library({
  onAdd,
}: {
  onAdd: (request: QueueAdd, title: string, artist?: string) => void;
}) {
  const { data: server } = useQuery(systemInfoQuery);
  const canSearchOnline = server?.capabilities.ytDlpAvailable ?? false;
  const [scope, setScope] = useState<Scope>('local');
  // Without a server only the demo library is left: no tabs to get back from the others.
  const tab: Scope = server ? scope : 'local';
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<SongFilter>({});
  const filtered = Object.values(filter).some((value) => value !== undefined);
  const [onlineQuery, setOnlineQuery] = useState('');
  // Karaoke videos first (plan §3.5): they sing along without any lyrics lookup.
  const [onlineMode, setOnlineMode] = useState<OnlineMode>('karaoke');
  const platform = usePlatform();
  const queryClient = useQueryClient();
  const toast = useToast();
  const chooseFolder = useMutation({
    mutationFn: async () => (await platform.chooseMusicFolder?.()) ?? null,
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: ['songs'] }),
        queryClient.invalidateQueries({ queryKey: systemInfoQuery.queryKey }),
      ]),
    onError: (error) =>
      toast.add({ title: 'Couldn’t scan that folder', description: error.message }),
  });
  const local = useQuery({
    ...songSearchQuery(query, filter),
    enabled: Boolean(server),
    placeholderData: keepPreviousData,
    // Songs show up as the scan finds them.
    refetchInterval: chooseFolder.isPending ? 2000 : false,
  });
  const online = useQuery(onlineSearchQuery(onlineQuery, onlineMode));
  // No server: the demo library, which has no audio.
  const songs = server ? (local.data ?? []) : searchLibrary(query);
  const search = useRef<HTMLInputElement>(null);
  const catalogSearch = useRef<HTMLInputElement>(null);
  const shortcut = navigator.userAgent.includes('Mac') ? '⌘K' : 'Ctrl K';
  const addSong = (song: Manifest) =>
    onAdd({ sourceType: 'local', songId: song.id }, song.title, song.artist);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        (tab === 'catalog' ? catalogSearch : search).current?.select();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [tab]);

  return (
    <section
      aria-labelledby="library-heading"
      className={cn(panel, 'order-2 lg:order-none lg:[grid-area:library]')}
    >
      <Tabs
        value={tab}
        onValueChange={(value: Scope) => setScope(value)}
        className="flex min-h-0 flex-1 flex-col"
      >
        <div className="grid gap-3 p-4 pb-2">
          <div className="flex flex-wrap items-center justify-between gap-3">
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
            {server && (
              <TabsList className="grid w-full auto-cols-fr grid-flow-col">
                <Tab value="local">Local</Tab>
                {canSearchOnline && <Tab value="online">Online</Tab>}
                <Tab value="catalog">Catalog</Tab>
              </TabsList>
            )}
          </div>
          <form
            // The Catalog tab has its own search and filters.
            hidden={tab === 'catalog'}
            className="relative"
            onSubmit={(event) => {
              event.preventDefault();
              if (tab === 'online') setOnlineQuery(query.trim());
            }}
          >
            <SearchIcon className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-fg-muted" />
            <input
              ref={search}
              type="search"
              aria-label={tab === 'online' ? 'Search online' : 'Search songs'}
              aria-keyshortcuts="Meta+K Control+K"
              placeholder={tab === 'online' ? 'Any song, then Enter' : 'Title, artist or lyrics'}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              className={cn(
                'h-10 w-full rounded-full border border-line-strong bg-surface-sunken pl-10 text-md placeholder:text-fg-muted',
                // Room for the shortcut hint; once typing, the clear button takes the edge.
                query ? 'pr-4' : 'pr-16',
                focusRing,
              )}
            />
            {!query && (
              <kbd className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 rounded-xs border border-line-strong px-1.5 font-sans text-xs text-fg-muted">
                {shortcut}
              </kbd>
            )}
          </form>
          {server && tab === 'local' && <FilterPills filter={filter} onChange={setFilter} />}
          {tab === 'online' && (
            <fieldset className="flex gap-1.5">
              <legend className="sr-only">Online results</legend>
              {ONLINE_MODES.map(({ value, label }) => (
                <button
                  key={value}
                  type="button"
                  aria-pressed={onlineMode === value}
                  onClick={() => setOnlineMode(value)}
                  className={pill(onlineMode === value)}
                >
                  {label}
                </button>
              ))}
            </fieldset>
          )}
        </div>
        <TabsPanel value="local" className="flex min-h-0 flex-1 flex-col pt-0">
          {songs.length > 0 ? (
            <SongList songs={songs} onAdd={addSong} />
          ) : (
            <div className="grid justify-items-start gap-3 px-4 py-6 text-sm text-fg-secondary">
              <p>
                {query
                  ? `Nothing matches “${query}”. Try part of a title or an artist’s name.`
                  : filtered
                    ? 'No songs match these filters.'
                    : local.isPending || chooseFolder.isPending
                      ? 'Loading your library…'
                      : platform.chooseMusicFolder
                        ? 'Your library is empty. Choose the folder your music is in.'
                        : 'Your library is empty. Start the server with ENCORE_LIBRARY_DIR set to a music folder.'}
              </p>
              {!query && !filtered && platform.chooseMusicFolder && !chooseFolder.isPending && (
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
                onAdd={(track) =>
                  onAdd(
                    { sourceType: 'online_live', onlineCandidate: track },
                    track.title,
                    track.channel,
                  )
                }
              />
            ) : (
              <p className="px-4 py-6 text-sm text-fg-secondary">
                {online.isFetching
                  ? `Searching online for “${onlineQuery}”…`
                  : online.error
                    ? online.error.message
                    : online.data
                      ? `Nothing found online for “${onlineQuery}”.`
                      : onlineMode === 'karaoke'
                        ? 'Search online for a karaoke video of any song. It loads when it starts.'
                        : 'Search online for any song. Its audio loads when it starts, with lyrics from LRCLIB.'}
              </p>
            )}
          </TabsPanel>
        )}
        {server && (
          // Kept mounted: its search and filters survive a look at another tab.
          <TabsPanel keepMounted value="catalog" className="flex min-h-0 flex-1 flex-col pt-0">
            <CatalogPanel
              searchRef={catalogSearch}
              onAdd={addSong}
              onChooseFolder={
                platform.chooseMusicFolder && !chooseFolder.isPending
                  ? () => chooseFolder.mutate()
                  : undefined
              }
            />
          </TabsPanel>
        )}
      </Tabs>
    </section>
  );
}

const pill = (on: boolean) =>
  cn(
    'shrink-0 rounded-full border px-3 py-1 text-sm transition-colors duration-(--encore-duration-fast)',
    on
      ? 'border-accent-solid bg-accent-solid text-fg-on-accent'
      : 'border-line-strong text-fg-secondary hover:bg-surface-overlay',
    focusRing,
  );

const ONLINE_MODES: { value: OnlineMode; label: string }[] = [
  { value: 'karaoke', label: 'Karaoke videos' },
  { value: 'original', label: 'Songs + lyrics' },
];

/** Quick filters for browsing without a song in mind (plan §3.5); one decade and one genre at a time. */
const PILLS: { label: string; key: keyof SongFilter; value: string | true }[] = [
  { label: 'Duets', key: 'duet', value: true },
  { label: '80s', key: 'decade', value: '1980s' },
  { label: '90s', key: 'decade', value: '1990s' },
  { label: '2000s', key: 'decade', value: '2000s' },
  { label: '2010s', key: 'decade', value: '2010s' },
  { label: 'Pop', key: 'genre', value: 'Pop' },
  { label: 'Rock', key: 'genre', value: 'Rock' },
  { label: 'J-Pop', key: 'genre', value: 'J-Pop' },
  { label: 'K-Pop', key: 'genre', value: 'K-Pop' },
];

function FilterPills({
  filter,
  onChange,
}: {
  filter: SongFilter;
  onChange: (filter: SongFilter) => void;
}) {
  return (
    <fieldset className="flex flex-wrap gap-1.5">
      <legend className="sr-only">Filters</legend>
      {PILLS.map(({ label, key, value }) => {
        const on = filter[key] === value;
        return (
          <button
            key={label}
            type="button"
            aria-pressed={on}
            onClick={() => onChange({ ...filter, [key]: on ? undefined : value })}
            className={pill(on)}
          >
            {label}
          </button>
        );
      })}
    </fieldset>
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
        <li key={song.id} className="flex items-center gap-1">
          <button type="button" onClick={() => onAdd(song)} className={cn(row, 'min-w-0')}>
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
          <SplitSync song={song} />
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

// Scrolls rather than clips when the window is too short for the song, controls and mixer.
const nowPanel =
  '@container relative isolate order-1 flex min-h-[36rem] flex-col overflow-x-hidden overflow-y-auto rounded-lg border border-line-subtle lg:order-none lg:min-h-0 lg:[grid-area:now]';

type NowPlayingProps = {
  item: QueueItem | undefined;
  room: RoomHandle;
  /** The song's score, once it ended scored. */
  score?: number;
  hasNext: boolean;
  onNext: () => void;
  /** The song finished; `points` is its score when the mic listened. */
  onEnded: (points: number | undefined) => void;
};

function NowPlaying({ item, score, ...props }: NowPlayingProps) {
  const singer = item && guestById(props.room.state, item.guestId);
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
  if (score !== undefined) {
    return (
      <section
        aria-label="Score"
        className={cn(
          nowPanel,
          'items-center justify-center gap-3 bg-surface-raised p-8 text-center',
        )}
      >
        <p className="flex items-center gap-2 text-fg-secondary">
          {singer && <Avatar guest={singer} className="size-6 text-sm" />}
          {item.singerName} sang {item.title}
        </p>
        <output aria-live="polite" className="grid">
          <span className="font-display text-5xl font-heavy tabular-nums">
            {score.toLocaleString()}
          </span>
          <span className="text-sm text-fg-muted">out of {MAX_SCORE.toLocaleString()}</span>
        </output>
        <Button className="mt-3" onClick={props.onNext}>
          {props.hasNext ? (
            <>
              <NextIcon />
              Next song
            </>
          ) : (
            'Done'
          )}
        </Button>
      </section>
    );
  }
  // Keyed by song, so each one loads fresh and key and tempo reset.
  return <Playing key={item.id} item={item} {...props} />;
}

function Playing({ item, room, hasNext, onNext, onEnded }: NowPlayingProps & { item: QueueItem }) {
  const { data: song, isFetchedAfterMount } = useQuery({
    ...songQuery(item.songId ?? ''),
    enabled: item.songId !== undefined,
  });
  // A library song waits for its manifest, fresh: it says whether the song plays from stems, and
  // a cached one may predate its split.
  const waiting = item.songId !== undefined && !isFetchedAfterMount;
  // The score is set up below, from the player: the song's end reads it through this ref.
  const points = useRef<() => number | undefined>(undefined);
  const playback = usePlayback(waiting ? undefined : audioSource(item, song), () =>
    onEnded(points.current?.()),
  );
  const { data: lyrics } = useQuery(lyricsQuery(item));
  const { data: pitch } = useQuery(pitchQuery(item));
  const { data: server } = useQuery(systemInfoQuery);
  const workerHint = server ? workerProblem(aiWorker(server)) : undefined;
  const split = song?.capabilities.hasThreeStems || song?.capabilities.hasTwoStems;
  const [key, setKey] = useState(item.keyShift);
  const [tempo, setTempo] = useState(1);
  const { player } = playback;
  useEffect(() => player?.setKey(key), [player, key]);
  useEffect(() => player?.setTempo(tempo), [player, tempo]);
  const toast = useToast();
  // Online tracks have no measured loudness: the player compresses them gently instead.
  const gainDb = song?.lufsGainDb;
  useEffect(() => player?.setLoudness(gainDb), [player, gainDb]);
  const karaokeVideo = item.onlineCandidate?.karaokeVideo ?? false;
  const video = song?.capabilities.hasVideo || karaokeVideo ? videoUrl(item) : undefined;
  // Karaoke videos show their own lyrics: ours would double them (plan §3.2, priority 3).
  const [videoLyricsSet, setVideoLyrics] = useState<boolean>();
  const videoLyrics =
    video !== undefined &&
    (videoLyricsSet ?? song?.capabilities.videoHasBurnedLyrics ?? karaokeVideo);
  // A library song's nudge lives in its manifest, so the reset after its AI job shows; an online
  // track's lasts while it plays.
  const [onlineOffset, setOnlineOffset] = useState(0);
  const offset = song?.lyricOffsetMs ?? onlineOffset;
  const [scoring, setScoring] = useScoring();
  const score = useScore(player, pitch, scoring, playback.canShift ? key : 0, offset);
  useEffect(() => {
    points.current = score.points;
  });
  const queryClient = useQueryClient();
  const resync = useMutation({
    mutationFn: ({ songId, ms }: { songId: string; ms: number }) => resyncSong(songId, ms),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: ['catalog'] }),
        queryClient.invalidateQueries({ queryKey: ['jobs'] }),
      ]),
    onError: (error) =>
      toast.add({ title: 'Couldn’t re-sync this song', description: error.message }),
  });
  // Downloaded bundles are the songs the server can split, word-sync and fix.
  const bundle = song?.source?.type === 'external_adapter' ? song : undefined;
  useSongInStep(item.songId, song?.assets.lyrics?.sha256, resync.reset);
  const nudge = (ms: number) => {
    const value = Math.min(maxOffsetMs, Math.max(-maxOffsetMs, offset + ms));
    resync.reset();
    if (!song) {
      setOnlineOffset(value);
      return;
    }
    queryClient.setQueryData(songQuery(song.id).queryKey, { ...song, lyricOffsetMs: value });
    saveLyricOffset(song.id, value).catch((cause: unknown) =>
      toast.add({
        title: 'Couldn’t save the lyric timing',
        description: cause instanceof Error ? cause.message : String(cause),
      }),
    );
  };
  // The room's clock: the Stage and the phones follow this player.
  usePublishPlayback(room.send, () => ({
    status: !player ? 'loading' : player.playing && player.moving ? 'playing' : 'paused',
    songId: item.songId ?? null,
    mediaPosMs: player?.positionMs ?? 0,
    tempo: playback.canShift ? tempo : 1,
    keyShift: playback.canShift ? key : 0,
    stemGains: {
      instrumental: playback.stems.instrumental ?? 1,
      backing: playback.stems.backing ?? 1,
      lead: playback.stems.lead ?? 1,
    },
    lyricOffsetMs: offset,
  }));
  const cover = itemCover(item);
  const singer = guestById(room.state, item.guestId);
  const save = useMutation({
    mutationFn: (track: OnlineCandidate) => saveOffline(track),
    onSuccess: (job) => {
      toast.add({ title: savedTitle(job), description: item.title });
      void queryClient.invalidateQueries({ queryKey: ['songs'] });
    },
    onError: (error) => toast.add({ title: 'Couldn’t save this song', description: error.message }),
  });
  const online = item.onlineCandidate;

  return (
    <section aria-label="Now playing" className={nowPanel}>
      {/* The cover tints the room: blurred and dimmed behind everything. Clipped here so the
          enlarged image doesn't make the panel scrollable. */}
      <div className="absolute inset-0 -z-10 overflow-hidden">
        <img src={cover} alt="" className="size-full scale-125 object-cover opacity-30 blur-3xl" />
      </div>
      <div className="absolute inset-0 -z-10 bg-linear-to-b from-surface-base/40 to-surface-base" />

      <div className="grid flex-1 grid-cols-[minmax(0,2fr)_minmax(0,3fr)] items-center gap-6 overflow-clip py-6 pr-6 @3xl:gap-10 @3xl:pr-10">
        {/* Partly off the panel's edge, like a record half out of its sleeve. */}
        {video && song?.assets.video?.mimeType === 'application/x-cdg' ? (
          <CdgScreen
            src={video}
            player={player}
            label={`${item.title} karaoke graphics`}
            className="bg-black ml-6 aspect-[3/2] w-[calc(100%-1.5rem)] rounded-md"
          />
        ) : video ? (
          <SongVideo
            src={video}
            player={player}
            tempo={playback.canShift ? tempo : 1}
            label={`${item.title} video`}
            className="bg-black ml-6 aspect-video w-[calc(100%-1.5rem)] rounded-md object-contain"
          />
        ) : (
          // Out of flow so the disc bleeds past the panel's edges instead of setting its height.
          <div className="relative self-stretch">
            <DiscArt
              label={item.artist ? `${item.title} by ${item.artist}` : item.title}
              src={cover}
              playing={playback.playing}
              className="absolute top-1/2 -left-[38%] w-[138%] -translate-y-1/2"
            />
          </div>
        )}
        <div className="grid min-w-0 gap-5">
          <div className="grid gap-2">
            <h1 className="font-display text-3xl leading-tight font-heavy text-balance @3xl:text-4xl">
              {item.title}
            </h1>
            {item.artist && <p className="text-lg text-fg-secondary">{item.artist}</p>}
            <p className="flex items-center gap-2 text-sm text-fg-secondary">
              {singer && <Avatar guest={singer} className="size-6 text-sm" />}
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
            {online && (
              <Button
                variant="secondary"
                size="sm"
                className="ml-auto"
                disabled={save.isPending || save.isSuccess}
                onClick={() => save.mutate(online)}
              >
                <DownloadIcon className="size-4" />
                {save.isSuccess ? 'Saved' : save.isPending ? 'Saving…' : 'Save offline'}
              </Button>
            )}
            {bundle && (
              <ReviewSheet
                songId={bundle.id}
                title={bundle.title}
                trigger={<Button variant="secondary" size="sm" className="ml-auto" />}
              >
                Fix lyrics…
              </ReviewSheet>
            )}
          </div>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-x-8 gap-y-4 border-t border-line-subtle bg-surface-raised/85 px-6 py-5 backdrop-blur-md @lg:grid-cols-6">
        <Slider
          label="Key"
          className="@lg:col-span-3"
          disabled={!playback.canShift}
          min={-12}
          max={12}
          value={key}
          onValueChange={(value) => setKey(value as number)}
          format={{ signDisplay: 'exceptZero' }}
        />
        <Slider
          label="Tempo"
          className="@lg:col-span-3"
          disabled={!playback.canShift}
          {...tempoRange}
          step={0.05}
          value={tempo}
          onValueChange={(value) => setTempo(value as number)}
          format={{ style: 'percent' }}
        />
        {!playback.canShift && (
          <p className="col-span-full text-sm text-fg-muted">
            Key and tempo need a secure (HTTPS) connection on this device.
          </p>
        )}
        <LyricTiming
          offsetMs={offset}
          onNudge={nudge}
          resync={
            bundle && split && offset !== 0
              ? {
                  run: () => resync.mutate({ songId: bundle.id, ms: offset }),
                  state: resync.isSuccess ? 'queued' : resync.isPending ? 'pending' : 'idle',
                }
              : undefined
          }
        />
        <AudioDelay />
        {pitch && (
          <div className="col-span-full grid gap-1">
            <Switch label="Score my singing" checked={scoring} onCheckedChange={setScoring} />
            {scoring && score.error && <p className="text-sm text-danger">{score.error}</p>}
          </div>
        )}
        {video && (
          <Switch
            label="Video has lyrics"
            className="col-span-full"
            checked={videoLyrics}
            onCheckedChange={setVideoLyrics}
          />
        )}
        {stemSliders.map(([stem, label]) => (
          <Slider
            key={stem}
            label={label}
            disabled={playback.stems[stem] === undefined}
            value={playback.stems[stem] ?? 1}
            onValueChange={(value) => playback.setStemGain(stem, value as number)}
            {...gain}
          />
        ))}
        {Object.keys(playback.stems).length === 0 && split && player && (
          <p className="col-span-full text-sm text-fg-muted">
            The stems did not load; playing the original mix.
          </p>
        )}
        {Object.keys(playback.stems).length === 0 && !split && (
          <div className="col-span-full flex items-center gap-3 text-sm text-fg-muted">
            <p className="flex-1">
              Vocal and instrumental levels unlock once this song is split into stems.
              {workerHint && <> {withCode(workerHint)}</>}
            </p>
            {song && <SplitSync song={song} />}
          </div>
        )}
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
      // moving, not playing: with an audio delay the sound starts later than play().
      if (ref.current) syncVideo(ref.current, player.positionMs, player.moving, tempo);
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

/** The CD+G graphics of an MP3+CDG song, drawn on the player's clock. */
function CdgScreen({
  src,
  player,
  label,
  className,
}: {
  src: string;
  player: Player | undefined;
  label: string;
  className?: string;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [cdg, setCdg] = useState<Cdg>();
  useEffect(() => {
    const abort = new AbortController();
    void fetch(src, { signal: abort.signal })
      .then((response) => (response.ok ? response.arrayBuffer() : undefined))
      .then((bytes) => bytes && setCdg(new Cdg(new Uint8Array(bytes))))
      .catch(() => {}); // aborted, or offline: the screen stays black
    return () => abort.abort();
  }, [src]);
  useEffect(() => {
    const context = canvas.current?.getContext('2d');
    if (!cdg || !player || !context) return;
    const image = context.createImageData(CDG_WIDTH, CDG_HEIGHT);
    let frame = requestAnimationFrame(function tick() {
      if (cdg.seek(player.positionMs)) {
        cdg.draw(image);
        context.putImageData(image, 0, 0);
      }
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [cdg, player]);
  return (
    <canvas
      ref={canvas}
      width={CDG_WIDTH}
      height={CDG_HEIGHT}
      className={cn('[image-rendering:pixelated]', className)}
    >
      {label}
    </canvas>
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

/**
 * Timing nudge for lyrics that run ahead of or behind the singer (plan §3.4). A nudged split song
 * offers `resync`: word sync again with the nudge, so the timing becomes part of the lyrics.
 */
function LyricTiming({
  offsetMs,
  onNudge,
  resync,
}: {
  offsetMs: number;
  onNudge: (ms: number) => void;
  resync?: { run: () => void; state: 'idle' | 'pending' | 'queued' };
}) {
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
        {resync && (
          <Button
            size="sm"
            variant="secondary"
            disabled={resync.state !== 'idle'}
            onClick={resync.run}
          >
            {resync.state === 'queued' ? 'Re-syncing…' : 'Re-sync with this timing'}
          </Button>
        )}
      </div>
    </fieldset>
  );
}

/** This device's audio delay, for speakers that play late; it holds for every song. */
function AudioDelay() {
  const [ms, setMs] = useState(storedAudioDelay);
  return (
    <div className="col-span-full grid gap-1">
      <Slider
        label="Audio delay"
        {...audioDelayRange}
        step={10}
        value={ms}
        onValueChange={(value) => {
          setMs(value as number);
          void setAudioDelay(value as number);
        }}
        format={{ style: 'unit', unit: 'millisecond' }}
      />
      <p className="text-sm text-fg-muted">
        Bluetooth and AirPlay speakers play late. If the lyrics run ahead on every song, set how
        late here, once for this device.
      </p>
    </div>
  );
}

const gain = {
  min: 0,
  max: 1,
  step: 0.01,
  format: { style: 'percent' },
  className: '@lg:col-span-2',
} as const;

/** The mixer's stem sliders; a two-stem song has no backing vocals. */
const stemSliders = [
  ['lead', 'Lead vocal'],
  ['backing', 'Backing vocals'],
  ['instrumental', 'Instrumental'],
] as const;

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
  const dots = lyrics && !plain ? countdownDots(lyrics.lines, lyricMs) : 0;

  return (
    <div className="grid gap-4">
      {/* Room for a hint row and three lines (leading-snug), so line changes don't shift the title. */}
      <div className="grid min-h-[calc(2.25rem+var(--encore-lyric-modern-size)*4.125)] content-start gap-2 [--encore-lyric-modern-size:var(--encore-font-size-2xl)] @5xl:[--encore-lyric-modern-size:var(--encore-font-size-3xl)]">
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
            ) : dots > 0 ? (
              <Countdown dots={dots} className="h-5 items-center text-sm" />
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
                singer={shownSinger(line, lyrics?.lines ?? [])}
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

function Queue({
  room,
  onRemove,
  settings,
}: {
  room: RoomHandle;
  onRemove: (item: QueueItem) => void;
  /** The party's settings, under the heading. */
  settings?: ReactNode;
}) {
  const items = room.state?.queue ?? [];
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
      {settings}
      {items.length === 0 ? (
        <p className="px-4 py-6 text-sm text-fg-secondary">
          {room.status === 'live'
            ? 'The queue is empty. Add a song from the library, or let guests scan the code on the Stage.'
            : room.status === 'connecting'
              ? 'Joining the party…'
              : room.status === 'pin'
                ? 'The party has a host PIN. Enter it to run the queue from here.'
                : 'The queue is empty. Add a song from the library.'}
        </p>
      ) : (
        <ol className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
          {items.map((item, index) => {
            const guest = guestById(room.state, item.guestId);
            return (
              <li key={item.id} className="flex items-center gap-3 rounded-md p-2">
                <span className="w-4 text-center text-sm text-fg-muted tabular-nums">
                  {index + 1}
                </span>
                <div className="grid min-w-0 flex-1">
                  <span className="truncate font-semibold">{item.title}</span>
                  <span className="flex items-center gap-1.5 truncate text-sm text-fg-secondary">
                    {guest && <Avatar guest={guest} className="size-5 text-xs" />}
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
