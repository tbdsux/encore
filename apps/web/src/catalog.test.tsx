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
  SplitSync,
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
    aiWorkerOnline: true,
    lrclibMirrorReady: false,
    hostPinEnabled: false,
    guestDownloadsAllowed: true,
    ...caps,
  },
  aiWorker: { state: 'ready', device: 'mps' },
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
  type: 'ai_upgrade',
  status: 'queued',
  ...more,
});
/** A done job that ran `ms`, ending `end` before NOW. */
const done = (id: string, type: Job['type'], ms: number, end = 0): Job =>
  job(id, { type, status: 'done', startedAt: ago(end + ms), finishedAt: ago(end) });

test('a row says whether its job waits, and how far a split has run', () => {
  const cases: [CatalogEntry, string | undefined][] = [
    [entry('new'), undefined],
    [entry('ready', { songId: 's' }), undefined],
    [entry('queued', { job: { status: 'queued', ahead: 3 } }), 'Waiting (3 ahead)'],
    // Nothing ahead yet it waits: the error line says why, e.g. the music folder is offline.
    [entry('queued', { job: { status: 'queued', ahead: 0 } }), 'Waiting'],
    [entry('fetching', { job: { status: 'running', ahead: 0 } }), 'Fetching…'],
    [entry('upgrading', { job: { status: 'queued', ahead: 1 } }), 'Waiting (1 ahead)'],
    [
      entry('upgrading', { job: { status: 'running', ahead: 0, startedAt: ago(110_000) } }),
      'Splitting… 1:50 of ~4 min',
    ],
    // A server too old to report the job.
    [entry('queued'), 'Queued'],
    [entry('upgrading'), 'Splitting… ~4 min'],
  ];
  for (const [e, label] of cases) expect(rowStatus(e, 4 * MIN, NOW)).toBe(label);
  const syncing = entry('upgrading', {
    job: { status: 'running', ahead: 0, startedAt: ago(12_000) },
  });
  expect(rowStatus(syncing, 40_000, NOW, true)).toBe('Syncing words… 0:12 of ~40 s');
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

/** A done re-sync that ran `ms`. */
const synced = (id: string, ms: number): Job => ({ ...done(id, 'ai_upgrade', ms), resync: true });

test('a job takes the mean of the last 5 done of its kind, else a guess', () => {
  expect(jobDurations([])).toEqual({
    ai_upgrade: 4 * MIN,
    resync: 40_000,
    offline_download: 20_000,
  });
  const jobs = [
    synced('r1', 20_000), // re-syncs do not count toward splits, nor splits toward them
    synced('r2', 30_000),
    done('a1', 'ai_upgrade', 2 * MIN),
    job('a2', { status: 'failed', startedAt: ago(MIN), finishedAt: ago(0) }),
    done('a3', 'ai_upgrade', 3 * MIN),
    done('a4', 'ai_upgrade', 3 * MIN),
    done('a5', 'ai_upgrade', 4 * MIN),
    done('a6', 'ai_upgrade', 8 * MIN),
    done('a7', 'ai_upgrade', 60 * MIN), // older than the last 5
    done('d1', 'offline_download', 30_000),
  ];
  expect(jobDurations(jobs)).toEqual({
    ai_upgrade: 4 * MIN,
    resync: 25_000,
    offline_download: 30_000,
  });
});

/** Names a job's song by its id, in capitals. */
const title = (j: Job) => (j.songId ?? j.catalogId ?? '').toUpperCase();

test('the strip names what runs, how far it is, and what waits', () => {
  const split = job('run', { status: 'running', songId: 'sos', startedAt: ago(110_000) });
  const waiting = Array.from({ length: 12 }, (_, i) => job(`q${i}`, { songId: `s${i}` }));
  const fetch = job('f', { type: 'offline_download', status: 'running', catalogId: 'waterloo' });
  const queuedFetch = job('qf', { type: 'offline_download', catalogId: 'fernando' });

  expect(queueSummary([], title, NOW, true)).toBeUndefined();
  expect(queueSummary([done('d', 'ai_upgrade', MIN)], title, NOW, true)).toBeUndefined();
  expect(queueSummary([split, ...waiting], title, NOW, true)).toBe(
    'Splitting SOS · 1:50 of ~4 min · 12 waiting (~48 min)',
  );
  expect(queueSummary([fetch], title, NOW, true)).toBe('Getting WATERLOO…');
  // A queued fetch is followed by its split, unless the server splits nothing.
  expect(queueSummary([queuedFetch], title, NOW, true)).toBe('1 waiting (~4 min)');
  expect(queueSummary([queuedFetch], title, NOW, false)).toBe('1 waiting (~20 s)');
  // Each waiting job counts as long as its kind takes: two re-syncs and a split.
  const sync = job('sync', {
    status: 'running',
    songId: 'sos',
    resync: true,
    startedAt: ago(12_000),
  });
  const queued = [
    job('qr1', { songId: 'a', resync: true }),
    job('qr2', { songId: 'b', resync: true }),
    job('qs', { songId: 'c' }),
  ];
  expect(queueSummary([sync, ...queued], title, NOW, true)).toBe(
    'Syncing SOS · 0:12 of ~40 s · 3 waiting (~5 min)',
  );
});

test('a re-sync reads as syncing, in its row and in the strip', () => {
  const startedAt = new Date().toISOString();
  const entries = [
    entry('upgrading', {
      id: 'song-split',
      title: 'Song split',
      songId: 's-split',
      job: { status: 'running', ahead: 0, startedAt },
    }),
  ];
  const jobs = [job('ai-r', { status: 'running', songId: 's-split', resync: true, startedAt })];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries, jobs);
  expect(screen.getByText(/^Syncing words… 0:0\d of ~40 s$/)).toBeTruthy();
  expect(screen.getByText(/^Syncing Song split · 0:0\d of ~40 s$/)).toBeTruthy();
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
      entry('upgrading', { id: 'song-fetching', songId: 's-new' }),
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
  expect(screen.getByRole('button', { name: 'Split & sync Song in_library' })).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: 'Add Song in_library to the queue' }));
  await waitFor(() => expect(onAdd).toHaveBeenCalled());
  expect(onAdd.mock.calls[0]![0]).toEqual(song);
});

