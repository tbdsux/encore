import { describe, expect, test } from 'bun:test';

import type { paths } from '@encore/protocol';
import { waitFor } from '@testing-library/react';
import createClient from 'openapi-fetch';

import { FakeSocket } from '../test/fake-socket';
import { enterHostPin, storedHostToken } from './api';
import {
  becomeHost,
  connectRoom,
  findSession,
  type PlaybackReport,
  type PlaybackState,
  playbackPosition,
  reportChanged,
  type Room,
  type RoomSnapshot,
  type RoomView,
  socketUrl,
} from './room';

const room: Room = {
  id: 'r1',
  code: 'KR4F',
  joinUrl: 'http://192.168.1.5:8080/remote?room=KR4F',
  settings: {
    fairRotation: true,
    hostPinEnabled: false,
    allowGuestDownloads: false,
    stageTheme: 'lyrics_first',
  },
};
const profile = { nickname: 'Ada', avatar: { emoji: '🦊', color: '#fa8746' } };

const hostToken = { token: 'h1', expiresAt: new Date(Date.now() + 86_400_000).toISOString() };
const forbidden = (detail: string) =>
  Response.json({ title: 'Forbidden', status: 403, detail }, { status: 403 });

/**
 * A server holding `active` (or none) that answers joins and host sessions, logging each call
 * with its bearer token and body. With `pin`, hosting takes the token that PIN gets.
 */
function server(active: Room | null, pin?: string) {
  const calls: string[] = [];
  let tokens = 0;
  const session = (guestId: string) => ({
    guestId,
    guestToken: `t${++tokens}`,
    room: active ?? room,
  });
  const client = createClient<paths>({
    baseUrl: 'http://encore.test/api/v1',
    fetch: async (request: Request) => {
      const { pathname } = new URL(request.url);
      const auth = request.headers.get('Authorization');
      const body = await request.text();
      calls.push(
        `${request.method} ${pathname}${auth ? ` (${auth})` : ''}${body ? ` ${body}` : ''}`,
      );
      if (pathname.endsWith('/rooms/active')) {
        return active
          ? Response.json(active)
          : Response.json({ title: 'Not Found' }, { status: 404 });
      }
      if (pathname.endsWith('/auth/host-pin')) {
        return JSON.parse(body).pin === pin
          ? Response.json(hostToken)
          : forbidden('That is not the host PIN.');
      }
      if (pathname.endsWith('/rooms')) {
        if (pin && auth !== `Bearer ${hostToken.token}`) return forbidden('Enter the PIN.');
        return Response.json({ ...session('host'), hostToken }, { status: 201 });
      }
      if (pathname.endsWith('/join')) return Response.json(session('g2'));
      return new Response('nope', { status: 500 });
    },
  });
  return { client, calls };
}

/** A found room and session; none while the host needs the PIN. */
const joined = (found: Awaited<ReturnType<typeof findSession>>) =>
  found === 'pin' ? undefined : found;

const playing = (mediaPosMs: number, tempo = 1): PlaybackState => ({
  status: 'playing',
  songId: 's1',
  mediaPosMs,
  serverTimestampMs: 0,
  tempo,
  keyShift: 0,
  stemGains: { instrumental: 1, backing: 1, lead: 1 },
  lyricOffsetMs: 0,
  theme: 'lyrics_first',
  rubyGuide: null,
});

test('the room clock runs on from when it arrived, at the tempo, and holds while paused', () => {
  expect(playbackPosition(playing(5000), 1000, 3000)).toBe(7000);
  expect(playbackPosition(playing(5000, 1.25), 1000, 3000)).toBe(7500);
  expect(playbackPosition({ ...playing(5000), status: 'paused' }, 1000, 3000)).toBe(5000);
});

describe('reportChanged', () => {
  const report: PlaybackReport = {
    status: 'playing',
    songId: 's1',
    mediaPosMs: 1000,
    tempo: 1,
    keyShift: 0,
    stemGains: { instrumental: 1, backing: 1, lead: 1 },
    lyricOffsetMs: 0,
  };

  test('stays quiet while the player runs where the clock says', () => {
    expect(reportChanged(report, { ...report, mediaPosMs: 1500 }, 520)).toBe(false);
    expect(
      reportChanged({ ...report, status: 'paused' }, { ...report, status: 'paused' }, 3000),
    ).toBe(false);
  });

  test('speaks up on a seek, a change, and every few seconds of play', () => {
    expect(reportChanged(report, { ...report, mediaPosMs: 30_000 }, 500)).toBe(true);
    expect(reportChanged(report, { ...report, status: 'paused', mediaPosMs: 1500 }, 500)).toBe(
      true,
    );
    expect(reportChanged(report, { ...report, mediaPosMs: 1500, keyShift: 2 }, 500)).toBe(true);
    const lead = { ...report.stemGains, lead: 0.5 };
    expect(reportChanged(report, { ...report, mediaPosMs: 1500, stemGains: lead }, 500)).toBe(true);
    expect(reportChanged(report, { ...report, mediaPosMs: 6000 }, 5000)).toBe(true);
  });
});

