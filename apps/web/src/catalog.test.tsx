import { expect, mock, spyOn, test } from 'bun:test';

import type { Manifest } from '@encore/protocol';
import { ToastProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';

import {
  api,
  type CatalogEntry,
  type CatalogMore,
  type CatalogPack,
  catalogPacksQuery,
  catalogQuery,
  type CatalogStatus,
  type Job,
  jobsQuery,
  songQuery,
  type SystemInfo,
  systemInfoQuery,
} from './api';
import {
  about,
  CatalogPanel,
  changedSongs,
  entryBadges,
  jobDurations,
  queueSummary,
  retryable,
  rowStatus,
} from './catalog';
import { library } from './mock';

/** A server with everything set up; `more` and `caps` take parts away. */
const serverInfo = (
  more: Partial<SystemInfo> = {},
  caps: Partial<SystemInfo['capabilities']> = {},
): SystemInfo => ({
  protocolVersion: 1,
  serverVersion: '0.1.0',
  capabilities: {
    ytDlpAvailable: true,
    lrclibMirrorReady: false,
    hostPinEnabled: false,
    guestDownloadsAllowed: true,
    ...caps,
  },
  ytDlpVersion: '2026.11.30',
  musicFolder: true,
  ...more,
});

const classics: CatalogPack = {
  id: 'classics',
  title: 'Karaoke Classics',
  description: 'Favourites',
  count: 3,
};

/** Renders `ui` over a query cache holding `server`, `packs`, `entries` and `jobs`. */
function renderWith(
  ui: ReactNode,
  server: SystemInfo,
  entries: CatalogEntry[] = [],
  jobs: Job[] = [],
  packs = [classics],
) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(catalogPacksQuery.queryKey, packs);
  client.setQueryData(catalogQuery().queryKey, entries);
  for (const p of packs) client.setQueryData(catalogQuery({ pack: p.id }).queryKey, entries);
  client.setQueryData(systemInfoQuery.queryKey, server);
  client.setQueryData(jobsQuery.queryKey, jobs);
  client.setQueryData(songQuery('s-split').queryKey, {
    ...library[0]!,
    id: 's-split',
    title: 'Song split',
  });
  return render(
    <QueryClientProvider client={client}>
      <ToastProvider>{ui}</ToastProvider>
    </QueryClientProvider>,
  );
}

const entry = (status: CatalogStatus, more: Partial<CatalogEntry> = {}): CatalogEntry => ({
  id: `song-${status}`,
  title: `Song ${status}`,
  artist: 'ABBA',
  year: 1975,
  genres: ['Pop'],
  duet: false,
  packs: ['classics'],
  status,
  ...more,
});

const MIN = 60_000;
const NOW = Date.parse('2026-12-08T20:00:00Z');
/** `ms` before NOW, as the server writes times. */
const ago = (ms: number) => new Date(NOW - ms).toISOString();

const job = (id: string, more: Partial<Job> = {}): Job => ({
  id,
  type: 'offline_download',
  status: 'queued',
  ...more,
});
/** A done job that ran `ms`, ending `end` before NOW. */
const done = (id: string, type: Job['type'], ms: number, end = 0): Job =>
  job(id, { type, status: 'done', startedAt: ago(end + ms), finishedAt: ago(end) });

test('a row says whether its fetch waits or runs', () => {
  const cases: [CatalogEntry, string | undefined][] = [
    [entry('new'), undefined],
    [entry('ready', { songId: 's' }), undefined],
    [entry('queued', { job: { status: 'queued', ahead: 3 } }), 'Waiting (3 ahead)'],
    // Nothing ahead yet it waits: the error line says why, e.g. the music folder is offline.
    [entry('queued', { job: { status: 'queued', ahead: 0 } }), 'Waiting'],
    [entry('fetching', { job: { status: 'running', ahead: 0 } }), 'Fetching…'],
    // A server too old to report the job.
    [entry('queued'), 'Queued'],
  ];
  for (const [e, label] of cases) expect(rowStatus(e)).toBe(label);
});

test('lengths read roughly, in seconds, minutes or hours', () => {
  expect([20_000, 40_000, 4 * MIN, 59 * MIN, 2 * 60 * MIN, 9880_000].map(about)).toEqual([
    '~20 s',
    '~40 s',
    '~4 min',
    '~59 min',
    '~2 h',
    '~2 h 45 min',
  ]);
});

