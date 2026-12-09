import type { Manifest } from '@encore/protocol';
import { Button, cn, Dialog, DialogClose, DialogContent, focusRing, useToast } from '@encore/ui';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type Ref, useEffect, useRef, useState } from 'react';

import {
  addCatalogEntry,
  aiWorker,
  type AIWorker,
  cancelJob,
  cancelJobs,
  type CatalogEntry,
  type CatalogPack,
  catalogMoreQuery,
  catalogPacksQuery,
  catalogQuery,
  type CatalogStatus,
  createCatalogPack,
  deleteCatalogPack,
  exportUrl,
  fetchCatalogEntry,
  fetchCatalogPack,
  importCatalogPack,
  isActive,
  type Job,
  jobsQuery,
  renameCatalogPack,
  retryFailed,
  setInPack,
  songQuery,
  type SystemInfo,
  systemInfoQuery,
  upgradeNow,
} from './api';
import { ReviewSheet, SongOptions } from './fix';
import { DownloadIcon, FolderIcon, PlusIcon, SearchIcon } from './icons';
import { formatTime } from './playback';

/** Whether a catalog row offers Get: its song was never fetched, or the fetch found nothing or broke. */
const gettable = (status: CatalogStatus) =>
  status === 'new' || status === 'unavailable' || status === 'failed';

/** What a job does, for how long it takes: a re-sync is an `ai_upgrade` that reuses the song's stems. */
type Kind = Job['type'] | 'resync';
const kind = (job: Job): Kind => (job.resync ? 'resync' : job.type);

type Durations = Record<Kind, number>;

/** How long a split, a re-sync and a fetch take before any has finished. */
const GUESS: Durations = { ai_upgrade: 4 * 60_000, resync: 40_000, offline_download: 20_000 };

/**
 * How long a job of each kind takes: the mean run time of the last 5 done ones in `jobs` (newest
 * first), else a guess.
 */
export function jobDurations(jobs: Job[]): Durations {
  const took = { ...GUESS };
  for (const k of Object.keys(took) as Kind[]) {
    const runs = jobs
      .flatMap((j) =>
        kind(j) === k && j.status === 'done' && j.startedAt && j.finishedAt
          ? [Date.parse(j.finishedAt) - Date.parse(j.startedAt)]
          : [],
      )
      .slice(0, 5);
    if (runs.length > 0) took[k] = runs.reduce((a, b) => a + b) / runs.length;
  }
  return took;
}

/** How long a queued job takes: a fetch is followed by its song's split when the server splits songs. */
const jobTime = (k: Kind, took: Durations, splits: boolean) =>
  took[k] + (k === 'offline_download' && splits ? took.ai_upgrade : 0);

/** A rough length: `~20 s`, `~4 min`, `~2 h 45 min`. */
export function about(ms: number): string {
  const s = Math.round(ms / 1000);
  if (s < 60) return `~${s} s`;
  const min = Math.round(ms / 60_000);
  if (min < 60) return `~${min} min`;
  return `~${Math.floor(min / 60)} h${min % 60 ? ` ${min % 60} min` : ''}`;
}

/** How long a job started at `startedAt` has run of the `took` it takes: `1:50 of ~4 min`. */
export function progress(startedAt: string | undefined, took: number, now: number): string {
  if (!startedAt) return about(took);
  // Clamped: the server's clock may run ahead of this device's.
  const s = Math.max(0, Math.floor((now - Date.parse(startedAt)) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')} of ${about(took)}`;
}

/** The current time, every second while `tick`. */
function useNow(tick: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!tick) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [tick]);
  return now;
}

/** `value`, once it has stayed the same for `ms`. */
function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(timer);
  }, [value, ms]);
  return settled;
}

/**
 * What the job queue is doing, e.g. "Splitting SOS · 1:50 of ~4 min · 12 waiting (~55 min)" or
 * "Syncing SOS · 0:12 of ~40 s"; `undefined` when it is idle. `title` names a job's song; `splits`
 * says fetched songs get split.
 */
export function queueSummary(
  jobs: Job[],
  title: (job: Job) => string,
  now: number,
  splits: boolean,
): string | undefined {
  const took = jobDurations(jobs);
  const parts = jobs
    .filter((j) => j.status === 'running')
    .map((j) =>
      j.type === 'ai_upgrade'
        ? `${j.resync ? 'Syncing' : 'Splitting'} ${title(j)} · ${progress(j.startedAt, took[kind(j)], now)}`
        : `Getting ${title(j)}…`,
    );
  const waiting = jobs.filter((j) => j.status === 'queued');
  if (waiting.length > 0) {
    const ms = waiting.reduce((sum, j) => sum + jobTime(kind(j), took, splits), 0);
    parts.push(`${waiting.length} waiting (${about(ms)})`);
  }
  return parts.length > 0 ? parts.join(' · ') : undefined;
}

