import { expect, spyOn, test } from 'bun:test';

import type { paths } from '@encore/protocol';
import { PROTOCOL_VERSION } from '@encore/protocol';
import { waitFor } from '@testing-library/react';
import createClient from 'openapi-fetch';

import {
  addMusicFolder,
  api,
  enterHostPin,
  fetchSystemInfo,
  folderListingQuery,
  hostTokenMiddleware,
  type MusicFolder,
  removeMusicFolder,
  removeSong,
  replaceLyrics,
  reviewSong,
  storedHostToken,
  storeHostToken,
  type SystemInfo,
  systemInfoQuery,
} from './api';

const clientAnswering = (fetch: () => Promise<Response>) =>
  createClient<paths>({ baseUrl: 'http://encore.test/api/v1', fetch });

const info: SystemInfo = {
  protocolVersion: PROTOCOL_VERSION,
  serverVersion: '0.1.0',
  capabilities: { lrclibMirrorReady: true, hostPinEnabled: false, ffmpegFound: true },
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

test('server info polls slowly, so a server started or stopped while the app is open shows up', () => {
  expect(systemInfoQuery.refetchInterval).toBe(30_000);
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
  const requests: string[] = [];
  await replaceLyrics('s-1', { lrclibId: '8' }, recording(requests, null, 204));
  await reviewSong('s-1', recording(requests, null, 204));
  await removeSong('s-1', recording(requests, null, 204));
  expect(requests).toEqual([
    'PUT /api/v1/songs/s-1/lyrics {"lrclibId":"8"}',
    'POST /api/v1/songs/s-1/review ',
    'DELETE /api/v1/songs/s-1 ',
  ]);

  const detail = 'Only folder bundles can be removed.';
  const loose = recording([], { title: 'Conflict', status: 409, detail }, 409);
  await expect(removeSong('s-1', loose)).rejects.toThrow(detail);
  await expect(reviewSong('s-1', loose)).rejects.toThrow(detail);
  await expect(replaceLyrics('s-1', { lrc: '[00:01.00]x' }, loose)).rejects.toThrow(detail);
});

const folder: MusicFolder = {
  id: 'f2',
  path: '/Volumes/Party/Karaoke',
  pinned: false,
  connected: true,
  songs: 0,
};

test('music folders are added and removed; a refused one throws the server’s reason', async () => {
  const requests: string[] = [];
  expect(await addMusicFolder(folder.path, recording(requests, folder, 201))).toEqual(folder);
  await removeMusicFolder('f2', recording(requests, null, 204));
  expect(requests).toEqual([
    'POST /api/v1/library/folders {"path":"/Volumes/Party/Karaoke"}',
    'DELETE /api/v1/library/folders/f2 ',
  ]);

  const inside = 'This folder is inside /Users/dana/Music, which is scanned already.';
  const refused = recording([], { title: 'Bad Request', status: 400, detail: inside }, 400);
  await expect(addMusicFolder('/Users/dana/Music/Duets', refused)).rejects.toThrow(inside);
  const pinned = 'This folder is set when Encore starts, so it can’t be removed here.';
  const conflict = recording([], { title: 'Conflict', status: 409, detail: pinned }, 409);
  await expect(removeMusicFolder('f1', conflict)).rejects.toThrow(pinned);
});

test('under the host PIN, a guest’s folder change says only the host can make it', async () => {
  const detail = 'The host PIN is on: only the host can do that.';
  const forbidden = recording([], { title: 'Forbidden', status: 403, detail }, 403);
  const hostOnly = 'The host PIN is on: only the host can change music folders.';
  await expect(addMusicFolder(folder.path, forbidden)).rejects.toThrow(hostOnly);
  await expect(removeMusicFolder('f2', forbidden)).rejects.toThrow(hostOnly);
});

test('the folder browser asks the server, for the places without a path; only the host may', async () => {
  const get = spyOn(api, 'GET').mockResolvedValue({
    data: { path: '', folders: [{ name: 'Home', path: '/Users/dana' }] },
    response: new Response(),
  } as never);
  try {
    const browse = folderListingQuery('').queryFn as () => Promise<unknown>;
    expect(await browse()).toEqual({ path: '', folders: [{ name: 'Home', path: '/Users/dana' }] });
    await (folderListingQuery('/Users/dana').queryFn as () => Promise<unknown>)();
    expect(get.mock.calls as unknown).toEqual([
      ['/library/browse', { params: { query: { path: undefined } } }],
      ['/library/browse', { params: { query: { path: '/Users/dana' } } }],
    ]);

    get.mockResolvedValue({
      error: { title: 'Forbidden', status: 403 },
      response: new Response(null, { status: 403 }),
    } as never);
    await expect(browse()).rejects.toThrow('only the host can change music folders');
  } finally {
    get.mockRestore();
  }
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
  const request = new Request('http://encore.test/api/v1/library/folders', { method: 'POST' });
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
  const again = new Request('http://encore.test/api/v1/library/folders', { method: 'POST' });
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