test('a fetch takes the mean of the last 5 done ones, else a guess', () => {
  expect(jobDurations([])).toEqual({ offline_download: 20_000 });
  const jobs = [
    done('d1', 'offline_download', 20_000),
    job('d2', { status: 'failed', startedAt: ago(MIN), finishedAt: ago(0) }),
    done('d3', 'offline_download', 30_000),
    done('d4', 'offline_download', 30_000),
    done('d5', 'offline_download', 40_000),
    done('d6', 'offline_download', 30_000),
    done('d7', 'offline_download', 10 * MIN), // older than the last 5
  ];
  expect(jobDurations(jobs)).toEqual({ offline_download: 30_000 });
});

/** Names a job's song by its id, in capitals. */
const title = (j: Job) => (j.songId ?? j.catalogId ?? '').toUpperCase();

test('the strip names what runs and what waits', () => {
  const fetch = job('f', { status: 'running', catalogId: 'waterloo' });
  const waiting = Array.from({ length: 12 }, (_, i) => job(`q${i}`, { catalogId: `c${i}` }));
  expect(queueSummary([], title)).toBeUndefined();
  expect(queueSummary([done('d', 'offline_download', MIN)], title)).toBeUndefined();
  expect(queueSummary([fetch], title)).toBe('Getting WATERLOO…');
  // Each waiting fetch takes the guess, ~20 s, with none done yet.
  expect(queueSummary([fetch, ...waiting], title)).toBe('Getting WATERLOO… · 12 waiting (~4 min)');
});

test('Retry failed counts failed jobs a newer one has not replaced', () => {
  const jobs = [
    job('a2', { status: 'done', songId: 'a' }),
    job('b1', { status: 'failed', songId: 'b' }),
    job('a1', { status: 'failed', songId: 'a' }),
    job('c2', { type: 'offline_download', status: 'failed', catalogId: 'c' }),
    job('c1', { type: 'offline_download', status: 'failed', catalogId: 'c' }),
  ];
  expect(retryable(jobs)).toBe(2);
});

test('badges name a duet, stems, word sync and a song that needs review', () => {
  const caps = {
    hasThreeStems: false,
    hasTwoStems: true,
    hasWordSync: false,
    hasPitchMap: false,
    hasVideo: false,
    videoHasBurnedLyrics: false,
  };
  expect(entryBadges(entry('new'))).toEqual([]);
  expect(entryBadges(entry('needs_review', { duet: true, capabilities: caps }))).toEqual([
    'Duet',
    'Stems',
    'Needs review',
  ]);
  expect(
    entryBadges(
      entry('ready', { capabilities: { ...caps, hasThreeStems: true, hasWordSync: true } }),
    ),
  ).toEqual(['Stems', 'Word sync']);
});

test('a song is stale once its entry gets it or changes status, not when first seen', () => {
  const seen = new Map<string, string>();
  expect(changedSongs(seen, [entry('fetching'), entry('ready', { songId: 's-ready' })])).toEqual(
    [],
  );
  expect(
    changedSongs(seen, [
      entry('in_library', { id: 'song-fetching', songId: 's-new' }),
      entry('ready', { songId: 's-ready' }),
    ]),
  ).toEqual(['s-new']);
  expect(changedSongs(seen, [entry('ready', { id: 'song-fetching', songId: 's-new' })])).toEqual([
    's-new',
  ]);
});

test('the panel lists catalog songs and adds a fetched one to the queue', async () => {
  const song: Manifest = { ...library[0]!, id: 'abc' };
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(catalogPacksQuery.queryKey, [
    { id: 'classics', title: 'Karaoke Classics', description: 'Favourites', count: 3 },
  ]);
  client.setQueryData(catalogQuery().queryKey, [
    entry('new'),
    entry('unavailable', { error: 'No synced lyrics were found for this song.' }),
    entry('fetching'),
    entry('in_library', { songId: song.id }),
  ]);
  client.setQueryData(systemInfoQuery.queryKey, serverInfo());
  client.setQueryData(songQuery(song.id).queryKey, song);
  const onAdd = mock<(song: Manifest) => void>(() => {});

  render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <CatalogPanel onAdd={onAdd} />
      </ToastProvider>
    </QueryClientProvider>,
  );

  expect(screen.getByRole('button', { name: /Karaoke Classics/ })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Get Song new' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Get Song unavailable' })).toBeTruthy();
  expect(screen.getByText('No synced lyrics were found for this song.')).toBeTruthy();
  expect(screen.getByText('Fetching…')).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: 'Add Song in_library to the queue' }));
  await waitFor(() => expect(onAdd).toHaveBeenCalled());
  expect(onAdd.mock.calls[0]![0]).toEqual(song);
});