const INSTALL = 'Install the AI worker: bun run worker:install, then restart Encore.';

test('the notice says what the server lacks and how to fix it, else just what it runs', () => {
  const cases: [SystemInfo, string[]][] = [
    [serverInfo(), ['AI ready (MPS) · yt-dlp 2026.11.30']],
    [
      serverInfo({ aiWorker: { state: 'off' } }, { aiWorkerOnline: false }),
      [`Stems and word sync are off. ${INSTALL}`, 'yt-dlp 2026.11.30'],
    ],
    // A server too old to report its worker.
    [
      serverInfo({ aiWorker: undefined, ytDlpVersion: undefined }, { aiWorkerOnline: false }),
      [`Stems and word sync are off. ${INSTALL}`],
    ],
    [
      serverInfo({ aiWorker: { state: 'checking' } }),
      ['Checking the AI worker…', 'yt-dlp 2026.11.30'],
    ],
    [
      serverInfo({ aiWorker: { state: 'broken', error: 'The worker can’t find ffmpeg.' } }),
      [`The worker can’t find ffmpeg. ${INSTALL}`, 'yt-dlp 2026.11.30'],
    ],
    [
      serverInfo({ aiWorker: { state: 'ready', device: 'cuda', modelsMissing: true } }),
      [
        'The first song downloads the AI models (about 2.8 GB).',
        'AI ready (CUDA) · yt-dlp 2026.11.30',
      ],
    ],
    [
      serverInfo({ ytDlpVersion: undefined }, { ytDlpAvailable: false }),
      ['Install yt-dlp to get songs: brew install yt-dlp.', 'AI ready (MPS)'],
    ],
    [
      serverInfo({ musicFolder: false }),
      [
        'Choose a music folder: catalog songs are saved into it.',
        'AI ready (MPS) · yt-dlp 2026.11.30',
      ],
    ],
  ];
  for (const [server, lines] of cases) {
    const { unmount } = renderWith(<CatalogPanel onAdd={() => {}} />, server);
    const notice = screen.getByRole('status');
    expect(Array.from(notice.children, (line) => line.textContent)).toEqual(lines);
    unmount();
  }

  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo({ aiWorker: { state: 'off' } }));
  expect(screen.getByRole('status').querySelector('code')?.textContent).toBe(
    'bun run worker:install',
  );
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

const downloaded: Manifest = {
  ...library[0]!,
  id: 'dl-song',
  title: 'Downloaded',
  source: { type: 'external_adapter', reference: 'https://example.test/watch?v=1' },
};

test('a downloaded song not yet split offers Split & sync while the server has a worker', () => {
  const caps = downloaded.capabilities;
  const cases: [Manifest, SystemInfo, boolean][] = [
    [downloaded, serverInfo(), true],
    // A broken worker takes the job and runs it once it works.
    [downloaded, serverInfo({ aiWorker: { state: 'broken', error: 'Torch is missing.' } }), true],
    [downloaded, serverInfo({ aiWorker: { state: 'off' } }, { aiWorkerOnline: false }), false],
    [{ ...downloaded, source: { type: 'local_folder' } }, serverInfo(), false],
    [{ ...downloaded, capabilities: { ...caps, hasTwoStems: true } }, serverInfo(), false],
    [{ ...downloaded, capabilities: { ...caps, hasThreeStems: true } }, serverInfo(), false],
    [{ ...downloaded, capabilities: { ...caps, hasVideo: true } }, serverInfo(), false],
  ];
  for (const [song, server, offered] of cases) {
    const { unmount } = renderWith(<SplitSync song={song} />, server);
    expect(screen.queryByRole('button', { name: 'Split & sync Downloaded' }) !== null).toBe(
      offered,
    );
    unmount();
  }
});

test('Split & sync queues the song, or shows why the server refused', async () => {
  const post = spyOn(api, 'POST').mockResolvedValue({
    data: job('ai-1', { songId: downloaded.id }),
    response: new Response(),
  } as never);
  try {
    const { unmount } = renderWith(<SplitSync song={downloaded} />, serverInfo());
    fireEvent.click(screen.getByRole('button', { name: 'Split & sync Downloaded' }));
    expect(await screen.findByText('Queued')).toBeTruthy();
    expect(post).toHaveBeenCalledWith('/jobs/ai/{songId}/upgrade-now', {
      params: { path: { songId: downloaded.id } },
    });
    unmount();

    const detail = 'This song is already split.';
    post.mockResolvedValue({
      error: { title: 'Conflict', status: 409, detail },
      response: new Response(null, { status: 409 }),
    } as never);
    renderWith(<SplitSync song={downloaded} />, serverInfo());
    fireEvent.click(screen.getByRole('button', { name: 'Split & sync Downloaded' }));
    expect(await screen.findByText(detail)).toBeTruthy();
    expect(screen.queryByText('Queued')).toBeNull();
  } finally {
    post.mockRestore();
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

test('rows that wait or run offer Cancel; waiting splits offer Do next; fetched songs offer Add', async () => {
  const entries = [
    entry('queued', { job: { status: 'queued', ahead: 2 } }),
    entry('fetching', { job: { status: 'running', ahead: 0 } }),
    entry('upgrading', { songId: 's-wait', job: { status: 'queued', ahead: 1 } }),
    entry('upgrading', {
      id: 'song-split',
      title: 'Song split',
      songId: 's-split',
      job: { status: 'running', ahead: 0, startedAt: new Date().toISOString() },
    }),
    entry('upgrading', {
      id: 'song-resync',
      title: 'Song resync',
      songId: 's-resync',
      job: { status: 'queued', ahead: 3 },
    }),
    entry('in_library', { songId: 's-lib' }),
  ];
  const jobs = [
    job('dl-q', { type: 'offline_download', catalogId: 'song-queued' }),
    job('dl-r', { type: 'offline_download', status: 'running', catalogId: 'song-fetching' }),
    job('ai-old', { status: 'cancelled', songId: 's-wait' }),
    job('ai-q', { songId: 's-wait' }),
    job('ai-r', { status: 'running', songId: 's-split' }),
    job('ai-rs', { songId: 's-resync', resync: true }),
  ];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries, jobs);

  expect(screen.getByText('Waiting (2 ahead)')).toBeTruthy();
  expect(screen.getByText('Waiting (1 ahead)')).toBeTruthy();
  expect(screen.getByText(/^Splitting… 0:0\d of ~4 min$/)).toBeTruthy();
  expect([has('Cancel Song queued'), has('Add Song queued to the queue')]).toEqual([true, false]);
  expect(has('Cancel Song fetching')).toBe(true);
  expect(
    [
      'Add Song upgrading to the queue',
      'Do next: split Song upgrading',
      'Cancel Song upgrading',
    ].map(has),
  ).toEqual([true, true, true]);
  expect(
    ['Add Song split to the queue', 'Do next: split Song split', 'Cancel Song split'].map(has),
  ).toEqual([true, false, true]);
  // A re-sync waiting behind a split only syncs the words when it runs.
  expect(['Do next: sync Song resync', 'Do next: split Song resync'].map(has)).toEqual([
    true,
    false,
  ]);
  expect(['Cancel Song in_library', 'Do next: split Song in_library'].map(has)).toEqual([
    false,
    false,
  ]);

  const calls = await posting(job('ai-q', { status: 'cancelled' }), async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Cancel Song upgrading' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel Song queued' }));
    fireEvent.click(screen.getByRole('button', { name: 'Do next: split Song upgrading' }));
    await waitFor(() => expect(api.POST).toHaveBeenCalledTimes(3));
  });
  expect(calls).toEqual([
    ['/jobs/{id}/cancel', { params: { path: { id: 'ai-q' } } }],
    ['/jobs/{id}/cancel', { params: { path: { id: 'dl-q' } } }],
    ['/jobs/ai/{songId}/upgrade-now', { params: { path: { songId: 's-wait' } } }],
  ] as never);
});