/**
 * Failed jobs that Retry failed queues again: those still the newest job of their type for their
 * catalog entry or song (`jobs` newest first), as the server picks them.
 */
export function retryable(jobs: Job[]): number {
  const seen = new Set<string>();
  return jobs.filter((j) => {
    const key = `${j.type} ${j.catalogId || j.songId}`;
    const newest = !seen.has(key);
    seen.add(key);
    return newest && j.status === 'failed';
  }).length;
}

/** A catalog entry's queued or running job in `jobs`: its fetch, else its song's split. */
export const entryJob = (entry: CatalogEntry, jobs: Job[]) =>
  jobs.find((j) => isActive(j) && j.type === 'offline_download' && j.catalogId === entry.id) ??
  jobs.find(
    (j) =>
      isActive(j) &&
      j.type === 'ai_upgrade' &&
      entry.songId !== undefined &&
      j.songId === entry.songId,
  );

/**
 * What the server is doing with a catalog row's song: "Waiting (3 ahead)", "Fetching…",
 * "Splitting… 1:50 of ~4 min" or, for a `resync`, "Syncing words… 0:12 of ~40 s"; `undefined` when
 * nothing. `took` is how long that split or re-sync takes.
 */
export function rowStatus(
  entry: CatalogEntry,
  took: number,
  now: number,
  resync = false,
): string | undefined {
  const job = entry.job;
  if (job?.status === 'queued') return job.ahead > 0 ? `Waiting (${job.ahead} ahead)` : 'Waiting';
  switch (entry.status) {
    case 'queued':
      return 'Queued'; // a server too old to report the job
    case 'fetching':
      return 'Fetching…';
    case 'upgrading':
      return `${resync ? 'Syncing words…' : 'Splitting…'} ${progress(job?.startedAt, took, now)}`;
    default:
      return undefined;
  }
}

/** A row's {@link rowStatus}, its time ticking while the job runs. `job` is its job in the queue. */
function RowStatus({ entry, job, took }: { entry: CatalogEntry; job?: Job; took: Durations }) {
  const now = useNow(entry.job?.status === 'running');
  const resync = job?.resync === true;
  const label = rowStatus(entry, took[resync ? 'resync' : 'ai_upgrade'], now, resync);
  return label ? <span className="text-xs text-fg-muted">{label}</span> : null;
}

/** The {@link queueSummary}, its time ticking while a job runs. */
function QueueSummary(props: { jobs: Job[]; title: (job: Job) => string; splits: boolean }) {
  const now = useNow(props.jobs.some((j) => j.status === 'running'));
  return (
    <span className="min-w-0 flex-1 text-fg-secondary">
      {queueSummary(props.jobs, props.title, now, props.splits)}
    </span>
  );
}

/** Asks before getting a pack: how many of its songs it gets, and about how long that takes. */
function GetPackDialog({
  pack,
  open,
  time,
  onGet,
}: {
  pack: CatalogPack;
  open: boolean;
  /** How long getting one song takes. */
  time: number;
  onGet: () => void;
}) {
  const entries = useQuery({ ...catalogQuery({ pack: pack.id }), enabled: open });
  const count = entries.data?.filter((entry) => gettable(entry.status)).length;
  return (
    <DialogContent
      title={`Get ${pack.title}?`}
      description={
        count === undefined
          ? 'Counting its songs…'
          : count === 0
            ? 'Every song in it is already in your library or queued.'
            : `${count} ${count === 1 ? 'song' : 'songs'}, ${about(count * time)} to get.`
      }
    >
      <div className="flex justify-end gap-2">
        <DialogClose render={<Button variant="ghost" />}>Cancel</DialogClose>
        <DialogClose render={<Button />} disabled={!count} onClick={onGet}>
          Get
        </DialogClose>
      </div>
    </DialogContent>
  );
}

/**
 * Asks for a pack title, then makes a pack of the user's own with it, or renames `pack`, and
 * hands the pack to `onDone`.
 */
function PackTitleDialog({
  pack,
  onDone,
}: {
  pack?: CatalogPack;
  onDone: (pack: CatalogPack) => void;
}) {
  const [title, setTitle] = useState(pack?.title ?? '');
  const toast = useToast();
  const make = useMutation({
    mutationFn: () =>
      pack ? renameCatalogPack(pack.id, title.trim()) : createCatalogPack(title.trim()),
    onSuccess: onDone,
    onError: (error) =>
      toast.add({
        title: pack ? 'Couldn’t rename this pack' : 'Couldn’t make this pack',
        description: error.message,
      }),
  });
  return (
    <DialogContent
      title={pack ? `Rename ${pack.title}` : 'New pack'}
      description={pack ? undefined : 'Name it, then put catalog songs in it.'}
    >
      <form
        className="grid gap-3"
        onSubmit={(event) => {
          event.preventDefault();
          make.mutate();
        }}
      >
        <input
          type="text"
          aria-label="Pack title"
          placeholder="Friday night"
          maxLength={60}
          value={title}
          onChange={(event) => setTitle(event.target.value)}
          className={cn(
            'h-10 w-full rounded-full border border-line-strong bg-surface-sunken px-4 text-md placeholder:text-fg-muted',
            focusRing,
          )}
        />
        <div className="flex justify-end gap-2">
          <DialogClose render={<Button variant="ghost" />}>Cancel</DialogClose>
          <Button type="submit" disabled={!title.trim() || make.isPending}>
            {pack ? 'Rename' : 'Make pack'}
          </Button>
        </div>
      </form>
    </DialogContent>
  );
}

