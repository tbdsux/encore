import type { components, Lyrics, Manifest, paths } from '@encore/protocol';
import { queryOptions } from '@tanstack/react-query';
import createClient from 'openapi-fetch';

import type { QueueItem } from './mock';

export type SystemInfo = components['schemas']['SystemInfo'];
export type OnlineCandidate = components['schemas']['OnlineCandidate'];

/** Typed `/api/v1` client; the Vite dev server proxies it to the Go core on :8080. */
export const api = createClient<paths>({ baseUrl: '/api/v1' });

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

export const systemInfoQuery = queryOptions({
  queryKey: ['system', 'info'],
  queryFn: () => fetchSystemInfo(),
});

/** Library songs matching every word of `q`; the whole library, by artist, when `q` is empty. */
export const songSearchQuery = (q: string) =>
  queryOptions({
    queryKey: ['songs', 'search', q.trim()],
    queryFn: async () => {
      const query = { q: q.trim() || undefined, limit: 100 };
      const { data, error } = await api.GET('/songs/search', { params: { query } });
      if (!data) throw new Error(error?.detail ?? 'Library search failed.');
      // openapi-fetch maps schema tuples (`singers`) to plain arrays; the JSON is the same.
      return data.songs as Manifest[];
    },
  });

/** Online tracks for `q` (original songs, not karaoke versions: LRCLIB supplies the lyrics). */
export const onlineSearchQuery = (q: string) =>
  queryOptions({
    queryKey: ['songs', 'online', q],
    queryFn: async () => {
      const query = { q, scope: 'online', onlineMode: 'original', limit: 20 } as const;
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
    staleTime: Infinity,
  });

/** Where a queued song's audio streams from. */
export const audioUrl = (item: QueueItem): string =>
  item.onlineCandidate
    ? `/api/v1/live/proxy/${encodeURIComponent(item.onlineCandidate.id)}`
    : `/api/v1/songs/${encodeURIComponent(item.songId ?? '')}/stream/base`;

/** A library video song's video, played muted beside its audio. */
export const videoUrl = (songId: string): string =>
  `/api/v1/songs/${encodeURIComponent(songId)}/stream/video`;
