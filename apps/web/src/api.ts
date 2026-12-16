import type { components, Lyrics, Manifest, paths, Pitch } from '@encore/protocol';
import { queryOptions } from '@tanstack/react-query';
import createClient, { type Middleware } from 'openapi-fetch';

import type { QueueItem } from './room';

export type SystemInfo = components['schemas']['SystemInfo'];
export type OnlineCandidate = components['schemas']['OnlineCandidate'];
export type AuthToken = components['schemas']['AuthToken'];

/** Typed `/api/v1` client; the Vite dev server proxies it to the Go core on :8080. */
export const api = createClient<paths>({ baseUrl: '/api/v1' });

/*
 * The host token (plan §8.3): with the Host PIN on, the routes that change the library or the
 * server want it. This browser keeps it until it expires and sends it with every request.
 */
const HOST_TOKEN_KEY = 'encore:host-token';
/** A token this close to expiring is renewed by the next request that sends it. */
const RENEW_WITHIN_MS = 12 * 60 * 60_000;
const hostTokenListeners = new Set<() => void>();

/** This browser's host token, while it lasts. */
export function storedHostToken(): AuthToken | undefined {
  try {
    const saved: AuthToken | null = JSON.parse(localStorage.getItem(HOST_TOKEN_KEY) ?? 'null');
    return typeof saved?.token === 'string' && Date.parse(saved.expiresAt) > Date.now()
      ? saved
      : undefined;
  } catch {
    return undefined; // storage blocked or corrupt
  }
}

export function storeHostToken(token: AuthToken | undefined) {
  try {
    if (token) localStorage.setItem(HOST_TOKEN_KEY, JSON.stringify(token));
    else localStorage.removeItem(HOST_TOKEN_KEY);
  } catch {
    // storage blocked: the host types the PIN again on the next visit
  }
  for (const listener of hostTokenListeners) listener();
}

/** Calls `listener` when the host token changes; returns the unsubscribe. */
export function onHostTokenChange(listener: () => void): () => void {
  hostTokenListeners.add(listener);
  return () => hostTokenListeners.delete(listener);
}

let renewing: Promise<void> | undefined;

/** Swaps `token` for a fresh one; drops it when the server no longer takes it. */
function renewHostToken(token: string, client = api): Promise<void> {
  renewing ??= (async () => {
    try {
      const { data, response } = await client.POST('/auth/host-pin', {
        headers: { Authorization: `Bearer ${token}` },
        body: {},
      });
      if (data) storeHostToken(data);
      else if (response.status < 500) storeHostToken(undefined);
    } catch {
      // offline: the next request tries again
    } finally {
      renewing = undefined;
    }
  })();
  return renewing;
}

/** Sends the host token with requests that carry no other, and renews it as it ages. */
export const hostTokenMiddleware: Middleware = {
  onRequest({ request }) {
    const token = storedHostToken();
    if (!token || request.headers.has('Authorization')) return;
    request.headers.set('Authorization', `Bearer ${token.token}`);
    if (Date.parse(token.expiresAt) - Date.now() < RENEW_WITHIN_MS)
      void renewHostToken(token.token);
    return request;
  },
};
api.use(hostTokenMiddleware);

/** Swaps the host PIN for a host token, which this browser keeps; throws what went wrong. */
export async function enterHostPin(pin: string, client = api): Promise<void> {
  const { data, error } = await client.POST('/auth/host-pin', { body: { pin } });
  if (!data) throw new Error(error?.detail ?? 'Couldn’t check the PIN. Try again.');
  storeHostToken(data);
}

/**
 * Server capabilities, or `null` when no Encore server answers: offline, the Go core not running,
 * or a static host whose SPA fallback returns HTML instead of JSON.
 */
export async function fetchSystemInfo(client = api): Promise<SystemInfo | null> {
  try {
    const { data } = await client.GET('/system/info');
    return data ?? null;
  } catch {
    return null;
  }
}

/**
 * Polls every 5 s while the server checks its AI worker, so the notice moves on by itself, and
 * every 30 s otherwise, so a tool installed or removed while Encore is open shows up: the desktop
 * webview refetches on no app switch.
 */