/** The packs the user made, each a toggle that puts `entry` in it or takes it out. */
function PacksDialog({
  entry,
  packs,
  onChange,
}: {
  entry: CatalogEntry;
  packs: CatalogPack[];
  onChange: () => Promise<unknown>;
}) {
  const [inPacks, setInPacks] = useState(() => new Set(entry.packs));
  const toast = useToast();
  const toggle = useMutation({
    mutationFn: ({ pack, on }: { pack: string; on: boolean }) => setInPack(pack, entry.id, on),
    onSuccess: (_, { pack, on }) =>
      setInPacks((was) => {
        const next = new Set(was);
        if (on) next.add(pack);
        else next.delete(pack);
        return next;
      }),
    // Not awaited: the next toggle need not wait for the lists to reload.
    onSettled: () => void onChange(),
    onError: (error) =>
      toast.add({ title: 'Couldn’t change the pack', description: error.message }),
  });
  return (
    <DialogContent title={entry.title} description="Pick the packs of yours this song is in.">
      <div className="flex flex-wrap gap-1.5">
        {packs.map((p) => {
          const on = inPacks.has(p.id);
          return (
            <button
              key={p.id}
              type="button"
              aria-pressed={on}
              disabled={toggle.isPending}
              onClick={() => toggle.mutate({ pack: p.id, on: !on })}
              className={pill(on)}
            >
              {p.title}
            </button>
          );
        })}
      </div>
    </DialogContent>
  );
}

/** Asks before deleting a pack the user made. */
function DeletePackDialog({ pack, onDelete }: { pack: CatalogPack; onDelete: () => void }) {
  return (
    <DialogContent
      title={`Delete ${pack.title}?`}
      description="Its songs stay in your library and in their other packs."
    >
      <div className="flex justify-end gap-2">
        <DialogClose render={<Button variant="ghost" />}>Cancel</DialogClose>
        <DialogClose render={<Button />} onClick={onDelete}>
          Delete
        </DialogClose>
      </div>
    </DialogContent>
  );
}

/** The badges a catalog row shows. */
export function entryBadges(entry: CatalogEntry): string[] {
  const caps = entry.capabilities;
  return [
    entry.duet && 'Duet',
    (caps?.hasThreeStems || caps?.hasTwoStems) && 'Stems',
    caps?.hasWordSync && 'Word sync',
    entry.status === 'needs_review' && 'Needs review',
  ].filter((badge): badge is string => Boolean(badge));
}

/**
 * Notes each entry's song and status in `seen` and returns the songs of entries whose status
 * changed since: fetched, split or word-synced, so what the library holds of them is stale.
 */
export function changedSongs(seen: Map<string, string>, entries: CatalogEntry[]): string[] {
  const changed: string[] = [];
  for (const { id, songId, status } of entries) {
    const before = seen.get(id);
    seen.set(id, `${songId} ${status}`);
    if (songId && before !== undefined && before !== `${songId} ${status}`) changed.push(songId);
  }
  return changed;
}

const INSTALL_WORKER = 'Install the AI worker: `bun run worker:install`, then restart Encore.';
const NO_YT_DLP = 'Install yt-dlp to get songs: `brew install yt-dlp`.';

/** What keeps the AI worker from splitting songs, with the fix; `undefined` when it is ready. */
export function workerProblem(ai: AIWorker): string | undefined {
  switch (ai.state) {
    case 'off':
      return `Stems and word sync are off. ${INSTALL_WORKER}`;
    case 'checking':
      return 'Checking the AI worker…';
    case 'broken':
      return `${ai.error ?? 'The AI worker failed its check.'} ${INSTALL_WORKER}`;
    case 'ready':
      return undefined;
  }
}

/** Shows the `backticked` commands of a notice as code. */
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

/**
 * What the server lacks to get, split and save songs, each with its fix. When all is well, only a
 * small line: the AI worker's device and the yt-dlp version.
 */