test('the notice says what the server lacks and how to fix it, else just what it runs', () => {
  const cases: [SystemInfo, string[]][] = [
    [serverInfo(), ['yt-dlp 2026.11.30']],
    [
      serverInfo({ ytDlpVersion: undefined }, { ytDlpAvailable: false }),
      ['Install yt-dlp to get songs: brew install yt-dlp.'],
    ],
    [
      serverInfo({ musicFolder: false }),
      ['Choose a music folder: catalog songs are saved into it.', 'yt-dlp 2026.11.30'],
    ],
  ];
  for (const [server, lines] of cases) {
    const { unmount } = renderWith(<CatalogPanel onAdd={() => {}} />, server);
    const notice = screen.getByRole('status');
    expect(Array.from(notice.children, (line) => line.textContent)).toEqual(lines);
    unmount();
  }

  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo({}, { ytDlpAvailable: false }));
  expect(screen.getByRole('status').querySelector('code')?.textContent).toBe('brew install yt-dlp');
});

test('without a music folder the notice offers to choose one', () => {
  const choose = mock(() => {});
  renderWith(
    <CatalogPanel onAdd={() => {}} onChooseFolder={choose} />,
    serverInfo({ musicFolder: false }),
  );
  fireEvent.click(screen.getByRole('button', { name: 'Choose folder' }));
  expect(choose).toHaveBeenCalled();
});

test('without yt-dlp, Get and Get pack are off and say why', () => {
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo({}, { ytDlpAvailable: false }), [
    entry('new'),
    entry('failed'),
  ]);
  fireEvent.click(screen.getByRole('button', { name: /Karaoke Classics/ }));
  const reason = 'Install yt-dlp to get songs: brew install yt-dlp.';
  for (const name of ['Get Song new', 'Get Song failed', 'Get pack']) {
    const button = screen.getByRole('button', { name });
    expect(button).toHaveProperty('disabled', true);
    expect(button.getAttribute('title')).toBe(reason);
  }
});

const has = (name: string | RegExp) => screen.queryByRole('button', { name }) !== null;

/** Answers every `api.POST` with `data` while `run` goes, and returns the calls. */
async function posting(data: unknown, run: () => Promise<void>) {
  const post = spyOn(api, 'POST').mockResolvedValue({ data, response: new Response() } as never);
  // Refreshes after each action: nothing answers.
  const get = spyOn(api, 'GET').mockResolvedValue({ response: new Response() } as never);
  try {
    await run();
    return post.mock.calls;
  } finally {
    post.mockRestore();
    get.mockRestore();
  }
}

test('rows that wait or run offer Cancel; fetched songs offer Add', async () => {
  const entries = [
    entry('queued', { job: { status: 'queued', ahead: 2 } }),
    entry('fetching', { job: { status: 'running', ahead: 0 } }),
    entry('in_library', { songId: 's-lib' }),
  ];
  const jobs = [
    job('dl-old', { status: 'cancelled', catalogId: 'song-queued' }),
    job('dl-q', { catalogId: 'song-queued' }),
    job('dl-r', { status: 'running', catalogId: 'song-fetching' }),
  ];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries, jobs);

  expect(screen.getByText('Waiting (2 ahead)')).toBeTruthy();
  expect([has('Cancel Song queued'), has('Add Song queued to the queue')]).toEqual([true, false]);
  expect(has('Cancel Song fetching')).toBe(true);
  expect([has('Add Song in_library to the queue'), has('Cancel Song in_library')]).toEqual([
    true,
    false,
  ]);

  const calls = await posting(job('dl-q', { status: 'cancelled' }), async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Cancel Song queued' }));
    await waitFor(() => expect(api.POST).toHaveBeenCalledTimes(1));
  });
  expect(calls).toEqual([['/jobs/{id}/cancel', { params: { path: { id: 'dl-q' } } }]] as never);
});

