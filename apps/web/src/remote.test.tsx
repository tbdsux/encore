import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test';

import { ToastProvider, TooltipProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';

import { FakeSocket } from '../test/fake-socket';
import { api } from './api';
import { library } from './mock';
import type { QueueItem, Room, RoomSnapshot } from './room';
import { Route } from './routes/remote';

const Remote = Route.options.component!;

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

const request = (id: string, guestId: string, singerName: string, title: string): QueueItem => ({
  id,
  guestId,
  singerName,
  sourceType: 'local',
  songId: `s-${id}`,
  title,
  keyShift: 0,
  vocalPreset: 'full_backing',
});

const snapshot: RoomSnapshot = {
  roomId: 'r1',
  settings: room.settings,
  guests: [
    { id: 'g1', nickname: 'Host', avatar: { emoji: '🎤', color: '#f6c159' }, deviceRole: 'host' },
    { id: 'g2', nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' }, deviceRole: 'guest' },
    { id: 'g3', nickname: 'Ben', avatar: { emoji: '🐙', color: '#68cbfb' }, deviceRole: 'guest' },
  ],
  queue: [request('q2', 'g2', 'Dana', 'Velvet Hour'), request('q3', 'g3', 'Ben', 'Second Verse')],
  current: request('q1', 'g3', 'Ben', 'Neon Harbor'),
  playback: {
    status: 'playing',
    songId: 's-q1',
    mediaPosMs: 1000,
    serverTimestampMs: 0,
    tempo: 1,
    keyShift: 0,
    stemGains: { instrumental: 1, backing: 1, lead: 1 },
    lyricOffsetMs: 0,
    theme: 'lyrics_first',
    rubyGuide: null,
  },
};

const realWebSocket = globalThis.WebSocket;
let restore: (() => void)[] = [];

beforeEach(() => {
  FakeSocket.all = [];
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
  // A server with one room and the demo library.
  const get = spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/rooms/active') return { data: room, response: new Response() };
    if (path === '/songs/search') {
      return { data: { songs: library, online: [] }, response: new Response() };
    }
    return { response: new Response(null, { status: 404 }) };
  }) as never);
  const post = spyOn(api, 'POST').mockImplementation((async () => ({
    data: { guestId: 'g2', guestToken: 'tok', room },
    response: new Response(),
  })) as never);
  restore = [() => get.mockRestore(), () => post.mockRestore()];
});

afterEach(() => {
  globalThis.WebSocket = realWebSocket;
  for (const undo of restore) undo();
});

function renderRemote() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <ToastProvider>
          <Remote />
        </ToastProvider>
      </TooltipProvider>
    </QueryClientProvider>,
  );
}

/** The room socket, once open, after the hub's snapshot. */
async function joined(): Promise<FakeSocket> {
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  const socket = FakeSocket.all[0]!;
  act(() => socket.serve('room.snapshot', snapshot));
  return socket;
}

test('a guest joins with a name and an avatar, then queues a song from the library', async () => {
  renderRemote();
  const join = screen.getByRole('button', { name: 'Join' });
  expect(join).toHaveProperty('disabled', true);

  fireEvent.change(screen.getByRole('textbox', { name: 'Your name' }), {
    target: { value: '  Dana ' },
  });
  fireEvent.click(screen.getByRole('radio', { name: '🐸' }));
  fireEvent.click(join);

  expect(screen.getByText('Dana')).toBeTruthy();
  expect(JSON.parse(localStorage.getItem('encore.guest')!)).toMatchObject({
    nickname: 'Dana',
    avatar: { emoji: '🐸' },
  });
  expect(screen.getByRole('searchbox', { name: 'Search songs' })).toBeTruthy();
  const socket = await joined();
  expect(socket.url).toEndWith('/ws/room/r1?token=tok');
  const post = api.POST as unknown as { mock: { calls: unknown[][] } };
  expect(post.mock.calls[0]).toEqual([
    '/rooms/{roomId}/join',
    {
      params: { path: { roomId: 'r1' } },
      body: { nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } },
    },
  ]);

  fireEvent.click(await screen.findByRole('button', { name: /Gold Record Summer/ }));
  expect(socket.sent).toEqual([
    { type: 'queue.add', payload: { sourceType: 'local', songId: 'mock-4' } },
  ]);
});

test('the queue shows everyone’s requests, and a guest removes only their own', async () => {
  localStorage.setItem(
    'encore.guest',
    JSON.stringify({ nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } }),
  );
  renderRemote();
  const socket = await joined();

  const nowPlaying = screen.getByRole('region', { name: 'Now playing' });
  expect(nowPlaying.textContent).toContain('Neon Harbor');
  expect(nowPlaying.textContent).toContain('Ben singing');
  fireEvent.click(screen.getByRole('button', { name: /Queue/ }));
  const queue = within(await screen.findByRole('dialog', { name: 'Up next' }));
  expect(queue.getByText('Second Verse')).toBeTruthy();
  expect(queue.getByText('You')).toBeTruthy();
  expect(queue.queryByRole('button', { name: 'Remove Second Verse' })).toBeNull();
  fireEvent.click(queue.getByRole('button', { name: 'Remove Velvet Hour' }));
  expect(socket.sent).toEqual([{ type: 'queue.remove', payload: { queueItemId: 'q2' } }]);
});
