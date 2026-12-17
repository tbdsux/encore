import type { components, Lyrics, Manifest, paths, Pitch } from '@encore/protocol';
import { queryOptions } from '@tanstack/react-query';
import createClient, { type Middleware } from 'openapi-fetch';

import type { QueueItem } from './room';

export type SystemInfo = components['schemas']['SystemInfo'];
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
 * Polls every 30 s, so a server started or stopped while Encore is open shows up: the desktop
 * webview refetches on no app switch.
 */
export const systemInfoQuery = queryOptions({
  queryKey: ['system', 'info'],
  queryFn: () => fetchSystemInfo(),
  refetchInterval: 30_000,
});

/** Narrows a library search (`genre`, `decade`, `duet` of `GET /songs/search`). */
export type SongFilter = { genre?: string; decade?: string; duet?: boolean };

/**
 * Library songs that pass `filter` and match every word of `q`, all of them by artist when `q` is
 * empty, with the ids of those whose folder is not connected (`offline`). Polls every 10 s, as
 * often as the server rescans its folders: songs ksong saves and drives plugged in or out show up
 * on their own.
 */
export const songSearchQuery = (q: string, filter: SongFilter = {}) =>
  queryOptions({
    queryKey: ['songs', 'search', q.trim(), filter],
    queryFn: async () => {
      const query = { q: q.trim() || undefined, limit: 100, ...filter };
      const { data, error } = await api.GET('/songs/search', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Library search failed.');
      // openapi-fetch maps schema tuples (`singers`) to plain arrays; the JSON is the same.
      return { songs: data.songs as Manifest[], offline: data.offline };
    },
    refetchInterval: 10_000,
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

/** Removes a library song: its bundle moves to `.encore-trash` in its music folder. */
export async function removeSong(id: string, client = api): Promise<void> {
  const { error, response } = await client.DELETE('/songs/{id}', { params: { path: { id } } });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not remove this song.');
}

/** Marks a song's lyrics as checked (Looks good): it no longer shows Needs review. */
export async function reviewSong(id: string, client = api): Promise<void> {
  const { error, response } = await client.POST('/songs/{id}/review', {
    params: { path: { id } },
  });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not mark this song as checked.');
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
 * Replaces a song's lyrics with an LRCLIB record or the text of an `.lrc` file, line-timed until
 * `ksong separate --resync` word-syncs them.
 */
export async function replaceLyrics(
  id: string,
  body: components['schemas']['LyricsReplace'],
  client = api,
): Promise<void> {
  const { error, response } = await client.PUT('/songs/{id}/lyrics', {
    params: { path: { id } },
    body,
  });
  if (!response.ok) throw new Error(error?.detail ?? 'Could not replace the lyrics.');
}

export type MusicFolder = components['schemas']['MusicFolder'];

/** What a 403 means for the music folders: the Host PIN is on and this browser isn't the host. */
const HOST_ONLY = 'The host PIN is on: only the host can change music folders.';

/** The server's reason a folder request failed, else `fallback`. */
const folderProblem = (response: Response, detail: string | undefined, fallback: string) =>
  new Error(response.status === 403 ? HOST_ONLY : (detail ?? fallback));

/** The music folders the library scans: the pinned ones (set at startup) first. */
export const musicFoldersQuery = queryOptions({
  queryKey: ['library', 'folders'],
  queryFn: async () => {
    const { data, error, response } = await api.GET('/library/folders');
    if (!data) throw folderProblem(response, error?.detail, 'Could not load the music folders.');
    return data.folders;
  },
});

/** Adds a music folder, which the server scans at once; throws why it can't (`detail`). */
export async function addMusicFolder(path: string, client = api): Promise<MusicFolder> {
  const { data, error, response } = await client.POST('/library/folders', { body: { path } });
  if (!data) throw folderProblem(response, error?.detail, 'Could not add this folder.');
  return data;
}

/** Takes a music folder's songs out of the library; its files stay where they are. */
export async function removeMusicFolder(id: string, client = api): Promise<void> {
  const { error, response } = await client.DELETE('/library/folders/{id}', {
    params: { path: { id } },
  });
  if (!response.ok) throw folderProblem(response, error?.detail, 'Could not remove this folder.');
}

/**
 * The folders inside `path` on the machine Encore runs on, to pick a music folder; with `path`
 * empty, the places to start from (home, each drive, the whole computer).
 */
export const folderListingQuery = (path: string) =>
  queryOptions({
    queryKey: ['library', 'browse', path],
    queryFn: async () => {
      const { data, error, response } = await api.GET('/library/browse', {
        params: { query: { path: path || undefined } },
      });
      if (!data) throw folderProblem(response, error?.detail, 'Could not list this folder.');
      return data;
    },
    retry: false,
  });

/** Synced lyrics for a queued song, or `null` when none are found. */
export const lyricsQuery = (item: QueueItem) =>
  queryOptions({
    queryKey: ['lyrics', item.songId],
    queryFn: async (): Promise<Lyrics | null> => {
      const { data } = await api.GET('/songs/{id}/lyrics', {
        params: { path: { id: item.songId } },
      });
      return (data as Lyrics | undefined) ?? null;
    },
  });

/** A library song's notes to score singing against; `null` when it has none. */
export const pitchQuery = (item: QueueItem) =>
  queryOptions({
    queryKey: ['pitch', item.songId],
    queryFn: async (): Promise<Pitch | null> => {
      const { data } = await api.GET('/songs/{id}/pitch', {
        params: { path: { id: item.songId } },
      });
      // openapi-fetch maps schema tuples (`rawContour`) to plain arrays; the JSON is the same.
      return (data as Pitch | undefined) ?? null;
    },
  });

/** Where a queued song's audio streams from. */
export const audioUrl = (item: QueueItem): string =>
  `/api/v1/songs/${encodeURIComponent(item.songId)}/stream/base`;

/** A queued video song's video, played muted beside its audio. */
export const videoUrl = (item: QueueItem): string =>
  `/api/v1/songs/${encodeURIComponent(item.songId)}/stream/video`;
