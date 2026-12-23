import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test';

import type { Manifest } from '@encore/protocol';
import { PROTOCOL_VERSION } from '@encore/protocol';
import { ToastProvider, TooltipProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';

import { FakeSocket } from '../test/fake-socket';
import { api } from './api';
import { library } from './mock';
import type { QueueItem, Room, RoomSnapshot } from './room';
import { Route } from './routes/index';

const Controller = Route.options.component!;

const room: Room = {
  id: 'r1',
  code: 'KR4F',
  joinUrl: 'http://192.168.1.5:8080/remote?room=KR4F',
  settings: { fairRotation: true, hostPinEnabled: false, stageTheme: 'lyrics_first' },
};

const snapshot: RoomSnapshot = {
  roomId: 'r1',
  settings: room.settings,
  guests: [
    { id: 'g1', nickname: 'Host', avatar: { emoji: '🎤', color: '#f6c159' }, deviceRole: 'host' },
  ],
  queue: [],
  current: null,
  playback: {
    status: 'idle',
    songId: null,
    mediaPosMs: 0,
    serverTimestampMs: 0,
    tempo: 1,
    keyShift: 0,
    stemGains: { instrumental: 1, backing: 1, lead: 1 },
    lyricOffsetMs: 0,
    theme: 'lyrics_first',
    rubyGuide: null,
  },
};

/** A folder bundle ksong split, whose word sync kept 53 of 68 lines. */
const bundle = (id: string, title: string, alignment = { lines: 68, aligned: 53 }): Manifest => ({
  ...library[1]!,
  id,
  title,
  source: { type: 'external_adapter', reference: 'https://example.test/watch?v=1' },
  capabilities: { ...library[1]!.capabilities, hasThreeStems: true, hasWordSync: true },
  alignment,
});

/** Whether the server has ffmpeg. */
let ffmpegFound = true;
/** What `GET /songs/search` answers. */
let found: { songs: Manifest[]; offline: string[] };
const realWebSocket = globalThis.WebSocket;
let restore: (() => void)[] = [];

/** Enough of Web Audio for the click that queues a song to unlock it. */
class FakeAudioContext {
  resume = () => Promise.resolve();
}

beforeEach(() => {
  FakeSocket.all = [];
  ffmpegFound = true;
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
  Object.assign(globalThis, { AudioContext: FakeAudioContext });
  const info = {
    protocolVersion: PROTOCOL_VERSION,
    serverVersion: '0.1.0',
    capabilities: {
      lrclibMirrorReady: true,
      hostPinEnabled: false,
      get ffmpegFound() {
        return ffmpegFound; // as the test set it
      },
    },
  };
  const get = spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/system/info') return { data: info, response: new Response() };
    if (path === '/rooms/active') return { data: room, response: new Response() };
    if (path === '/songs/search') return { data: found, response: new Response() };
    return { response: new Response(null, { status: 404 }) };
  }) as never);
  const post = spyOn(api, 'POST').mockImplementation((async () => ({
    data: { guestId: 'g1', guestToken: 'tok', room },
    response: new Response(),
  })) as never);
  restore = [() => get.mockRestore(), () => post.mockRestore()];
});

afterEach(() => {
  globalThis.WebSocket = realWebSocket;
  Reflect.deleteProperty(globalThis, 'AudioContext');
  for (const undo of restore) undo();
});

/** Renders the Controller, once in the party. */
async function renderController(): Promise<FakeSocket> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <ToastProvider>
          <Controller />
        </ToastProvider>
      </TooltipProvider>
    </QueryClientProvider>,
  );
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  const socket = FakeSocket.all[0]!;
  act(() => socket.serve('room.snapshot', snapshot));
  return socket;
}

test('a song on an unplugged drive is dimmed and can’t be queued; the others can', async () => {
  const [, neon, velvet] = library;
  found = { songs: [neon!, velvet!], offline: [velvet!.id] };
  const socket = await renderController();
  const unplugged = await screen.findByRole('button', { name: /^Velvet Hour/ });
  expect(unplugged.textContent).toContain('Drive not connected');
  expect(unplugged).toHaveProperty('disabled', true);
  fireEvent.click(unplugged);
  expect(socket.sent).toEqual([]);

  fireEvent.click(screen.getByRole('button', { name: /^Neon Harbor.*add to queue$/ }));
  expect(socket.sent).toEqual([{ type: 'queue.add', payload: { songId: neon!.id } }]);
});

test('a folder bundle opens its Review sheet: through Needs review, else its More button', async () => {
  found = {
    songs: [
      bundle('b-1', 'Paper Comet'),
      bundle('b-2', 'Glass Lantern', { lines: 34, aligned: 33 }),
    ],
    offline: [],
  };
  await renderController();
  const review = await screen.findByRole('button', { name: 'Needs review: review Paper Comet' });
  expect(screen.queryByRole('button', { name: /Needs review: review Glass Lantern/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'More for Glass Lantern' })).toBeTruthy();
  fireEvent.click(review);
  const sheet = within(await screen.findByRole('dialog', { name: 'Review Paper Comet' }));
  expect(sheet.getByRole('button', { name: 'Remove from library' })).toBeTruthy();
});

test('an empty library asks for the folder the music is in', async () => {
  found = { songs: [], offline: [] };
  await renderController();
  expect(
    await screen.findByText('Your library is empty. Add the folder your music is in.'),
  ).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Add folder' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Music folders' })).toBeTruthy();
});

test('without ffmpeg the library says what is missing, not that it is empty', async () => {
  found = { songs: [], offline: [] };
  ffmpegFound = false;
  await renderController();
  const notice = await screen.findByText(/needs ffmpeg to read your music/);
  expect(notice.textContent).toContain('brew install ffmpeg');
  expect(screen.queryByText(/Your library is empty/)).toBeNull();
});

/** A request in the queue, by the host's guest. */
const request = (id: string, title: string, more: Partial<QueueItem> = {}): QueueItem => ({
  id,
  guestId: 'g1',
  singerName: 'Dana',
  songId: `s-${id}`,
  title,
  keyShift: 0,
  vocalPreset: 'full_backing',
  ...more,
});

test('the host moves requests up and down the queue, and sees how each is sung', async () => {
  found = { songs: [], offline: [] };
  const socket = await renderController();
  const ben = { ...snapshot.guests[0]!, id: 'g2', nickname: 'Ben' };
  const duet = { keyShift: -2, vocalPreset: 'guide_vocals', duetPartnerId: 'g2' } as const;
  act(() =>
    socket.serve('room.snapshot', {
      ...snapshot,
      guests: [...snapshot.guests, ben],
      queue: [request('q1', 'Neon Harbor'), request('q2', 'Velvet Hour', duet)],
    }),
  );
  expect(screen.getByText('Dana & Ben')).toBeTruthy();
  expect(screen.getByText('Key -2, Guide vocals')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Move Neon Harbor up' })).toHaveProperty(
    'disabled',
    true,
  );
  expect(screen.getByRole('button', { name: 'Move Velvet Hour down' })).toHaveProperty(
    'disabled',
    true,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Move Velvet Hour up' }));
  fireEvent.click(screen.getByRole('button', { name: 'Move Neon Harbor down' }));
  expect(socket.sent).toEqual([
    { type: 'queue.reorder', payload: { queueItemId: 'q2', newIndex: 0 } },
    { type: 'queue.reorder', payload: { queueItemId: 'q1', newIndex: 1 } },
  ]);
});
