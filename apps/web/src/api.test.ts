import { expect, spyOn, test } from 'bun:test';

import type { paths } from '@encore/protocol';
import { PROTOCOL_VERSION } from '@encore/protocol';
import { waitFor } from '@testing-library/react';
import createClient from 'openapi-fetch';

import {
  addCatalogEntry,
  aiWorker,
  api,
  cancelJob,
  cancelJobs,
  type CatalogEntry,
  catalogQuery,
  enterHostPin,
  fetchCatalogEntry,
  fetchSystemInfo,
  hostTokenMiddleware,
  type Job,
  jobsQuery,
  type OnlineCandidate,
  removeSong,
  replaceLyrics,
  resyncSong,
  retryFailed,
  reviewSong,
  savedTitle,
  saveOffline,
  storedHostToken,
  storeHostToken,
  type SystemInfo,
  systemInfoQuery,
  videoIdFromUrl,
} from './api';

const clientAnswering = (fetch: () => Promise<Response>) =>
  createClient<paths>({ baseUrl: 'http://encore.test/api/v1', fetch });

const info: SystemInfo = {
  protocolVersion: PROTOCOL_VERSION,
  serverVersion: '0.1.0',
  capabilities: {
    ytDlpAvailable: false,
    aiWorkerOnline: false,
    lrclibMirrorReady: true,
    hostPinEnabled: false,
    guestDownloadsAllowed: true,
  },
  aiWorker: { state: 'broken', error: 'The AI worker can’t find ffmpeg.' },
  musicFolder: false,
};

test('returns the server info when the Go core answers', async () => {
  expect(await fetchSystemInfo(clientAnswering(async () => Response.json(info)))).toEqual(info);
});

test('returns null when nothing answers: offline or the server is down', async () => {
  const offline = clientAnswering(() => Promise.reject(new TypeError('Failed to fetch')));
  expect(await fetchSystemInfo(offline)).toBeNull();
  // The Vite dev proxy answers 502/500 when the Go core is not running.
  const proxyError = clientAnswering(async () => new Response('Bad Gateway', { status: 502 }));
  expect(await fetchSystemInfo(proxyError)).toBeNull();
});

test('returns null when a static host answers with the SPA shell instead of JSON', async () => {
  const shell = clientAnswering(
    async () => new Response('<!DOCTYPE html>', { headers: { 'Content-Type': 'text/html' } }),
  );
  expect(await fetchSystemInfo(shell)).toBeNull();
});

test('getting a catalog song resolves with its job, or throws the server’s problem detail', async () => {
  const job: Job = {
    id: 'dl-1',
    type: 'offline_download',
    status: 'queued',
    catalogId: 'abba-sos',
  };
  const queued = clientAnswering(async () => Response.json(job, { status: 202 }));
  expect(await fetchCatalogEntry('abba-sos', undefined, queued)).toEqual(job);

  const detail = 'Getting online songs needs yt-dlp: install it with `brew install yt-dlp`.';
  const noYtDlp = clientAnswering(async () =>
    Response.json({ title: 'Service Unavailable', status: 503, detail }, { status: 503 }),
  );
  await expect(fetchCatalogEntry('abba-sos', undefined, noYtDlp)).rejects.toThrow(detail);
});

const entry = (status: CatalogEntry['status']): CatalogEntry => ({
  id: status,
  title: 'SOS',
  artist: 'ABBA',
  genres: [],
  duet: false,
  packs: [],
  status,
});

type Interval = (query: { state: { data?: CatalogEntry[] } }) => number;

test('the catalog polls fast while the server is fetching or upgrading a song, else slowly', () => {
  const interval = catalogQuery().refetchInterval as Interval;
  expect(interval({ state: {} })).toBe(30_000);
  expect(interval({ state: { data: [entry('new'), entry('ready')] } })).toBe(30_000);
  for (const busy of ['queued', 'fetching', 'upgrading'] as const) {
    expect(interval({ state: { data: [entry('ready'), entry(busy)] } })).toBe(3000);
  }
});

test('a status filter keeps the catalog polling: it hides the songs still in the works', () => {
  const interval = catalogQuery({ status: 'ready' }).refetchInterval as Interval;
  expect(interval({ state: { data: [entry('ready')] } })).toBe(3000);
});

test('a server too old to report its AI worker has one when it says the worker is online', () => {
  const old = (aiWorkerOnline: boolean): SystemInfo => ({
    ...info,
    aiWorker: undefined,
    capabilities: { ...info.capabilities, aiWorkerOnline },
  });
  expect(aiWorker(old(true))).toEqual({ state: 'ready' });
  expect(aiWorker(old(false))).toEqual({ state: 'off' });
  expect(aiWorker(info)).toBe(info.aiWorker!);
});

const withWorker = (state: NonNullable<SystemInfo['aiWorker']>['state']) => ({
  state: { data: { ...info, aiWorker: { state } } },
});