function ServerNotice({ info, onChooseFolder }: { info: SystemInfo; onChooseFolder?: () => void }) {
  const ai = aiWorker(info);
  const problem = workerProblem(ai);
  const quiet = [
    ai.state === 'ready' && `AI ready${ai.device ? ` (${ai.device.toUpperCase()})` : ''}`,
    info.ytDlpVersion && `yt-dlp ${info.ytDlpVersion}`,
  ].filter(Boolean);
  const lines = [
    problem ?? (ai.modelsMissing && 'The first song downloads the AI models (about 2.8 GB).'),
    !info.capabilities.ytDlpAvailable && NO_YT_DLP,
  ].filter((line): line is string => Boolean(line));
  const noFolder = info.musicFolder === false;
  return (
    <output className="grid gap-1 px-4 pb-2 text-sm text-fg-secondary">
      {lines.map((line) => (
        <span key={line}>{withCode(line)}</span>
      ))}
      {noFolder && (
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
          Choose a music folder: catalog songs are saved into it.
          {onChooseFolder && (
            <Button size="sm" variant="secondary" onClick={onChooseFolder}>
              <FolderIcon className="size-4" />
              Choose folder
            </Button>
          )}
        </span>
      )}
      {quiet.length > 0 && <span className="text-xs text-fg-muted">{quiet.join(' · ')}</span>}
    </output>
  );
}

/**
 * 'Split & sync' for a downloaded library song the AI worker has not split, while the server has
 * a worker; reads "Queued" once the server takes it.
 */
export function SplitSync({ song }: { song: Manifest }) {
  const { data: server } = useQuery(systemInfoQuery);
  const toast = useToast();
  const upgrade = useMutation({
    mutationFn: () => upgradeNow(song.id),
    onError: (error) =>
      toast.add({ title: 'Couldn’t split this song', description: error.message }),
  });
  const caps = song.capabilities;
  if (
    !server ||
    aiWorker(server).state === 'off' ||
    song.source?.type !== 'external_adapter' ||
    caps.hasThreeStems ||
    caps.hasTwoStems ||
    caps.hasVideo
  ) {
    return null;
  }
  if (upgrade.isSuccess) return <span className="shrink-0 text-xs text-fg-muted">Queued</span>;
  return (
    <Button
      size="sm"
      variant="ghost"
      aria-label={`Split & sync ${song.title}`}
      disabled={upgrade.isPending}
      onClick={() => upgrade.mutate()}
    >
      Split & sync
    </Button>
  );
}

const STATUS_FILTERS: { label: string; value?: CatalogStatus }[] = [
  { label: 'All' },
  { label: 'Ready', value: 'ready' },
  { label: 'Needs review', value: 'needs_review' },
];

// Same pill and badge as the Library's filters and SongList in routes/index.tsx.
const pill = (on: boolean) =>
  cn(
    'shrink-0 rounded-full border px-3 py-1 text-sm transition-colors duration-(--encore-duration-fast)',
    on
      ? 'border-accent-solid bg-accent-solid text-fg-on-accent'
      : 'border-line-strong text-fg-secondary hover:bg-surface-overlay',
    focusRing,
  );
const badge = 'shrink-0 rounded-xs border border-line-strong px-1 text-xs';
const row =
  'flex items-center gap-3 rounded-md p-2 transition-colors duration-(--encore-duration-fast) hover:bg-surface-overlay';

/**
 * Songs LRCLIB has synced lyrics for that match `q`, beyond the catalog. Get adds one to the
 * catalog, and to `pack` (one the user made) when set, and fetches it (`onGot`); one the catalog
 * already has offers to show its entry (`onShow`). `noGet` says why nothing can be fetched.
 */