test('the strip shows the queue and offers Stop all and Retry failed', async () => {
  const entries = [entry('fetching', { id: 'waterloo', title: 'Waterloo' })];
  const jobs = [
    job('dl', { type: 'offline_download', status: 'running', catalogId: 'waterloo' }),
    job('ai-r', { status: 'running', songId: 's-split', startedAt: new Date().toISOString() }),
    job('ai-q', { songId: 's-2' }),
    job('ai-f', { status: 'failed', songId: 's-3' }),
  ];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries, jobs);
  expect(
    screen.getByText(
      /^Getting Waterloo… · Splitting Song split · 0:0\d of ~4 min · 1 waiting \(~4 min\)$/,
    ),
  ).toBeTruthy();

  const calls = await posting({ jobs: [] }, async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Stop all' }));
    fireEvent.click(screen.getByRole('button', { name: 'Retry failed (1)' }));
    await waitFor(() => expect(api.POST).toHaveBeenCalledTimes(2));
  });
  expect(calls).toEqual([['/jobs/cancel', { body: {} }], ['/jobs/retry-failed']] as never);
});

test('the strip hides while no job waits, runs or can be retried', () => {
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), [], [done('d', 'ai_upgrade', MIN)]);
  expect(screen.queryByRole('button', { name: 'Stop all' })).toBeNull();
  expect(screen.queryByRole('button', { name: /Retry failed/ })).toBeNull();
});

test('Get pack asks first, with the songs it gets and how long they take', async () => {
  const entries = [entry('new'), entry('failed'), entry('ready', { songId: 's' })];
  renderWith(<CatalogPanel onAdd={() => {}} />, serverInfo(), entries);
  fireEvent.click(screen.getByRole('button', { name: /Karaoke Classics/ }));

  fireEvent.click(screen.getByRole('button', { name: 'Get pack' }));
  const dialog = await screen.findByRole('dialog', { name: 'Get Karaoke Classics?' });
  // Two songs, each fetched (~20 s) and split (~4 min).
  expect(dialog.textContent).toContain('2 songs, ~9 min to get.');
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