test('server info polls fast while the AI worker is being checked, then slowly', () => {
  const interval = systemInfoQuery.refetchInterval as (query: {
    state: { data?: SystemInfo | null };
  }) => number | false;
  expect(interval(withWorker('checking'))).toBe(5000);
  // Slowly, so a yt-dlp installed while the app is open turns Get on without a restart.
  for (const state of ['off', 'ready', 'broken'] as const)
    expect(interval(withWorker(state))).toBe(30_000);
  expect(interval({ state: { data: null } })).toBe(30_000);
});

test('cancelling resolves with the jobs cancelled, or throws the server’s problem detail', async () => {
  const job: Job = { id: 'ai-1', type: 'ai_upgrade', status: 'cancelled', songId: 's' };
  const requests: string[] = [];
  const answering = (body: unknown, status = 200) =>
    createClient<paths>({
      baseUrl: 'http://encore.test/api/v1',
      fetch: async (request: Request) => {
        requests.push(`${request.method} ${new URL(request.url).pathname} ${await request.text()}`);
        return Response.json(body, { status });
      },
    });
  expect(await cancelJob('ai-1', answering(job))).toEqual(job);
  expect(await cancelJobs(answering({ jobs: [job] }))).toEqual([job]);
  expect(await retryFailed(answering({ jobs: [] }))).toEqual([]);
  expect(requests).toEqual([
    'POST /api/v1/jobs/ai-1/cancel ',
    'POST /api/v1/jobs/cancel {}',
    'POST /api/v1/jobs/retry-failed ',
  ]);

  const detail = 'This job already finished.';
  const finished = answering({ title: 'Conflict', status: 409, detail }, 409);
  await expect(cancelJob('ai-1', finished)).rejects.toThrow(detail);
});

const job = (status: Job['status']): Job => ({ id: status, type: 'ai_upgrade', status });

test('jobs poll fast while one waits or runs, else slowly', () => {
  const interval = jobsQuery.refetchInterval as (query: { state: { data?: Job[] } }) => number;
  expect(interval({ state: {} })).toBe(30_000);
  expect(interval({ state: { data: [job('done'), job('failed'), job('cancelled')] } })).toBe(
    30_000,
  );
  for (const status of ['queued', 'running'] as const)
    expect(interval({ state: { data: [job('done'), job(status)] } })).toBe(3000);
});

/** A client answering every request with `body` and `status`, noting each request in `requests`. */
const recording = (requests: string[], body: unknown, status = 200) =>
  createClient<paths>({
    baseUrl: 'http://encore.test/api/v1',
    fetch: async (request: Request) => {
      requests.push(`${request.method} ${new URL(request.url).pathname} ${await request.text()}`);
      return status === 204 ? new Response(null, { status }) : Response.json(body, { status });
    },
  });

test('the fixes send what the server takes; a 204 resolves, a problem throws its detail', async () => {
  const queued: Job = { id: 'ai-1', type: 'ai_upgrade', status: 'queued', songId: 's-1' };
  const requests: string[] = [];
  expect(await resyncSong('s-1', undefined, recording(requests, queued, 202))).toEqual(queued);
  await resyncSong('s-1', -1500, recording(requests, queued, 202));
  await replaceLyrics('s-1', { lrclibId: '8' }, recording(requests, queued, 202));
  await fetchCatalogEntry('glass-lantern', 'AbCdEfGhIjK', recording(requests, queued, 202));
  await reviewSong('s-1', recording(requests, null, 204));
  await removeSong('s-1', recording(requests, null, 204));
  expect(requests).toEqual([
    'POST /api/v1/songs/s-1/resync ',
    'POST /api/v1/songs/s-1/resync {"lyricOffsetMs":-1500}',
    'PUT /api/v1/songs/s-1/lyrics {"lrclibId":"8"}',
    'POST /api/v1/catalog/glass-lantern/fetch {"videoId":"AbCdEfGhIjK"}',
    'POST /api/v1/songs/s-1/review ',
    'DELETE /api/v1/songs/s-1 ',
  ]);

  const detail = 'Only folder bundles can be removed.';
  const loose = recording([], { title: 'Conflict', status: 409, detail }, 409);
  await expect(removeSong('s-1', loose)).rejects.toThrow(detail);
  await expect(reviewSong('s-1', loose)).rejects.toThrow(detail);
});

test('a pasted link gives its video id by the server’s rule, else nothing', () => {
  const id = 'AbCdEfGhIjK';
  const cases: [string, string | undefined][] = [
    [`https://www.youtube.com/watch?v=${id}`, id],
    [`https://youtu.be/${id}?t=3`, id],
    [`https://music.youtube.com/watch?v=${id}&a=b`, id],
    [` youtube.com/watch?v=${id} `, id], // Go's url.Parse takes it as a path with a query
    ['https://youtu.be/-2Bc_EfGhIj', '-2Bc_EfGhIj'],
    [`youtu.be/${id}`, undefined], // no scheme, so no host
    [id, undefined],
    ['https://www.youtube.com/watch?v=../../etc/passwd/x', undefined],
    ['https://example.test/song', undefined],
    ['not a url %', undefined],
  ];
  for (const [raw, want] of cases) expect([raw, videoIdFromUrl(raw)]).toEqual([raw, want]);
});