const page = (url: string) => new URL(url) as unknown as Location;

test('the socket is where the page came from, or the desktop app’s LAN server', () => {
  expect(socketUrl(room, 't 1', page('http://localhost:3000/stage'))).toBe(
    'ws://localhost:3000/ws/room/r1?token=t%201',
  );
  expect(socketUrl(room, undefined, page('https://encore.lan/remote'))).toBe(
    'wss://encore.lan/ws/room/r1',
  );
  expect(socketUrl(room, 't', page('mygo://localhost/'))).toBe(
    'ws://localhost:8080/ws/room/r1?token=t',
  );
  expect(socketUrl(room, 't', page('http://mygo.localhost/'))).toBe(
    'ws://localhost:8080/ws/room/r1?token=t',
  );
});

describe('findSession', () => {
  test('the host starts the room, then rejoins it with the kept token', async () => {
    const empty = server(null);
    const started = joined(await findSession('host', undefined, empty.client));
    expect(started?.session?.guestToken).toBe('t1');
    expect(empty.calls).toEqual(['GET /api/v1/rooms/active', 'POST /api/v1/rooms']);
    expect(storedHostToken()?.token).toBe('h1');

    const live = server(room);
    expect(joined(await findSession('host', undefined, live.client))?.session?.guestToken).toBe(
      't1',
    );
    expect(live.calls).toEqual(['GET /api/v1/rooms/active']);
  });

  test('with the host PIN on, the host needs the token the PIN gets, which outlives a restart', async () => {
    const locked = server(null, '4821');
    expect(await findSession('host', undefined, locked.client)).toBe('pin');
    await expect(enterHostPin('0000', locked.client)).rejects.toThrow('That is not the host PIN.');
    expect(storedHostToken()).toBeUndefined();
    await enterHostPin('4821', locked.client);
    expect(joined(await findSession('host', undefined, locked.client))?.session?.guestId).toBe(
      'host',
    );
    expect(locked.calls).toEqual([
      'GET /api/v1/rooms/active',
      'POST /api/v1/rooms',
      'POST /api/v1/auth/host-pin {"pin":"0000"}',
      'POST /api/v1/auth/host-pin {"pin":"4821"}',
      'GET /api/v1/rooms/active',
      'POST /api/v1/rooms (Bearer h1)',
    ]);

    // The server restarted: the kept token hosts its new room, with no PIN to type.
    localStorage.removeItem('encore:room-host');
    const restarted = server(null, '4821');
    expect(joined(await findSession('host', undefined, restarted.client))?.room.id).toBe('r1');
    expect(restarted.calls).toEqual(['GET /api/v1/rooms/active', 'POST /api/v1/rooms (Bearer h1)']);
  });

  test('a guest’s phone hosts as the same guest with the token, and keeps that session', async () => {
    const s = server(room, '4821');
    expect(joined(await findSession('guest', profile, s.client))?.session?.guestToken).toBe('t1');
    await enterHostPin('4821', s.client);
    const session = await becomeHost('guest', profile, s.client);
    expect(s.calls.at(-1)).toBe(
      `POST /api/v1/rooms (Bearer h1) ${JSON.stringify({ ...profile, guestToken: 't1' })}`,
    );
    expect(joined(await findSession('guest', profile, s.client))?.session).toEqual(session);
    localStorage.clear();
    await expect(becomeHost('guest', profile, s.client)).rejects.toThrow('host PIN is on');
  });

  test('a guest joins with their profile, and again once the room is a new one', async () => {
    const first = server(room);
    expect(joined(await findSession('guest', profile, first.client))?.session?.guestId).toBe('g2');
    expect(first.calls).toEqual([
      'GET /api/v1/rooms/active',
      `POST /api/v1/rooms/r1/join ${JSON.stringify(profile)}`,
    ]);
    expect(joined(await findSession('guest', profile, first.client))?.session?.guestToken).toBe(
      't1',
    );

    const restarted = server({ ...room, id: 'r2' });
    expect(joined(await findSession('guest', profile, restarted.client))?.room.id).toBe('r2');
    expect(restarted.calls).toEqual([
      'GET /api/v1/rooms/active',
      `POST /api/v1/rooms/r2/join ${JSON.stringify(profile)}`,
    ]);
  });

  test('a guest or the Stage waits while there is no room', async () => {
    expect(await findSession('guest', profile, server(null).client)).toBeNull();
    expect(await findSession('stage', undefined, server(null).client)).toBeNull();
    const stage = server(room);
    expect(await findSession('stage', undefined, stage.client)).toEqual({ room });
    expect(stage.calls).toEqual(['GET /api/v1/rooms/active']);
  });
});

