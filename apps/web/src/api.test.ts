import { expect, test } from 'bun:test';

import type { paths } from '@encore/protocol';
import { PROTOCOL_VERSION } from '@encore/protocol';
import createClient from 'openapi-fetch';

import { fetchSystemInfo, type SystemInfo } from './api';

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