test('adding an LRCLIB song resolves with its catalog entry, or throws the server’s problem detail', async () => {
  const added: CatalogEntry = {
    ...entry('queued'),
    id: 'inventions-glass-lantern',
    packs: ['mine'],
  };
  const requests: string[] = [];
  expect(await addCatalogEntry('101', recording(requests, added, 201))).toEqual(added);
  // The catalog already had it: its entry, as it is.
  expect(await addCatalogEntry('101', recording(requests, entry('ready')))).toEqual(entry('ready'));
  expect(requests).toEqual([
    'POST /api/v1/catalog/entries {"lrclibId":"101"}',
    'POST /api/v1/catalog/entries {"lrclibId":"101"}',
  ]);

  const detail = 'LRCLIB has no record 999.';
  const unknown = recording([], { title: 'Not Found', status: 404, detail }, 404);
  await expect(addCatalogEntry('999', unknown)).rejects.toThrow(detail);
});

test('Save Offline of a track the library has says so instead of saving it again', async () => {
  const track: OnlineCandidate = {
    id: 'yt-1',
    title: 'Glass Lantern',
    url: 'https://example.test/watch?v=1',
    durationMs: 228_000,
    karaokeVideo: false,
  };
  const saved: Job = { id: 'dl-1', type: 'offline_download', status: 'queued' };
  const existing: Job = { ...saved, status: 'done', songId: 's-1', existing: true };
  const requests: string[] = [];

  expect(savedTitle(await saveOffline(track, recording(requests, saved, 202)))).toBe(
    'Saved to your library',
  );
  expect(savedTitle(await saveOffline(track, recording(requests, existing)))).toBe(
    'Already in your library',
  );
  expect(requests[0]).toBe(
    'POST /api/v1/downloads {"url":"https://example.test/watch?v=1","karaokeVideo":false}',
  );
});

const inHours = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();

/** The Authorization a request with `headers` leaves with. */
async function sent(headers: HeadersInit = {}) {
  const request = new Request('http://encore.test/api/v1/songs/s1', { method: 'DELETE', headers });
  await hostTokenMiddleware.onRequest!({ request } as never);
  return request.headers.get('Authorization');
}

const problem = (status: number, detail: string) =>
  Response.json({ title: 'No', status, detail }, { status });

test('the host token goes with every request that has no other, until it expires', async () => {
  expect(await sent()).toBeNull();
  storeHostToken({ token: 'h1', expiresAt: inHours(20) });
  expect(await sent()).toBe('Bearer h1');
  expect(await sent({ Authorization: 'Bearer guest' })).toBe('Bearer guest');
  storeHostToken({ token: 'h1', expiresAt: inHours(-1) });
  expect(storedHostToken()).toBeUndefined();
  expect(await sent()).toBeNull();
});

test('an aging host token is renewed, and dropped when the server no longer takes it', async () => {
  const fresh = { token: 'h2', expiresAt: inHours(24) };
  const post = spyOn(api, 'POST').mockResolvedValueOnce({
    data: fresh,
    response: new Response(),
  } as never);
  storeHostToken({ token: 'h1', expiresAt: inHours(2) });
  const request = new Request('http://encore.test/api/v1/jobs/retry-failed', { method: 'POST' });
  await hostTokenMiddleware.onRequest!({ request } as never);
  expect(request.headers.get('Authorization')).toBe('Bearer h1');
  await waitFor(() => expect(storedHostToken()).toEqual(fresh));
  expect(post.mock.calls[0] as unknown).toEqual([
    '/auth/host-pin',
    { headers: { Authorization: 'Bearer h1' }, body: {} },
  ]);

  await new Promise((settled) => setTimeout(settled)); // the renewal's single flight lands
  post.mockResolvedValueOnce({ response: new Response(null, { status: 400 }) } as never);
  storeHostToken({ token: 'h1', expiresAt: inHours(2) });
  const again = new Request('http://encore.test/api/v1/jobs/retry-failed', { method: 'POST' });
  await hostTokenMiddleware.onRequest!({ request: again } as never);
  await waitFor(() => expect(storedHostToken()).toBeUndefined());
  post.mockRestore();
});

test('the host PIN gets a host token, or throws why not: a wrong PIN, a lockout', async () => {
  const answers = [
    problem(403, 'That is not the host PIN.'),
    problem(429, 'Too many wrong PINs: try again in 5 minutes.'),
    Response.json({ token: 'h1', expiresAt: inHours(24) }),
  ];
  const client = clientAnswering(async () => answers.shift()!);
  await expect(enterHostPin('0000', client)).rejects.toThrow('That is not the host PIN.');
  await expect(enterHostPin('0000', client)).rejects.toThrow('try again in 5 minutes');
  expect(storedHostToken()).toBeUndefined();
  await enterHostPin('4821', client);
  expect(storedHostToken()?.token).toBe('h1');
});