test('the strip shows the queue and offers Stop all and Retry failed', async () => {
  const entries = [entry('fetching', { id: 'waterloo', title: 'Waterloo' })];
  const jobs = [
    job('dl', { status: 'running', catalogId: 'waterloo' }),
    job('dl-q', { catalogId: 'fernando' }),
    job('dl-f', { status: 'failed', catalogId: 'sos' }),
  ];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries, jobs);
  expect(screen.getByText('Getting Waterloo… · 1 waiting (~20 s)')).toBeTruthy();

  const calls = await posting({ jobs: [] }, async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Stop all' }));
    fireEvent.click(screen.getByRole('button', { name: 'Retry failed (1)' }));
    await waitFor(() => expect(api.POST).toHaveBeenCalledTimes(2));
  });
  expect(calls).toEqual([['/jobs/cancel', { body: {} }], ['/jobs/retry-failed']] as never);
});

test('the strip hides while no job waits, runs or can be retried', () => {
  renderWith(
    <CatalogPanel onAdd={() => {}} />,
    serverInfo(),
    [],
    [done('d', 'offline_download', MIN)],
  );
  expect(screen.queryByRole('button', { name: 'Stop all' })).toBeNull();
  expect(screen.queryByRole('button', { name: /Retry failed/ })).toBeNull();
});

test('Get pack asks first, with the songs it gets and how long they take', async () => {
  const entries = [entry('new'), entry('failed'), entry('ready', { songId: 's' })];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries);
  fireEvent.click(screen.getByRole('button', { name: /Karaoke Classics/ }));

  fireEvent.click(screen.getByRole('button', { name: 'Get pack' }));
  const dialog = await screen.findByRole('dialog', { name: 'Get Karaoke Classics?' });
  // Two songs, each fetched in ~20 s.
  expect(dialog.textContent).toContain('2 songs, ~40 s to get.');
  const calls = await posting({ jobs: [] }, async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(api.POST).not.toHaveBeenCalled();
    expect(dialog.hasAttribute('data-closed')).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: 'Get pack' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Get' }));
    await waitFor(() => expect(api.POST).toHaveBeenCalled());
  });
  expect(calls).toEqual([
    ['/catalog/packs/{pack}/fetch', { params: { path: { pack: 'classics' } } }],
  ] as never);
});

test('a Mine pill appears once the user has added songs', () => {
  const mine: CatalogPack = { id: 'mine', title: 'My songs', description: '', count: 2 };
  const { unmount } = renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo());
  expect(has(/^My songs\b/)).toBe(false);
  unmount();
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), [], [], [classics, mine]);
  expect(has(/^My songs\b/)).toBe(true);
});

test('New pack makes a pack and shows it; Packs… puts a song in a pack of yours or takes it out', async () => {
  const party: CatalogPack = {
    id: 'pack-1',
    title: 'Party',
    description: '',
    count: 0,
    user: true,
  };
  const { unmount } = renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), [entry('new')]);
  expect(has('Packs for Song new')).toBe(false); // no pack of the user's yet

  fireEvent.click(screen.getByRole('button', { name: 'New pack' }));
  const dialog = within(await screen.findByRole('dialog', { name: 'New pack' }));
  fireEvent.change(dialog.getByRole('textbox', { name: 'Pack title' }), {
    target: { value: ' Party ' },
  });
  const made = await posting(party, async () => {
    fireEvent.click(dialog.getByRole('button', { name: 'Make pack' }));
    await waitFor(() => expect(screen.getByRole('button', { name: /^Party/ })).toBeTruthy());
  });
  expect(made).toEqual([['/catalog/packs', { body: { title: 'Party' } }]] as never);
  unmount();

  renderWith(
    <CatalogPanel onAdd={() => {}} />,
    serverInfo(),
    [entry('new')],
    [],
    [classics, party],
  );
  fireEvent.click(screen.getByRole('button', { name: 'Packs for Song new' }));
  const packs = within(await screen.findByRole('dialog', { name: 'Song new' }));
  const toggle = packs.getByRole('button', { name: 'Party' });
  expect(toggle.getAttribute('aria-pressed')).toBe('false');
  const put = spyOn(api, 'PUT').mockResolvedValue({ response: new Response() } as never);
  const del = spyOn(api, 'DELETE').mockResolvedValue({ response: new Response() } as never);
  const get = spyOn(api, 'GET').mockResolvedValue({ response: new Response() } as never);
  try {
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle.getAttribute('aria-pressed')).toBe('true'));
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle.getAttribute('aria-pressed')).toBe('false'));
    const params = { params: { path: { pack: 'pack-1', id: 'song-new' } } };
    expect([put.mock.calls, del.mock.calls]).toEqual([
      [['/catalog/packs/{pack}/entries/{id}', params]],
      [['/catalog/packs/{pack}/entries/{id}', params]],
    ] as never);
  } finally {
    put.mockRestore();
    del.mockRestore();
    get.mockRestore();
  }
});