function MoreSongs({
  q,
  pack,
  noGet,
  onShow,
  onGot,
}: {
  q: string;
  pack?: string;
  noGet?: string;
  onShow: (title: string) => void;
  onGot: (entry: CatalogEntry) => void;
}) {
  const more = useQuery({ ...catalogMoreQuery(q), placeholderData: keepPreviousData });
  const toast = useToast();
  const get = useMutation({
    mutationFn: async (lrclibId: string) => {
      const entry = await addCatalogEntry(lrclibId);
      if (pack) await setInPack(pack, entry.id, true);
      // Adding a song the catalog already had does not fetch it.
      if (gettable(entry.status)) await fetchCatalogEntry(entry.id);
      return entry;
    },
    onSuccess: onGot,
    onError: (error) => toast.add({ title: 'Couldn’t get this song', description: error.message }),
  });
  const results = more.data ?? [];
  return (
    <section aria-labelledby="catalog-more-heading" className="pt-4">
      <h3 id="catalog-more-heading" className="px-2 pb-1 text-sm font-semibold text-fg-secondary">
        More songs (LRCLIB)
      </h3>
      {results.length > 0 ? (
        <ul>
          {results.map((song) => (
            <li key={song.lrclibId} className={row}>
              <span className="grid min-w-0 flex-1 gap-0.5">
                <span className="truncate font-semibold">{song.title}</span>
                <span className="truncate text-sm text-fg-secondary">
                  <span className="sr-only">, </span>
                  {song.artist} · {formatTime(song.durationMs)}
                </span>
                {song.hasWordSync && (
                  <span className="flex text-fg-secondary">
                    <span className={badge}>
                      <span className="sr-only">, </span>
                      Words
                    </span>
                  </span>
                )}
              </span>
              {song.catalogId ? (
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={`In catalog: show ${song.title}`}
                  onClick={() => onShow(song.title)}
                >
                  In catalog
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="secondary"
                  aria-label={`Get ${song.title} by ${song.artist}`}
                  className={noGet ? 'data-disabled:pointer-events-auto' : undefined}
                  title={noGet}
                  disabled={
                    noGet !== undefined || (get.isPending && get.variables === song.lrclibId)
                  }
                  onClick={() => get.mutate(song.lrclibId)}
                >
                  <DownloadIcon className="size-4" />
                  Get
                </Button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="px-2 py-2 text-sm text-fg-secondary">
          {more.isPending
            ? 'Searching LRCLIB…'
            : more.error
              ? more.error.message
              : `LRCLIB has no synced lyrics for “${q}”.`}
        </p>
      )}
    </section>
  );
}

/**
 * The song catalog: browse curated packs, Get songs into the library, Add fetched ones to the
 * queue. `searchRef` points at its search field; `onChooseFolder` picks the music folder.
 */
export function CatalogPanel({
  onAdd,
  searchRef,
  onChooseFolder,
}: {
  onAdd: (song: Manifest) => void;
  searchRef?: Ref<HTMLInputElement>;
  onChooseFolder?: () => void;
}) {
  const [query, setQuery] = useState('');
  const [chosenPack, setPack] = useState<string>();
  const [status, setStatus] = useState<CatalogStatus>();
  // LRCLIB is searched once typing pauses.
  const moreQuery = useDebounced(query.trim(), 300);
  const scroller = useRef<HTMLDivElement>(null);
  /** Lists the catalog entry titled `title`: searches for it without filters, from the top. */
  const show = (title: string) => {
    setQuery(title);
    setPack(undefined);
    setStatus(undefined);
    if (scroller.current) scroller.current.scrollTop = 0;
  };
  const packs = useQuery(catalogPacksQuery);
  // A pack that went (deleted, or My songs emptied) shows All again.
  const pack = packs.data?.some((p) => p.id === chosenPack) === false ? undefined : chosenPack;
  const entries = useQuery({
    ...catalogQuery({ q: query, pack, status }),
    placeholderData: keepPreviousData,
  });
  const { data: server } = useQuery(systemInfoQuery);
  // A broken worker still takes upgrades: they wait for it.
  const canUpgrade = server ? aiWorker(server).state !== 'off' : false;
  // Without yt-dlp nothing can be fetched: Get and Get pack say why in their title.
  const noGet =
    server?.capabilities.ytDlpAvailable === false ? NO_YT_DLP.replaceAll('`', '') : undefined;
  // A disabled Button takes no pointer events, which would hide that title.
  const blocked = noGet ? 'data-disabled:pointer-events-auto' : undefined;
  const queryClient = useQueryClient();
  const toast = useToast();
  const failed = (title: string) => (error: Error) =>
    toast.add({ title, description: error.message });
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ['catalog'] }),
      queryClient.invalidateQueries({ queryKey: jobsQuery.queryKey }),
    ]);
  const jobs = useQuery(jobsQuery).data ?? [];
  const took = jobDurations(jobs);
  const retryN = retryable(jobs);
  // The strip names a split by its song, a fetch by its catalog entry in any list loaded.
  const splitting = jobs.find((j) => j.status === 'running' && j.type === 'ai_upgrade')?.songId;
  const splitSong = useQuery({ ...songQuery(splitting ?? ''), enabled: splitting !== undefined });
  const jobTitle = (job: Job) => {
    if (job.type === 'ai_upgrade') {
      return splitSong.data && splitSong.data.id === job.songId ? splitSong.data.title : 'a song';
    }
    const loaded = queryClient.getQueriesData<CatalogEntry[]>({ queryKey: ['catalog', 'entries'] });
    const entry = loaded.flatMap(([, data]) => data ?? []).find((e) => e.id === job.catalogId);
    return entry?.title ?? 'a song';
  };
  const [confirmPack, setConfirmPack] = useState(false);
  // The title dialog: making a pack, or renaming the one shown.
  const [titling, setTitling] = useState<'new' | 'rename'>();
  const importFile = useRef<HTMLInputElement>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [packsFor, setPacksFor] = useState<CatalogEntry>();
  // Songs the catalog fetches and upgrades change the library: refresh what the app holds of them.
  const seen = useRef(new Map<string, string>());
  useEffect(() => {
    const changed = changedSongs(seen.current, entries.data ?? []);
    if (changed.length === 0) return;
    void queryClient.invalidateQueries({ queryKey: ['songs', 'search'] });
    for (const id of changed) {
      void queryClient.invalidateQueries({ queryKey: ['songs', id] });
      void queryClient.invalidateQueries({ queryKey: ['lyrics', id] });
    }
  }, [entries.data, queryClient]);

  const get = useMutation({
    mutationFn: (id: string) => fetchCatalogEntry(id),
    onSettled: refresh,
    onError: failed('Couldn’t get this song'),
  });
  const getPack = useMutation({
    mutationFn: (id: string) => fetchCatalogPack(id),
    onSettled: refresh,
    onSuccess: (queued) =>
      toast.add({
        title: 'Getting the pack',
        description: queued.length
          ? `${queued.length} ${queued.length === 1 ? 'song' : 'songs'} queued.`
          : 'Every song in it is already in your library or queued.',
      }),
    onError: failed('Couldn’t get this pack'),
  });
  const upgrade = useMutation({
    mutationFn: (songId: string) => upgradeNow(songId),
    onSettled: refresh,
    onError: failed('Couldn’t split this song'),
  });
  const cancel = useMutation({
    mutationFn: (id: string) => cancelJob(id),
    onSettled: refresh,
    onError: failed('Couldn’t cancel this song'),
  });
  const stopAll = useMutation({
    mutationFn: () => cancelJobs(),
    onSettled: refresh,
    onError: failed('Couldn’t stop the jobs'),
  });
  const retry = useMutation({
    mutationFn: () => retryFailed(),
    onSettled: refresh,
    onError: failed('Couldn’t retry the failed jobs'),
  });
  /** Shows a pack of the user's just made, renamed or imported, listed before the packs reload. */
  const showPack = (made: CatalogPack) => {
    queryClient.setQueryData(catalogPacksQuery.queryKey, (was = []) =>
      was.some((p) => p.id === made.id)
        ? was.map((p) => (p.id === made.id ? made : p))
        : [...was, made],
    );
    setPack(made.id);
    void refresh();
  };
  const importPack = useMutation({
    mutationFn: async (file: File) => importCatalogPack(await file.text()),
    onSuccess: (made) => {
      showPack(made);
      toast.add({
        title: `Imported ${made.title}`,
        description: `${made.count} ${made.count === 1 ? 'song' : 'songs'}`,
      });
    },
    onError: failed('Couldn’t import this pack'),
  });
  const remove = useMutation({
    mutationFn: ({ from, id }: { from: string; id: string }) => setInPack(from, id, false),
    onSettled: refresh,
    onError: failed('Couldn’t remove this song'),
  });
  const deletePack = useMutation({
    mutationFn: (id: string) => deleteCatalogPack(id),
    onSuccess: () => setPack(undefined),
    onSettled: refresh,
    onError: failed('Couldn’t delete this pack'),
  });
  const add = useMutation({
    mutationFn: (songId: string) => queryClient.fetchQuery(songQuery(songId)),
    onSuccess: onAdd,
    onError: failed('Couldn’t add this song'),
  });

  const list = entries.data ?? [];
  const filtered = pack !== undefined || status !== undefined;
  const packInfo = packs.data?.find((p) => p.id === pack);
  const userPacks = packs.data?.filter((p) => p.user) ?? [];
  const userPack = packInfo?.user ? packInfo : undefined;
  // Packs whose songs the user can take out: those they made, and My songs.
  const ownPack = userPack ?? (packInfo?.id === 'mine' ? packInfo : undefined);

  return (
    // In a short panel the controls scroll away so the list keeps a usable height.
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
      {(jobs.some(isActive) || retryN > 0) && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 pb-2 text-sm">
          <QueueSummary jobs={jobs} title={jobTitle} splits={canUpgrade} />
          {jobs.some(isActive) && (
            <Button
              size="sm"
              variant="secondary"
              disabled={stopAll.isPending}
              onClick={() => stopAll.mutate()}
            >
              Stop all
            </Button>
          )}
          {retryN > 0 && (
            <Button
              size="sm"
              variant="secondary"
              disabled={retry.isPending}
              onClick={() => retry.mutate()}
            >
              Retry failed ({retryN})
            </Button>
          )}
        </div>
      )}
      {server && <ServerNotice info={server} onChooseFolder={onChooseFolder} />}
      <div className="grid gap-3 px-4 pb-2">
        <div className="relative">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-fg-muted" />
          <input
            ref={searchRef}
            type="search"
            aria-label="Search the catalog"
            placeholder="Title or artist"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className={cn(
              'h-10 w-full rounded-full border border-line-strong bg-surface-sunken pr-4 pl-10 text-md placeholder:text-fg-muted',
              focusRing,
            )}
          />
        </div>
        <fieldset className="flex flex-wrap gap-1.5">
          <legend className="sr-only">Packs</legend>
          <button
            type="button"
            aria-pressed={pack === undefined}
            onClick={() => setPack(undefined)}
            className={pill(pack === undefined)}
          >
            All
          </button>
          {packs.data?.map((p) => (
            <button
              key={p.id}
              type="button"
              aria-pressed={pack === p.id}
              onClick={() => setPack(p.id)}
              // A long pack title ends in an ellipsis rather than overflow the panel.
              className={cn(pill(pack === p.id), 'max-w-full truncate')}
            >
              {p.title}
              <span className="sr-only">, </span>
              <span className="ml-1.5 tabular-nums opacity-70">{p.count}</span>
            </button>
          ))}
          <button
            type="button"
            onClick={() => setTitling('new')}
            className={cn(pill(false), 'flex items-center gap-1 border-dashed')}
          >
            <PlusIcon className="size-4" />
            New pack
          </button>
          <button
            type="button"
            disabled={importPack.isPending}
            onClick={() => importFile.current?.click()}
            className={cn(pill(false), 'border-dashed')}
          >
            Import pack
          </button>
          <input
            ref={importFile}
            type="file"
            accept=".json,application/json"
            hidden
            aria-label="Pack file"
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = ''; // so choosing the same file again is a change too
              if (file) importPack.mutate(file);
            }}
          />
          <Dialog
            open={titling !== undefined}
            onOpenChange={(open) => !open && setTitling(undefined)}
          >
            {titling && (
              <PackTitleDialog
                pack={titling === 'rename' ? userPack : undefined}
                onDone={(made) => {
                  setTitling(undefined);
                  showPack(made);
                }}
              />
            )}
          </Dialog>
        </fieldset>
        <div className="flex flex-wrap items-center gap-1.5">
          <fieldset className="flex min-w-0 gap-1.5">
            <legend className="sr-only">Status</legend>
            {STATUS_FILTERS.map(({ label, value }) => (
              <button
                key={label}
                type="button"
                aria-pressed={status === value}
                onClick={() => setStatus(value)}
                className={pill(status === value)}
              >
                {label}
              </button>
            ))}
          </fieldset>
          {pack && (
            <Button
              size="sm"
              variant="secondary"
              className={cn('ml-auto', blocked)}
              title={noGet}
              disabled={noGet !== undefined || getPack.isPending}
              onClick={() => setConfirmPack(true)}
            >
              <DownloadIcon className="size-4" />
              Get pack
            </Button>
          )}
          {userPack && (
            <Button size="sm" variant="ghost" onClick={() => setTitling('rename')}>
              Rename
            </Button>
          )}
          {ownPack && (
            <Button
              size="sm"
              variant="ghost"
              nativeButton={false}
              render={
                <a href={exportUrl(ownPack.id)} download aria-label={`Export ${ownPack.title}`} />
              }
            >
              Export
            </Button>
          )}
          {userPack && (
            <Button
              size="sm"
              variant="ghost"
              disabled={deletePack.isPending}
              onClick={() => setConfirmDelete(true)}
            >
              Delete pack
            </Button>
          )}
          <Dialog open={confirmDelete} onOpenChange={setConfirmDelete}>
            {userPack && (
              <DeletePackDialog pack={userPack} onDelete={() => deletePack.mutate(userPack.id)} />
            )}
          </Dialog>
          <Dialog open={confirmPack} onOpenChange={setConfirmPack}>
            {packInfo && (
              <GetPackDialog
                pack={packInfo}
                open={confirmPack}
                time={jobTime('offline_download', took, canUpgrade)}
                onGet={() => getPack.mutate(packInfo.id)}
              />
            )}
          </Dialog>
        </div>
      </div>
      <div ref={scroller} className="min-h-40 flex-1 overflow-y-auto px-2 pb-2">
        {list.length > 0 ? (
          <ul>
            {list.map((entry) => {
              const badges = entryBadges(entry);
              const songId = entry.songId;
              const job = entryJob(entry, jobs);
              return (
                // In a narrow column the actions wrap under the song rather than squeeze its name.
                <li key={entry.id} className={cn(row, 'flex-wrap gap-y-1')}>
                  <span className="grid min-w-28 flex-1 gap-0.5">
                    <span className="truncate font-semibold">{entry.title}</span>
                    <span className="truncate text-sm text-fg-secondary">
                      <span className="sr-only">, </span>
                      {entry.artist}
                      {entry.year !== undefined && ` · ${entry.year}`}
                    </span>
                    {badges.length > 0 && (
                      <span className="flex flex-wrap gap-1 text-fg-secondary">
                        {badges.map((label) =>
                          label === 'Needs review' && songId ? (
                            <ReviewSheet
                              key={label}
                              songId={songId}
                              title={entry.title}
                              trigger={
                                <button
                                  type="button"
                                  aria-label={`Needs review: review ${entry.title}`}
                                  className={cn(
                                    badge,
                                    'border-warning text-warning hover:bg-surface-raised',
                                    focusRing,
                                  )}
                                />
                              }
                            >
                              {label}
                            </ReviewSheet>
                          ) : (
                            <span
                              key={label}
                              className={cn(
                                badge,
                                label === 'Needs review' && 'border-warning text-warning',
                              )}
                            >
                              <span className="sr-only">, </span>
                              {label}
                            </span>
                          ),
                        )}
                      </span>
                    )}
                  </span>
                  {/* Under the song and its actions, at the row's full width. */}
                  {entry.error && (
                    <span className="order-last basis-full text-xs text-fg-muted">
                      <span className="sr-only">, </span>
                      {entry.error}
                    </span>
                  )}
                  <span className="ml-auto grid justify-items-end gap-1">
                    <RowStatus entry={entry} job={job} took={took} />
                    <span className="flex flex-wrap justify-end gap-1">
                      {gettable(entry.status) && (
                        <Button
                          size="sm"
                          variant="secondary"
                          aria-label={`Get ${entry.title}`}
                          className={blocked}
                          title={noGet}
                          disabled={
                            noGet !== undefined || (get.isPending && get.variables === entry.id)
                          }
                          onClick={() => get.mutate(entry.id)}
                        >
                          <DownloadIcon className="size-4" />
                          Get
                        </Button>
                      )}
                      {/* A song still being split can be sung already, with its original audio. */}
                      {songId && (
                        <Button
                          size="sm"
                          variant="secondary"
                          aria-label={`Add ${entry.title} to the queue`}
                          disabled={add.isPending && add.variables === songId}
                          onClick={() => add.mutate(songId)}
                        >
                          <PlusIcon className="size-4" />
                          Add
                        </Button>
                      )}
                      {entry.status === 'in_library' && songId && canUpgrade && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={`Split & sync ${entry.title}`}
                          disabled={upgrade.isPending && upgrade.variables === songId}
                          onClick={() => upgrade.mutate(songId)}
                        >
                          Split & sync
                        </Button>
                      )}
                      {entry.status === 'upgrading' && entry.job?.status === 'queued' && songId && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={`Do next: ${job?.resync ? 'sync' : 'split'} ${entry.title}`}
                          disabled={upgrade.isPending && upgrade.variables === songId}
                          onClick={() => upgrade.mutate(songId)}
                        >
                          Do next
                        </Button>
                      )}
                      {job && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={`Cancel ${entry.title}`}
                          disabled={cancel.isPending && cancel.variables === job.id}
                          onClick={() => cancel.mutate(job.id)}
                        >
                          Cancel
                        </Button>
                      )}
                      {ownPack && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={`Remove ${entry.title} from ${ownPack.title}`}
                          disabled={remove.isPending && remove.variables.id === entry.id}
                          onClick={() => remove.mutate({ from: ownPack.id, id: entry.id })}
                        >
                          Remove
                        </Button>
                      )}
                      {userPacks.length > 0 && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={`Packs for ${entry.title}`}
                          onClick={() => setPacksFor(entry)}
                        >
                          Packs…
                        </Button>
                      )}
                      {/* An entry whose search found no upload, or broke, takes one the user picks. */}
                      {(songId || entry.status === 'unavailable' || entry.status === 'failed') && (
                        <SongOptions entry={entry} songId={songId} />
                      )}
                    </span>
                  </span>
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="px-2 py-6 text-sm text-fg-secondary">
            {entries.isPending
              ? 'Loading the catalog…'
              : entries.error
                ? entries.error.message
                : query.trim()
                  ? `Nothing in the catalog matches “${query.trim()}”.`
                  : userPack && !status
                    ? `${userPack.title} is empty. Search for a song to get it into this pack, or pick All and use a song’s Packs… button.`
                    : filtered
                      ? 'No catalog songs match these filters.'
                      : 'The catalog is empty.'}
          </p>
        )}
        {moreQuery.length >= 2 && (
          <MoreSongs
            q={moreQuery}
            pack={userPack?.id}
            noGet={noGet}
            onShow={show}
            onGot={(entry) => {
              // A song got into the pack shown is listed in it: keep the pack.
              if (userPack) setQuery(entry.title);
              else show(entry.title);
              void refresh();
            }}
          />
        )}
        <Dialog
          open={packsFor !== undefined}
          onOpenChange={(open) => !open && setPacksFor(undefined)}
        >
          {packsFor && <PacksDialog entry={packsFor} packs={userPacks} onChange={refresh} />}
        </Dialog>
      </div>
    </div>
  );
}
