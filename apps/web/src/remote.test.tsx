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
    stageTheme: 'lyrics_first',
  },
};

const request = (id: string, guestId: string, singerName: string, title: string): QueueItem => ({
  id,
  guestId,
  singerName,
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
/** Ids of the songs whose drive is not connected. */
let offline: string[] = [];

beforeEach(() => {
  FakeSocket.all = [];
  offline = [];
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
  // A server with one room and the demo library.
  const get = spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/rooms/active') return { data: room, response: new Response() };
    if (path === '/songs/search') {
      return { data: { songs: library, offline }, response: new Response() };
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

  fireEvent.click(await screen.findByRole('button', { name: /Gold Record Summer.*add to queue$/ }));
  expect(socket.sent).toEqual([{ type: 'queue.add', payload: { songId: 'mock-4' } }]);
});

test('a song on an unplugged drive is dimmed and can’t be queued', async () => {
  offline = ['mock-4'];
  localStorage.setItem(
    'encore.guest',
    JSON.stringify({ nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } }),
  );
  renderRemote();
  const socket = await joined();
  const tile = await screen.findByRole('button', { name: /^Gold Record Summer/ });
  expect(tile.textContent).toContain('Drive not connected');
  expect(tile.textContent).not.toContain('add to queue');
  expect(tile).toHaveProperty('disabled', true);
  fireEvent.click(tile);
  expect(socket.sent).toEqual([]);
  expect(screen.getByRole('button', { name: /Velvet Hour.*add to queue$/ })).toHaveProperty(
    'disabled',
    false,
  );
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

test('a guest picks the key, vocals and duet partner before queueing a song', async () => {
  localStorage.setItem(
    'encore.guest',
    JSON.stringify({ nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } }),
  );
  renderRemote();
  const socket = await joined();
  fireEvent.click(await screen.findByRole('button', { name: 'Options for Gold Record Summer' }));
  const sheet = within(await screen.findByRole('dialog', { name: 'Gold Record Summer' }));
  const partner = sheet.getByRole('combobox', { name: 'Sing with' });
  expect([...partner.children].map((option) => option.textContent)).toEqual([
    'Just me',
    '🎤 Host',
    '🐙 Ben',
  ]);
  fireEvent.change(partner, { target: { value: 'g3' } });
  fireEvent.change(sheet.getByRole('combobox', { name: 'Vocals' }), {
    target: { value: 'guide_vocals' },
  });
  fireEvent.change(sheet.getByRole('slider', { name: 'Key' }), { target: { value: '-2' } });
  fireEvent.click(sheet.getByRole('button', { name: 'Add to queue' }));
  expect(socket.sent).toEqual([
    {
      type: 'queue.add',
      payload: {
        songId: 'mock-4',
        keyShift: -2,
        vocalPreset: 'guide_vocals',
        duetPartnerId: 'g3',
      },
    },
  ]);
  // The toast is a dialog too. A boolean: a failed check on an element prints the whole page.
  await waitFor(() =>
    expect(screen.queryByRole('dialog', { name: 'Gold Record Summer' }) === null).toBe(true),
  );

  // A song without stems has no vocals to set.
  fireEvent.click(screen.getByRole('button', { name: 'Options for Slow Dance Static' }));
  const plain = within(await screen.findByRole('dialog', { name: 'Slow Dance Static' }));
  expect(plain.queryByRole('combobox', { name: 'Vocals' })).toBeNull();
});

test('a guest moves their own request ahead of their earlier one, never past anyone else’s', async () => {
  localStorage.setItem(
    'encore.guest',
    JSON.stringify({ nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } }),
  );
  renderRemote();
  const socket = await joined();
  const mine = { ...request('q4', 'g2', 'Dana', 'Last Train Home'), duetPartnerId: 'g3' };
  act(() =>
    socket.serve('queue.updated', { items: [...snapshot.queue, mine], current: snapshot.current }),
  );
  fireEvent.click(screen.getByRole('button', { name: /Queue/ }));
  const queue = within(await screen.findByRole('dialog', { name: 'Up next' }));
  expect(queue.getByText('You & Ben')).toBeTruthy();
  expect(queue.getAllByRole('button', { name: /^Move/ })).toHaveLength(1);
  fireEvent.click(queue.getByRole('button', { name: 'Move Last Train Home up' }));
  expect(socket.sent).toEqual([
    { type: 'queue.reorder', payload: { queueItemId: 'q4', newIndex: 0 } },
  ]);
});

/** What openapi-fetch resolves with for a problem answer. */
const problem = (status: number, detail: string) => ({
  error: { title: 'No', status, detail },
  response: new Response(null, { status }),
});

test('a guest hosts with the host PIN: wrong PINs and a lockout say so, then skip and remove work', async () => {
  const dana = { nickname: 'Dana', avatar: { emoji: '🐸', color: '#5fd38d' } };
  localStorage.setItem('encore.guest', JSON.stringify(dana));
  const hostToken = { token: 'h1', expiresAt: '2099-01-01T00:00:00Z' };
  const pins = [
    problem(403, 'That is not the host PIN.'),
    problem(429, 'Too many wrong PINs: try again in 5 minutes.'),
    { data: hostToken, response: new Response() },
  ];
  const post = (api.POST as unknown as ReturnType<typeof spyOn>).mockImplementation((async (
    path: string,
  ) => {
    if (path === '/auth/host-pin') return pins.shift();
    const guestToken = path === '/rooms' ? 'host-tok' : 'tok';
    return { data: { guestId: 'g2', guestToken, room, hostToken }, response: new Response() };
  }) as never);
  renderRemote();
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  const pinOn = { ...snapshot, settings: { ...snapshot.settings, hostPinEnabled: true } };
  act(() => FakeSocket.all[0]!.serve('room.snapshot', pinOn));

  // A guest has no host controls; the PIN is the way to them.
  expect(screen.queryByRole('button', { name: 'Skip to the next song' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Host? Enter PIN' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Host the party' }));
  const pin = dialog.getByLabelText('Host PIN');
  fireEvent.change(pin, { target: { value: '0a00' } });
  expect(pin).toHaveProperty('value', '000');
  fireEvent.change(pin, { target: { value: '0000' } });
  fireEvent.click(dialog.getByRole('button', { name: 'Host' }));
  expect((await dialog.findByRole('alert')).textContent).toBe('That is not the host PIN.');
  fireEvent.click(dialog.getByRole('button', { name: 'Host' }));
  await waitFor(() => expect(dialog.getByRole('alert').textContent).toContain('5 minutes'));
  fireEvent.change(pin, { target: { value: '4821' } });
  fireEvent.click(dialog.getByRole('button', { name: 'Host' }));

  // The phone hosts under its own name, then rejoins as the host.
  await waitFor(() => expect(FakeSocket.all[1]?.readyState).toBe(FakeSocket.OPEN));
  expect(post.mock.calls.at(-1)).toEqual([
    '/rooms',
    { headers: { Authorization: 'Bearer h1' }, body: { ...dana, guestToken: 'tok' } },
  ]);
  const socket = FakeSocket.all[1]!;
  expect(socket.url).toEndWith('?token=host-tok');
  const asHost = structuredClone(pinOn);
  asHost.guests[1]!.deviceRole = 'host'; // Dana
  act(() => socket.serve('room.snapshot', asHost));
  expect(screen.getByText('Host')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Host? Enter PIN' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Skip to the next song' }));
  fireEvent.click(screen.getByRole('button', { name: /Queue/ }));
  const queue = within(await screen.findByRole('dialog', { name: 'Up next' }));
  fireEvent.click(queue.getByRole('button', { name: 'Remove Second Verse' }));
  expect(socket.sent).toEqual([
    { type: 'playback.command', payload: { action: 'next' } },
    { type: 'queue.remove', payload: { queueItemId: 'q3' } },
  ]);
});
