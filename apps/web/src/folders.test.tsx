import { afterEach, beforeEach, expect, mock, spyOn, test } from 'bun:test';

import { ToastProvider, TooltipProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';

import { api, type MusicFolder } from './api';
import { MusicFolders } from './folders';
import { webPlatform } from './platform';

// Invented folders: one set at startup, one on a drive that is unplugged.
const folders: MusicFolder[] = [
  { id: 'f1', path: '/Users/dana/Music', pinned: true, connected: true, songs: 1240 },
  { id: 'f2', path: '/Volumes/Party/Karaoke', pinned: false, connected: false, songs: 12 },
];

/** What `GET /library/browse` lists, by path: the places, a drive, and a folder in it. */
const listings: Record<string, unknown> = {
  '': {
    path: '',
    folders: [
      { name: 'Home', path: '/Users/dana' },
      { name: 'Party', path: '/Volumes/Party' },
    ],
  },
  '/Volumes/Party': {
    path: '/Volumes/Party',
    folders: [{ name: 'Duets', path: '/Volumes/Party/Duets' }],
  },
  '/Volumes/Party/Duets': { path: '/Volumes/Party/Duets', parent: '/Volumes/Party', folders: [] },
};

/** What `POST /library/folders` answers next: the folder, or a problem. */
let added: { status: number; body: unknown };
let calls: unknown[][] = [];
let restore: (() => void)[] = [];

beforeEach(() => {
  calls = [];
  added = {
    status: 201,
    body: { id: 'f3', path: '', pinned: false, connected: true, songs: 0 },
  };
  const get = spyOn(api, 'GET').mockImplementation((async (
    path: string,
    init?: { params?: { query?: { path?: string } } },
  ) => {
    if (path === '/library/folders') return { data: { folders }, response: new Response() };
    if (path === '/library/browse') {
      return { data: listings[init?.params?.query?.path ?? ''], response: new Response() };
    }
    return { response: new Response(null, { status: 404 }) };
  }) as never);
  const post = spyOn(api, 'POST').mockImplementation((async (
    path: string,
    init: { body: { path: string } },
  ) => {
    calls.push(['POST', path, init]);
    const ok = added.status < 400;
    return {
      data: ok ? { ...(added.body as object), path: init.body.path } : undefined,
      error: ok ? undefined : added.body,
      response: new Response(null, { status: added.status }),
    };
  }) as never);
  const remove = spyOn(api, 'DELETE').mockImplementation((async (path: string, init: unknown) => {
    calls.push(['DELETE', path, init]);
    return { response: new Response(null, { status: 204 }) };
  }) as never);
  restore = [() => get.mockRestore(), () => post.mockRestore(), () => remove.mockRestore()];
});

afterEach(() => {
  for (const undo of restore) undo();
  Reflect.deleteProperty(webPlatform, 'pickFolder');
});

/** Renders the Library's folder button and opens the Music folders dialog. */
async function openFolders() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <ToastProvider>
          <MusicFolders />
        </ToastProvider>
      </TooltipProvider>
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByRole('button', { name: 'Music folders' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'Music folders' }));
  await dialog.findByText('/Users/dana/Music');
  return dialog;
}

test('the dialog lists each folder with its songs or its unplugged drive', async () => {
  const dialog = await openFolders();
  expect(dialog.getByText('1,240 songs')).toBeTruthy();
  expect(dialog.getByText('Drive not connected')).toBeTruthy();
  // Set at startup: it stays; the others can be removed.
  expect(dialog.getByText('Set at startup')).toBeTruthy();
  expect(dialog.queryByRole('button', { name: 'Remove /Users/dana/Music' })).toBeNull();
  expect(dialog.getByRole('button', { name: 'Remove /Volumes/Party/Karaoke' })).toBeTruthy();
});

test('removing a folder takes its songs out, and says its files stay', async () => {
  const dialog = await openFolders();
  fireEvent.click(dialog.getByRole('button', { name: 'Remove /Volumes/Party/Karaoke' }));
  expect(await screen.findByText('Folder removed')).toBeTruthy();
  expect(
    screen.getByText(
      'Its songs left your library. The files in /Volumes/Party/Karaoke stay as they are.',
    ),
  ).toBeTruthy();
  expect(calls).toEqual([['DELETE', '/library/folders/{id}', { params: { path: { id: 'f2' } } }]]);
});

test('in the desktop app, Add folder opens its own dialog and adds the folder picked', async () => {
  const pick = mock(() => Promise.resolve<string | null>('/Volumes/Party/Duets'));
  Object.assign(webPlatform, { pickFolder: pick });
  const dialog = await openFolders();
  fireEvent.click(dialog.getByRole('button', { name: 'Add folder' }));
  expect(await screen.findByText('Folder added')).toBeTruthy();
  expect(calls).toEqual([['POST', '/library/folders', { body: { path: '/Volumes/Party/Duets' } }]]);

  // Cancelled: nothing to add.
  pick.mockImplementation(() => Promise.resolve(null));
  fireEvent.click(dialog.getByRole('button', { name: 'Add folder' }));
  await waitFor(() => expect(pick).toHaveBeenCalledTimes(2));
  expect(calls).toHaveLength(1);
});

test('in a browser, Add folder browses the server’s folders and adds the one shown', async () => {
  const dialog = await openFolders();
  fireEvent.click(dialog.getByRole('button', { name: 'Add folder' }));
  const browser = within(await screen.findByRole('dialog', { name: 'Add a music folder' }));
  expect(browser.getByText('Folders on the computer Encore runs on.')).toBeTruthy();
  // The places to start from can't be added themselves.
  fireEvent.click(await browser.findByRole('button', { name: 'Party' }));
  fireEvent.click(await browser.findByRole('button', { name: 'Duets' }));
  expect(await browser.findByText('No folders in here.')).toBeTruthy();
  fireEvent.click(browser.getByRole('button', { name: 'Up' }));
  expect(await browser.findByRole('button', { name: 'Duets' })).toBeTruthy();
  // Up from a drive goes back to the places.
  fireEvent.click(browser.getByRole('button', { name: 'Up' }));
  expect(await browser.findByRole('button', { name: 'Home' })).toBeTruthy();
  expect(browser.getByRole('button', { name: 'Add this folder' })).toHaveProperty('disabled', true);

  fireEvent.click(browser.getByRole('button', { name: 'Party' }));
  await browser.findByRole('button', { name: 'Duets' });
  fireEvent.click(browser.getByRole('button', { name: 'Add this folder' }));
  expect(await screen.findByText('Folder added')).toBeTruthy();
  expect(calls).toEqual([['POST', '/library/folders', { body: { path: '/Volumes/Party' } }]]);
});

test('a folder the server refuses says why', async () => {
  const detail = 'This folder is inside /Users/dana/Music, which is scanned already.';
  added = { status: 400, body: { title: 'Bad Request', status: 400, detail } };
  Object.assign(webPlatform, { pickFolder: () => Promise.resolve('/Users/dana/Music/Duets') });
  const dialog = await openFolders();
  fireEvent.click(dialog.getByRole('button', { name: 'Add folder' }));
  expect(await screen.findByText('Couldn’t add this folder')).toBeTruthy();
  expect(screen.getByText(detail)).toBeTruthy();
});
