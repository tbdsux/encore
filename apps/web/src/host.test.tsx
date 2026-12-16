import { afterEach, beforeEach, expect, mock, spyOn, test } from 'bun:test';

import { ToastProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';

import { api, storedHostToken, storeHostToken } from './api';
import { HostLock, HostPinSetting } from './host';
import type { Room, RoomHandle, RoomSnapshot, Session } from './room';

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
const session: Session = { guestId: 'g1', guestToken: 'tok', room };
const hostToken = { token: 'h2', expiresAt: '2099-01-01T00:00:00Z' };

let calls: unknown[][] = [];
let restore: (() => void)[] = [];
beforeEach(() => {
  calls = [];
  const answer = (async (...args: unknown[]) => {
    calls.push(args);
    if (args[0] === '/auth/host-pin') return { data: hostToken, response: new Response() };
    if (args[0] === '/rooms') {
      return { data: { ...session, guestToken: 'tok2', hostToken }, response: new Response() };
    }
    return { data: { ...room.settings, hostPinEnabled: true }, response: new Response() };
  }) as never;
  const post = spyOn(api, 'POST').mockImplementation(answer);
  const patch = spyOn(api, 'PATCH').mockImplementation(answer);
  restore = [() => post.mockRestore(), () => patch.mockRestore()];
});
afterEach(() => {
  for (const undo of restore) undo();
});

/** No dialog open: Base UI keeps a closing one, marked closed, in the DOM. */
const noDialog = () =>
  expect(screen.queryByRole('dialog')?.hasAttribute('data-closed') ?? true).toBe(true);

const wrap = (ui: ReactNode) => (
  <QueryClientProvider client={new QueryClient()}>
    <ToastProvider>{ui}</ToastProvider>
  </QueryClientProvider>
);

test('the host turns a PIN on, which keeps this screen the host with a new token, and off', async () => {
  const { rerender } = render(wrap(<HostPinSetting session={session} enabled={false} />));
  fireEvent.click(screen.getByRole('switch', { name: 'Host PIN' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Turn on a host PIN' }));
  fireEvent.change(dialog.getByLabelText('New 4-digit PIN'), { target: { value: '4821' } });
  fireEvent.click(dialog.getByRole('button', { name: 'Turn on' }));
  await waitFor(noDialog);
  expect(calls).toEqual([
    [
      '/rooms/{roomId}/settings',
      {
        params: { path: { roomId: 'r1' } },
        headers: { Authorization: 'Bearer tok' },
        body: { hostPinEnabled: true, hostPin: '4821' },
      },
    ],
    ['/auth/host-pin', { body: { pin: '4821' } }],
  ]);
  expect(storedHostToken()).toEqual(hostToken);

  rerender(wrap(<HostPinSetting session={session} enabled />));
  expect(screen.getByRole('button', { name: 'Change' })).toBeTruthy();
  fireEvent.click(screen.getByRole('switch', { name: 'Host PIN' }));
  // happy-dom's label forwards the click to the switch's hidden input: a second, same change.
  await waitFor(() => expect(calls.length).toBeGreaterThan(2));
  for (const call of calls.slice(2))
    expect(call[1]).toMatchObject({ body: { hostPinEnabled: false } });
});

const handle = (view: Partial<RoomHandle>): RoomHandle => ({
  status: 'live',
  playbackAt: 0,
  send: () => true,
  rejoin: mock(),
  ...view,
});

const snapshot = (role: 'host' | 'guest', hostPinEnabled: boolean): RoomSnapshot => ({
  roomId: 'r1',
  settings: { ...room.settings, hostPinEnabled },
  guests: [
    { id: 'g1', nickname: 'Host', avatar: { emoji: '🎤', color: '#f6c159' }, deviceRole: role },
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
});

test('a host screen with its token shows no lock; one without asks for the PIN', async () => {
  storeHostToken({ token: 'h1', expiresAt: '2099-01-01T00:00:00Z' });
  const { rerender } = render(
    wrap(<HostLock room={handle({ session, state: snapshot('host', true) })} />),
  );
  noDialog();

  // The token expired, or a new PIN ended it: the PIN gets a new one; the role is still its own.
  storeHostToken(undefined);
  const same = handle({ session, state: snapshot('host', true) });
  rerender(wrap(<HostLock room={same} />));
  const dialog = within(await screen.findByRole('dialog', { name: 'Host the party' }));
  fireEvent.change(dialog.getByLabelText('Host PIN'), { target: { value: '4821' } });
  fireEvent.click(dialog.getByRole('button', { name: 'Host' }));
  await waitFor(noDialog);
  expect(calls).toEqual([['/auth/host-pin', { body: { pin: '4821' } }]]);
  expect(same.rejoin).not.toHaveBeenCalled();
});

test('a screen that lost the host’s role, or found a PIN on at start, hosts again with it', async () => {
  const demoted = handle({ session, state: snapshot('guest', true) });
  render(wrap(<HostLock room={demoted} />));
  const dialog = within(await screen.findByRole('dialog', { name: 'Host the party' }));
  fireEvent.click(dialog.getByRole('button', { name: 'Close' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Enter host PIN' }));
  fireEvent.change(await screen.findByLabelText('Host PIN'), { target: { value: '4821' } });
  fireEvent.click(screen.getByRole('button', { name: 'Host' }));
  await waitFor(() => expect(demoted.rejoin).toHaveBeenCalled());
  expect(calls.map((call) => call[0])).toEqual(['/auth/host-pin', '/rooms']);
  expect(calls[1]![1]).toEqual({ headers: { Authorization: 'Bearer h2' }, body: undefined });
  expect(JSON.parse(localStorage.getItem('encore:room-host')!).guestToken).toBe('tok2');
});