test('a pack of yours can be renamed, exported, and have songs removed; My songs can be exported and emptied', async () => {
  const party: CatalogPack = {
    id: 'pack-1',
    title: 'Party',
    description: '',
    count: 1,
    user: true,
  };
  const mine: CatalogPack = { id: 'mine', title: 'My songs', description: '', count: 1 };
  renderWith(
    <CatalogPanel onAdd={() => {}} />,
    serverInfo(),
    [entry('new')],
    [],
    [classics, mine, party],
  );
  fireEvent.click(screen.getByRole('button', { name: /^Karaoke Classics/ }));
  // A curated pack: nothing to rename, export or remove.
  expect(
    ['Rename', /^Export/, 'Delete pack', 'Remove Song new from Karaoke Classics'].map(has),
  ).toEqual([false, false, false, false]);

  fireEvent.click(screen.getByRole('button', { name: /^My songs/ }));
  expect([has('Rename'), has('Delete pack'), has('Remove Song new from My songs')]).toEqual([
    false,
    false,
    true,
  ]);
  expect(screen.getByRole('button', { name: /^Export / }).getAttribute('href')).toBe(
    '/api/v1/catalog/packs/mine/export',
  );

  fireEvent.click(screen.getByRole('button', { name: /^Party/ }));
  const link = screen.getByRole('button', { name: /^Export / });
  expect([link.getAttribute('href'), link.hasAttribute('download')]).toEqual([
    '/api/v1/catalog/packs/pack-1/export',
    true,
  ]);

  const del = spyOn(api, 'DELETE').mockResolvedValue({ response: new Response() } as never);
  const patch = spyOn(api, 'PATCH').mockResolvedValue({
    data: { ...party, title: 'Friday' },
    response: new Response(),
  } as never);
  const get = spyOn(api, 'GET').mockResolvedValue({ response: new Response() } as never);
  try {
    fireEvent.click(screen.getByRole('button', { name: 'Remove Song new from Party' }));
    await waitFor(() => expect(del).toHaveBeenCalled());
    expect(del.mock.calls).toEqual([
      [
        '/catalog/packs/{pack}/entries/{id}',
        { params: { path: { pack: 'pack-1', id: 'song-new' } } },
      ],
    ] as never);

    fireEvent.click(screen.getByRole('button', { name: 'Rename' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Rename Party' }));
    const field = dialog.getByRole('textbox', { name: 'Pack title' });
    expect(field).toHaveProperty('value', 'Party');
    fireEvent.change(field, { target: { value: 'Friday ' } });
    fireEvent.click(dialog.getByRole('button', { name: 'Rename' }));
    await waitFor(() => expect(screen.getByRole('button', { name: /^Friday/ })).toBeTruthy());
    expect(patch.mock.calls).toEqual([
      [
        '/catalog/packs/{pack}',
        { params: { path: { pack: 'pack-1' } }, body: { title: 'Friday' } },
      ],
    ] as never);
  } finally {
    del.mockRestore();
    patch.mockRestore();
    get.mockRestore();
  }
});

test('Import pack sends a pack file and shows the pack; a file that is not JSON is turned down', async () => {
  const imported: CatalogPack = {
    id: 'pack-2',
    title: 'Imported',
    description: '',
    count: 2,
    user: true,
  };
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo());
  const input = screen.getByLabelText('Pack file');
  const file = { title: 'Imported', songs: [{ title: 'T', artist: 'A' }] };
  const calls = await posting(imported, async () => {
    fireEvent.change(input, { target: { files: [new File(['not json'], 'bad.json')] } });
    expect(await screen.findByText('This file is not a pack: it is not JSON.')).toBeTruthy();
    fireEvent.change(input, { target: { files: [new File([JSON.stringify(file)], 'pack.json')] } });
    await waitFor(() => expect(screen.getByRole('button', { name: /^Imported/ })).toBeTruthy());
  });
  expect(calls).toEqual([['/catalog/packs/import', { body: file }]] as never);
  expect(screen.getByText('Imported Imported')).toBeTruthy();
});

// Invented songs; lengths are made up.
const records: CatalogMore[] = [
  {
    lrclibId: '101',
    title: 'Glass Lantern',
    artist: 'The Inventions',
    durationMs: 228_000,
    hasWordSync: true,
  },
  {
    lrclibId: '102',
    title: 'Paper Comet',
    artist: 'The Inventions',
    durationMs: 61_000,
    hasWordSync: false,
  },
  {
    lrclibId: '103',
    title: 'Song ready',
    artist: 'ABBA',
    durationMs: 185_000,
    hasWordSync: false,
    catalogId: 'song-ready',
  },
];

/**
 * Answers `api.GET`: the catalog with `entries[q]`, LRCLIB with {@link records}, anything else
 * with nothing.
 */
const answering = (entries: Record<string, CatalogEntry[]>) =>
  spyOn(api, 'GET').mockImplementation((async (
    path: string,
    init?: { params?: { query?: { q?: string } } },
  ) => {
    const q = init?.params?.query?.q ?? '';
    const data =
      path === '/catalog/more'
        ? { results: records }
        : path === '/catalog'
          ? { entries: entries[q] ?? [] }
          : undefined;
    return { data, response: new Response() };
  }) as never);

/** The `q` of each LRCLIB search asked so far. */
const lrclibSearches = (get: ReturnType<typeof answering>) =>
  (get.mock.calls as unknown as [string, { params: { query: { q: string } } }][]).flatMap(
    ([path, init]) => (path === '/catalog/more' ? [init.params.query.q] : []),
  );

const search = () => screen.getByRole('searchbox', { name: 'Search the catalog' });
const type = (value: string) => fireEvent.change(search(), { target: { value } });
const MORE = 'More songs (LRCLIB)';
const moreSongs = () => screen.findByRole('region', { name: MORE });
// A boolean: a failed check that prints a DOM element takes seconds, and stalls the debounce.
const moreShown = () => screen.queryByText(MORE) !== null;

test('More songs lists LRCLIB songs under the results and on a miss, once typing pauses', async () => {
  const get = answering({ song: [entry('ready', { songId: 's' })] });
  try {
    renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo());
    type('s');
    await act(() => new Promise((resolve) => setTimeout(resolve, 400)));
    expect(moreShown()).toBe(false);

    for (const value of ['so', 'son', 'song']) type(value);
    const section = within(await moreSongs());
    await section.findByText('Glass Lantern');
    expect(has('Add Song ready to the queue')).toBe(true); // the catalog's results come first
    expect(section.getByText('The Inventions · 3:48')).toBeTruthy();
    expect(section.getAllByText('Words')).toHaveLength(1);
    expect(
      ['Get Glass Lantern by The Inventions', 'Get Paper Comet by The Inventions'].map(has),
    ).toEqual([true, true]);
    // A song the catalog has: no Get, a way to its entry.
    expect([has('Get Song ready by ABBA'), has('In catalog: show Song ready')]).toEqual([
      false,
      true,
    ]);

    type('zz');
    expect(await screen.findByText('Nothing in the catalog matches “zz”.')).toBeTruthy();
    await waitFor(() => expect(lrclibSearches(get)).toEqual(['song', 'zz']));
    expect(await moreSongs()).toBeTruthy();

    type('');
    await waitFor(() => expect(moreShown()).toBe(false));
    expect(lrclibSearches(get)).toEqual(['song', 'zz']);
  } finally {
    get.mockRestore();
  }
});

test('Get adds an LRCLIB song to the catalog and lists its entry; one the catalog had is fetched', async () => {
  const added = entry('queued', {
    id: 'the-inventions-glass-lantern',
    title: 'Glass Lantern',
    artist: 'The Inventions',
    packs: ['mine'],
  });
  const had = entry('new', { id: 'the-inventions-paper-comet', title: 'Paper Comet' });
  const get = answering({ 'Glass Lantern': [added] });
  const post = spyOn(api, 'POST').mockImplementation((async (
    path: string,
    init: { body?: { lrclibId: string } },
  ) => {
    const data =
      path === '/catalog/entries'
        ? init.body?.lrclibId === '101'
          ? added
          : had
        : job('dl', { type: 'offline_download', catalogId: had.id });
    return { data, response: new Response() };
  }) as never);
  try {
    renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo());
    type('lantern');
    await within(await moreSongs()).findByText('Glass Lantern');

    fireEvent.click(screen.getByRole('button', { name: 'Get Glass Lantern by The Inventions' }));
    // The new entry shows in the list, with its status.
    expect(await screen.findByText('Queued')).toBeTruthy();
    expect(search()).toHaveProperty('value', 'Glass Lantern');

    fireEvent.click(screen.getByRole('button', { name: 'Get Paper Comet by The Inventions' }));
    await waitFor(() => expect(search()).toHaveProperty('value', 'Paper Comet'));
    expect(post.mock.calls).toEqual([
      ['/catalog/entries', { body: { lrclibId: '101' } }],
      ['/catalog/entries', { body: { lrclibId: '102' } }],
      ['/catalog/{id}/fetch', { params: { path: { id: had.id } } }],
    ] as never);
  } finally {
    get.mockRestore();
    post.mockRestore();
  }
});