export const systemInfoQuery = queryOptions({
  queryKey: ['system', 'info'],
  queryFn: () => fetchSystemInfo(),
  refetchInterval: ({ state }) => (state.data?.aiWorker?.state === 'checking' ? 5000 : 30_000),
});

export type AIWorker = NonNullable<SystemInfo['aiWorker']>;

/** The server's AI worker; a server too old to report it says only whether it is online. */
export const aiWorker = (info: SystemInfo): AIWorker =>
  info.aiWorker ?? { state: info.capabilities.aiWorkerOnline ? 'ready' : 'off' };

/** Narrows a library search (`genre`, `decade`, `duet` of `GET /songs/search`). */
export type SongFilter = { genre?: string; decade?: string; duet?: boolean };

/**
 * Library songs that pass `filter` and match every word of `q`; all of them, by artist, when `q`
 * is empty.
 */
export const songSearchQuery = (q: string, filter: SongFilter = {}) =>
  queryOptions({
    queryKey: ['songs', 'search', q.trim(), filter],
    queryFn: async () => {
      const query = { q: q.trim() || undefined, limit: 100, ...filter };
      const { data, error } = await api.GET('/songs/search', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Library search failed.');
      // openapi-fetch maps schema tuples (`singers`) to plain arrays; the JSON is the same.
      return data.songs as Manifest[];
    },
  });

/** How online search looks for songs: karaoke videos, or original songs paired with LRCLIB lyrics. */
export type OnlineMode = 'karaoke' | 'original';

/** Online tracks for `q`. */
export const onlineSearchQuery = (q: string, onlineMode: OnlineMode) =>
  queryOptions({
    queryKey: ['songs', 'online', q, onlineMode],
    queryFn: async () => {
      const query = { q, scope: 'online', onlineMode, limit: 20 } as const;
      const { data, error } = await api.GET('/songs/search', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Online search failed.');
      return data.online;
    },
    enabled: q !== '',
    staleTime: 10 * 60_000,
    retry: false,
  });

/** A library song's manifest. */
export const songQuery = (id: string) =>
  queryOptions({
    queryKey: ['songs', id],
    queryFn: async () => {
      const { data, error } = await api.GET('/songs/{id}', { params: { path: { id } } });
      if (!data) throw new Error(error?.detail ?? 'Could not load the song.');
      return data as Manifest;
    },
  });

/** Saves a library song's lyric timing nudge to its manifest. */
export async function saveLyricOffset(id: string, lyricOffsetMs: number): Promise<void> {
  const { error } = await api.PATCH('/songs/{id}/offset', {
    params: { path: { id } },
    body: { lyricOffsetMs },
  });
  if (error) throw new Error(error.detail ?? 'Could not save the lyric timing.');
}

/**
 * Saves an online track into the library (Save Offline), a karaoke video with its video; resolves
 * with its job, `existing` when the library already had the track.
 */
export async function saveOffline(track: OnlineCandidate, client = api): Promise<Job> {
  const body = { url: track.url, karaokeVideo: track.karaokeVideo };
  const { data, error } = await client.POST('/downloads', { body });
  if (!data) throw new Error(error?.detail ?? 'Could not save this song.');
  return data;
}

/** What Save Offline did with a track, for its toast. */
export const savedTitle = (job: Job) =>
  job.existing ? 'Already in your library' : 'Saved to your library';

export type CatalogEntry = components['schemas']['CatalogEntry'];
export type CatalogPack = components['schemas']['CatalogPack'];
export type CatalogPackFile = components['schemas']['CatalogPackFile'];
export type CatalogStatus = components['schemas']['CatalogStatus'];
export type Job = components['schemas']['Job'];

/** Narrows the catalog (`GET /catalog`): words of `q`, one pack, one status. */
export type CatalogFilter = { q?: string; pack?: string; status?: CatalogStatus };

/** The catalog's packs: curated, then the user's own. */
export const catalogPacksQuery = queryOptions({
  queryKey: ['catalog', 'packs'],
  queryFn: async () => {
    const { data, error } = await api.GET('/catalog/packs');
    if (!data) throw new Error(error?.detail ?? 'Could not load the catalog packs.');
    return data.packs;
  },
});

/** Statuses the server is still working on. */
const BUSY = new Set<CatalogStatus>(['queued', 'fetching', 'upgrading']);

/**
 * Catalog songs that pass `filter`. Polls every 3 s while any of them is being fetched or
 * upgraded, and always under a status filter, which hides the songs still in the works until they
 * finish; else every 30 s, to see fetches another device started.
 */
export const catalogQuery = (filter: CatalogFilter = {}) => {
  const query = { ...filter, q: filter.q?.trim() || undefined };
  return queryOptions({
    queryKey: ['catalog', 'entries', query],
    queryFn: async () => {
      const { data, error } = await api.GET('/catalog', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Catalog search failed.');
      return data.entries;
    },
    refetchInterval: ({ state }) =>
      query.status || state.data?.some((entry) => BUSY.has(entry.status)) ? 3000 : 30_000,
  });
};

export type CatalogMore = components['schemas']['CatalogMore'];

/**
 * Songs LRCLIB has synced lyrics for that match `q`, beyond the catalog (`GET /catalog/more`); a
 * `catalogId` marks one the catalog has. Asks nothing for a `q` under 2 characters.
 */
export const catalogMoreQuery = (q: string) =>
  queryOptions({
    queryKey: ['catalog', 'more', q.trim()],
    queryFn: async () => {
      const query = { q: q.trim() };
      const { data, error } = await api.GET('/catalog/more', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Could not search LRCLIB.');
      return data.results;
    },
    enabled: q.trim().length >= 2,
    staleTime: 10 * 60_000,
    retry: false,
  });

/**
 * Adds an LRCLIB song (`lrclibId` of a {@link CatalogMore}) to the catalog, in pack `mine`, and
 * queues its fetch; resolves with its entry, or with the one the catalog already had.
 */
export async function addCatalogEntry(lrclibId: string, client = api): Promise<CatalogEntry> {
  const { data, error } = await client.POST('/catalog/entries', { body: { lrclibId } });
  if (!data) throw new Error(error?.detail ?? 'Could not add this song.');
  return data;
}

/**
 * Fetches a catalog song into the library; resolves with its download (or upgrade) job. With
 * `videoId` it downloads that upload, replacing the song the entry has.
 */
export async function fetchCatalogEntry(id: string, videoId?: string, client = api): Promise<Job> {
  const { data, error } = await client.POST('/catalog/{id}/fetch', {
    params: { path: { id } },
    body: videoId ? { videoId } : undefined,
  });
  if (!data) throw new Error(error?.detail ?? 'Could not get this song.');
  return data;
}

/** Other uploads of a catalog song, best first, without the one its song came from. */
export const catalogCandidatesQuery = (id: string) =>
  queryOptions({
    queryKey: ['catalog', 'candidates', id],
    queryFn: async () => {
      const { data, error } = await api.GET('/catalog/{id}/candidates', {
        params: { path: { id } },
      });
      if (!data) throw new Error(error?.detail ?? 'Could not look for other uploads.');
      return data.results;
    },
    retry: false,
  });

/**
 * The video id of a YouTube link (`watch?v=` or `youtu.be/`), by the server's rule
 * (`sources.IDFromURL`); `undefined` for anything else.
 */
export function videoIdFromUrl(raw: string): string | undefined {
  let url: URL;
  try {
    // A base: Go's url.Parse takes a link without a scheme too, as a path (so no youtu.be host).
    url = new URL(raw.trim(), 'http://relative.invalid/');
  } catch {
    return undefined;
  }
  const id = url.host === 'youtu.be' ? url.pathname.slice(1) : url.searchParams.get('v');
  return id && /^[A-Za-z0-9_-]{11}$/.test(id) ? id : undefined;
}

/** Removes a library song: its bundle moves to the music folder's `.encore-trash`. */
export async function removeSong(id: string, client = api): Promise<void> {
  const { error, response } = await client.DELETE('/songs/{id}', { params: { path: { id } } });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not remove this song.');
}

/** Marks a song's lyrics as checked (Looks good): the catalog counts it as ready. */
export async function reviewSong(id: string, client = api): Promise<void> {
  const { error, response } = await client.POST('/songs/{id}/review', {
    params: { path: { id } },
  });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not mark this song as checked.');
}

/**
 * Word-syncs a split song's lyrics again, without splitting it again; with `lyricOffsetMs` the
 * lyrics move by it first and the nudge goes back to 0.
 */
export async function resyncSong(id: string, lyricOffsetMs?: number, client = api): Promise<Job> {
  const { data, error } = await client.POST('/songs/{id}/resync', {
    params: { path: { id } },
    body: lyricOffsetMs === undefined ? undefined : { lyricOffsetMs },
  });
  if (!data) throw new Error(error?.detail ?? 'Could not re-sync this song.');
  return data;
}

export type LyricsCandidate = components['schemas']['LyricsCandidate'];

/** LRCLIB records of a library song within 2 s of its length, best first. */
export const lyricsCandidatesQuery = (id: string) =>
  queryOptions({
    queryKey: ['songs', id, 'lyrics-candidates'],
    queryFn: async () => {
      const { data, error } = await api.GET('/songs/{id}/lyrics/candidates', {
        params: { path: { id } },
      });
      if (!data) throw new Error(error?.detail ?? 'Could not look for other lyrics.');
      return data.results;
    },
    retry: false,
  });

/**
 * Replaces a song's lyrics with an LRCLIB record or the text of an `.lrc` file, and queues their
 * word sync; resolves with that job.
 */
export async function replaceLyrics(
  id: string,
  body: components['schemas']['LyricsReplace'],
  client = api,
): Promise<Job> {
  const { data, error } = await client.PUT('/songs/{id}/lyrics', {
    params: { path: { id } },
    body,
  });
  if (!data) throw new Error(error?.detail ?? 'Could not replace the lyrics.');
  return data;
}

/** Makes an empty pack of the user's own; resolves with it. */
export async function createCatalogPack(title: string, client = api): Promise<CatalogPack> {
  const { data, error } = await client.POST('/catalog/packs', { body: { title } });
  if (!data) throw new Error(error?.detail ?? 'Could not make this pack.');
  return data;
}

/** Renames a pack the user made; resolves with it. */
export async function renameCatalogPack(
  pack: string,
  title: string,
  client = api,
): Promise<CatalogPack> {
  const { data, error } = await client.PATCH('/catalog/packs/{pack}', {
    params: { path: { pack } },
    body: { title },
  });
  if (!data) throw new Error(error?.detail ?? 'Could not rename this pack.');
  return data;
}

/** Makes a pack of the user's own from the text of a pack file; resolves with it. */
export async function importCatalogPack(text: string, client = api): Promise<CatalogPack> {
  let body: CatalogPackFile;
  try {
    body = JSON.parse(text) as CatalogPackFile; // the server checks the rest
  } catch {
    throw new Error('This file is not a pack: it is not JSON.');
  }
  const { data, error } = await client.POST('/catalog/packs/import', { body });
  if (!data) throw new Error(error?.detail ?? 'Could not import this pack.');
  return data;
}

/** Where one of the user's packs downloads as a pack file. */
export const exportUrl = (pack: string) =>
  `/api/v1/catalog/packs/${encodeURIComponent(pack)}/export`;

/** Deletes a pack the user made; its songs stay in their other packs and the library. */
export async function deleteCatalogPack(pack: string, client = api): Promise<void> {
  const { error, response } = await client.DELETE('/catalog/packs/{pack}', {
    params: { path: { pack } },
  });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not delete this pack.');
}

/** Puts a catalog song in a pack the user made (`inPack`), or takes it out of one, or of `mine`. */
export async function setInPack(
  pack: string,
  id: string,
  inPack: boolean,
  client = api,
): Promise<void> {
  const params = { path: { pack, id } };
  const { error, response } = inPack
    ? await client.PUT('/catalog/packs/{pack}/entries/{id}', { params })
    : await client.DELETE('/catalog/packs/{pack}/entries/{id}', { params });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not change this pack.');
}

/** Fetches every song of a catalog pack not yet in the library; resolves with the jobs queued. */
export async function fetchCatalogPack(pack: string, client = api): Promise<Job[]> {
  const { data, error } = await client.POST('/catalog/packs/{pack}/fetch', {
    params: { path: { pack } },
  });
  if (!data) throw new Error(error?.detail ?? 'Could not get this pack.');
  return data.jobs;
}

/** Jobs still to run or running. */
export const isActive = (job: Job) => job.status === 'queued' || job.status === 'running';

/** Recent download and AI jobs, newest first; polls every 3 s while any is queued or running. */
export const jobsQuery = queryOptions({
  queryKey: ['jobs'],
  queryFn: async () => {
    const { data, error } = await api.GET('/jobs');
    if (!data) throw new Error(error?.detail ?? 'Could not load the jobs.');
    return data.jobs;
  },
  refetchInterval: ({ state }) => (state.data?.some(isActive) ? 3000 : 30_000),
});

/** Cancels a queued or running job; resolves with it, cancelled. */
export async function cancelJob(id: string, client = api): Promise<Job> {
  const { data, error } = await client.POST('/jobs/{id}/cancel', { params: { path: { id } } });
  if (!data) throw new Error(error?.detail ?? 'Could not cancel this job.');
  return data;
}

/** Cancels every queued and running job (Stop all); resolves with the jobs cancelled. */
export async function cancelJobs(client = api): Promise<Job[]> {
  const { data, error } = await client.POST('/jobs/cancel', { body: {} });
  if (!data) throw new Error(error?.detail ?? 'Could not stop the jobs.');
  return data.jobs;
}

/** Queues every failed job again; resolves with the jobs queued. */
export async function retryFailed(client = api): Promise<Job[]> {
  const { data, error } = await client.POST('/jobs/retry-failed');
  if (!data) throw new Error(error?.detail ?? 'Could not retry the failed jobs.');
  return data.jobs;
}

/** Splits a library song into stems and word-syncs its lyrics next, ahead of other AI jobs. */
export async function upgradeNow(songId: string, client = api): Promise<Job> {
  const { data, error } = await client.POST('/jobs/ai/{songId}/upgrade-now', {
    params: { path: { songId } },
  });
  if (!data) throw new Error(error?.detail ?? 'Could not split this song.');
  return data;
}

/** Synced lyrics for a queued song, or `null` when none are found. */
export const lyricsQuery = (item: QueueItem) =>
  queryOptions({
    queryKey: ['lyrics', item.onlineCandidate?.id ?? item.songId],
    queryFn: async (): Promise<Lyrics | null> => {
      const online = item.onlineCandidate;
      const { data } = online
        ? await api.GET('/lyrics/search', {
            params: { query: { q: online.title, durationMs: online.durationMs } },
          })
        : await api.GET('/songs/{id}/lyrics', { params: { path: { id: item.songId ?? '' } } });
      return (data as Lyrics | undefined) ?? null;
    },
    // A library song's lyrics change when the AI worker word-syncs them.
    staleTime: item.onlineCandidate ? Infinity : 0,
  });

/** A library song's notes to score singing against; `null` when it has none. */
export const pitchQuery = (item: QueueItem) =>
  queryOptions({
    queryKey: ['pitch', item.songId],
    queryFn: async (): Promise<Pitch | null> => {
      const { data } = await api.GET('/songs/{id}/pitch', {
        params: { path: { id: item.songId ?? '' } },
      });
      // openapi-fetch maps schema tuples (`rawContour`) to plain arrays; the JSON is the same.
      return (data as Pitch | undefined) ?? null;
    },
    enabled: item.songId !== undefined,
  });

/** Where a queued song's audio streams from. */
export const audioUrl = (item: QueueItem): string =>
  item.onlineCandidate
    ? `/api/v1/live/proxy/${encodeURIComponent(item.onlineCandidate.id)}`
    : `/api/v1/songs/${encodeURIComponent(item.songId ?? '')}/stream/base`;

/** A queued song's video, played muted beside its audio: a library video song or an online karaoke video. */
export const videoUrl = (item: QueueItem): string =>
  item.onlineCandidate
    ? `/api/v1/live/proxy/${encodeURIComponent(item.onlineCandidate.id)}?asset=video`
    : `/api/v1/songs/${encodeURIComponent(item.songId ?? '')}/stream/video`;
