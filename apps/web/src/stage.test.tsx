import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test';

import lyricsFixture from '@encore/protocol/fixtures/lyrics.json';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor } from '@testing-library/react';

import { FakeSocket } from '../test/fake-socket';
import { api } from './api';
import { library } from './mock';
import type { PlaybackState, QueueItem, Room, RoomSnapshot } from './room';
import { Route } from './routes/stage';

const Stage = Route.options.component!;
const song = library[0]!; // the fixture duet: "Light the paper lanterns" from 1 s to 4 s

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

const request = (id: string, title: string, singerName: string): QueueItem => ({
  id,
  guestId: 'g2',
  singerName,
  sourceType: 'local',
  songId: id === 'q1' ? song.id : `s-${id}`,
  title,
  artist: 'Encore Test Choir',
  keyShift: 0,
  vocalPreset: 'full_backing',
});

const clock = (status: PlaybackState['status'], mediaPosMs: number): PlaybackState => ({
  status,
  songId: song.id,
  mediaPosMs,
  serverTimestampMs: 0,
  tempo: 1,
  keyShift: 0,
  stemGains: { instrumental: 1, backing: 1, lead: 1 },
  lyricOffsetMs: 0,
  theme: 'lyrics_first',
  rubyGuide: null,
});

/** Waits for `text` to be the line being sung. */
const sung = async (text: string) =>
  waitFor(() =>
    expect(document.querySelector('[aria-current="true"]')?.textContent).toContain(text),
  );

const realWebSocket = globalThis.WebSocket;
let restoreGet = () => {};

beforeEach(() => {
  FakeSocket.all = [];
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket;
  const get = spyOn(api, 'GET').mockImplementation((async (path: string) => {
    if (path === '/rooms/active') return { data: room, response: new Response() };
    if (path === '/songs/{id}') return { data: song, response: new Response() };
    if (path === '/songs/{id}/lyrics') return { data: lyricsFixture, response: new Response() };
    return { response: new Response(null, { status: 404 }) };
  }) as never);
  restoreGet = () => get.mockRestore();
});

afterEach(() => {
  globalThis.WebSocket = realWebSocket;
  restoreGet();
});

test('the Stage follows the room: its song, clock, up next and join code', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <Stage />
    </QueryClientProvider>,
  );
  await waitFor(() => expect(FakeSocket.all[0]?.readyState).toBe(FakeSocket.OPEN));
  const socket = FakeSocket.all[0]!;
  expect(socket.url).toEndWith('/ws/room/r1'); // it watches: no token

  // Nothing playing: the code, large, to pick a song.
  const snapshot: RoomSnapshot = {
    roomId: 'r1',
    settings: room.settings,
    guests: [],
    queue: [],
    current: null,
    playback: { ...clock('idle', 0), songId: null },
  };
  act(() => socket.serve('room.snapshot', snapshot));
  expect(screen.getByText('Scan to pick a song')).toBeTruthy();
  expect(screen.getByRole('img', { name: `QR code for ${room.joinUrl}` })).toBeTruthy();
  expect(screen.getByText('KR4F')).toBeTruthy();

  // Ada's song starts, paused 2 s in: the first line is being sung.
  act(() =>
    socket.serve('queue.updated', {
      items: [request('q2', 'Velvet Hour', 'Ben')],
      nextUp: null,
      current: request('q1', song.title, 'Ada'),
    }),
  );
  act(() => socket.serve('playback.state', clock('paused', 2000)));
  expect(screen.getByText('Ada singing')).toBeTruthy();
  expect(screen.getByText('Velvet Hour, Ben')).toBeTruthy();
  await sung('Light the paper lanterns');

  // The host seeks to the chorus.
  act(() => socket.serve('playback.state', clock('paused', 15_000)));
  await sung('Let them fly');
});