test('In catalog shows the entry: its title searched, without filters', async () => {
  const get = answering({ 'Song ready': [entry('ready', { songId: 's' })] });
  try {
    renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo());
    fireEvent.click(screen.getByRole('button', { name: /Karaoke Classics/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Needs review' }));
    type('abba');
    await within(await moreSongs()).findByText('Song ready');

    fireEvent.click(screen.getByRole('button', { name: 'In catalog: show Song ready' }));
    expect(search()).toHaveProperty('value', 'Song ready');
    for (const all of screen.getAllByRole('button', { name: 'All' }))
      expect(all.getAttribute('aria-pressed')).toBe('true');
    expect(await screen.findByRole('button', { name: 'Add Song ready to the queue' })).toBeTruthy();
  } finally {
    get.mockRestore();
  }
});

test('a song that needs review offers Review; rows with a song, or none found, offer the menu', () => {
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), [
    entry('needs_review', { songId: 's-review', error: '53 of 68 lines word-synced' }),
    entry('ready', { songId: 's-ready' }),
    entry('new'),
    entry('unavailable'),
    entry('failed'),
  ]);
  const rows = ['Song needs_review', 'Song ready', 'Song new', 'Song unavailable', 'Song failed'];
  expect(rows.map((t) => has(`Needs review: review ${t}`))).toEqual([
    true,
    false,
    false,
    false,
    false,
  ]);
  // A link the user pastes rescues a song whose search found no upload.
  expect(rows.map((t) => has(`More for ${t}`))).toEqual([true, true, false, true, true]);
});

test('a needs_review row offers Review through its badge, with only Add and the menu beside it', async () => {
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), [
    entry('needs_review', { songId: 's-split', error: '53 of 68 lines word-synced' }),
  ]);
  const review = screen.getByRole('button', { name: 'Needs review: review Song needs_review' });
  expect(review.textContent).toBe('Needs review');
  const row = review.closest('li')!;
  expect(
    within(row)
      .getAllByRole('button')
      .map((b) => b.getAttribute('aria-label')),
  ).toEqual([
    'Needs review: review Song needs_review',
    'Add Song needs_review to the queue',
    'More for Song needs_review',
  ]);
  // The reason spans the row, under the song and its actions.
  expect(within(row).getByText('53 of 68 lines word-synced').parentElement).toBe(row);
  fireEvent.click(review);
  expect(await screen.findByRole('dialog', { name: 'Review Song needs_review' })).toBeTruthy();
});