const snapshot: RoomSnapshot = {
  roomId: 'r1',
  settings: room.settings,
  guests: [{ id: 'g2', nickname: 'Ada', avatar: profile.avatar, deviceRole: 'guest' }],
  queue: [],
  current: null,
  playback: { ...playing(0), status: 'idle', songId: null },
};

test('a guest joins, follows the room, and joins again when the room forgets its token', async () => {
  FakeSocket.all = [];
  const { client, calls } = server(room);
  const views: RoomView[] = [];
  const connection = connectRoom(
    'guest',
    () => profile,
    (view) => views.push(view),
    {
      WebSocketImpl: FakeSocket as unknown as typeof WebSocket,
      client,
    },
  );
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  const socket = FakeSocket.all[0]!;
  expect(socket.url).toEndWith('/ws/room/r1?token=t1');
  expect(connection.send('queue.add', {})).toBe(false); // not live before the snapshot

  socket.serve('room.snapshot', snapshot);
  expect(views.at(-1)?.status).toBe('live');
  const item = {
    id: 'q1',
    guestId: 'g2',
    singerName: 'Ada',
    sourceType: 'local',
    songId: 's1',
    title: 'Zib Zab',
    keyShift: 0,
    vocalPreset: 'full_backing',
  };
  socket.serve('queue.updated', { items: [], nextUp: null, current: item });
  socket.serve('playback.state', playing(1200));
  const view = views.at(-1)!;
  expect(view.state?.current?.title).toBe('Zib Zab');
  expect(view.state?.playback.mediaPosMs).toBe(1200);
  expect(view.playbackAt).toBeGreaterThan(0);
  expect(connection.send('queue.remove', { queueItemId: 'q1' })).toBe(true);
  expect(socket.sent).toEqual([{ type: 'queue.remove', payload: { queueItemId: 'q1' } }]);

  // The socket drops; the phone wakes and reconnects at once, with the same token.
  socket.close();
  expect(views.at(-1)?.status).toBe('connecting');
  document.dispatchEvent(new Event('visibilitychange'));
  await waitFor(() => expect(FakeSocket.all[1]?.readyState).toBe(FakeSocket.OPEN));
  expect(FakeSocket.all[1]!.url).toEndWith('?token=t1');

  // The server restarted into a room of the same id: the socket opens, then closes with no
  // snapshot. The guest joins again, for a new token.
  FakeSocket.all[1]!.close();
  document.dispatchEvent(new Event('visibilitychange'));
  await waitFor(() => expect(FakeSocket.all[2]).toBeDefined());
  expect(calls.filter((call) => call.includes('/join'))).toHaveLength(2);
  expect(FakeSocket.all[2]!.url).toEndWith('?token=t2');
  connection.close();
});

test('the host waits for the PIN, then rejoins with the token it got', async () => {
  FakeSocket.all = [];
  const { client } = server(room, '4821');
  const views: RoomView[] = [];
  const connection = connectRoom(
    'host',
    () => undefined,
    (view) => views.push(view),
    {
      WebSocketImpl: FakeSocket as unknown as typeof WebSocket,
      client,
    },
  );
  await waitFor(() => expect(views.at(-1)?.status).toBe('pin'));
  expect(FakeSocket.all).toHaveLength(0);

  await enterHostPin('4821', client);
  connection.rejoin();
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  expect(FakeSocket.all[0]!.url).toEndWith('?token=t1');
  FakeSocket.all[0]!.serve('room.snapshot', snapshot);
  expect(views.at(-1)?.status).toBe('live');
  connection.close();
});
