import { expect, mock, spyOn, test } from 'bun:test';

import type { Manifest } from '@encore/protocol';
import { Button, ToastProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';

import {
  api,
  type CatalogEntry,
  catalogCandidatesQuery,
  type Job,
  jobsQuery,
  type LyricsCandidate,
  lyricsCandidatesQuery,
  type OnlineCandidate,
  songQuery,
} from './api';
import { reviewReason, ReviewSheet, SongOptions, useSongInStep } from './fix';
import { library } from './mock';

// Invented songs, records and uploads.
const song: Manifest = {
  ...library[0]!,
  id: 's-1',
  title: 'Paper Comet',
  alignment: { lines: 68, aligned: 53, shiftMs: -1400 },
};

test('the reason names the warnings, then how much word sync kept and how far it moved', () => {
  expect(reviewReason(song)).toEqual(['53 of 68 lines word-synced; lyrics moved −1.4 s']);
  expect(
    reviewReason({
      ...song,
      alignment: { lines: 34, aligned: 31 },
      warnings: ['The lead and backing split failed; this song has two stems.'],
    }),
  ).toEqual([
    'The lead and backing split failed; this song has two stems.',
    '31 of 34 lines word-synced',
  ]);
  const failed = 'Word sync failed: the aligner ran out of memory';
  expect(reviewReason({ ...song, alignment: undefined, warnings: [failed] })).toEqual([failed]);
  const caps = { ...song.capabilities, hasWordSync: false };
  expect(reviewReason({ ...song, alignment: undefined, capabilities: caps })).toEqual([
    'The lyrics aren’t word-synced.',
  ]);
  expect(reviewReason({ ...song, alignment: undefined, capabilities: caps, assets: {} })).toEqual([
    'This song has no lyrics.',
  ]);
});

/** Renders `ui` over a query cache holding {@link song}, `records` and `uploads`. */
function renderWith(
  ui: ReactNode,
  records: LyricsCandidate[] = [],
  uploads: OnlineCandidate[] = [],
) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(songQuery(song.id).queryKey, song);
  client.setQueryData(lyricsCandidatesQuery(song.id).queryKey, records);
  client.setQueryData(catalogCandidatesQuery('the-inventions-paper-comet').queryKey, uploads);
  return render(
    <QueryClientProvider client={client}>
      <ToastProvider>{ui}</ToastProvider>
    </QueryClientProvider>,
  );
}

/**
 * Answers every API call but GETs with `data` and `status` (a problem whose detail is `data` from
 * 400 on) while `run` goes; returns the calls.
 */
async function calling(run: () => Promise<void>, data?: unknown, status = 202) {
  const failed = status >= 400;
  const answer = {
    data: failed ? undefined : data,
    error: failed ? { title: 'Bad Request', status, detail: data } : undefined,
    response: new Response(null, { status }),
  };
  const spies = (['GET', 'POST', 'PUT', 'DELETE'] as const).map((method) =>
    spyOn(api, method).mockResolvedValue(
      (method === 'GET' ? { response: new Response() } : answer) as never,
    ),
  );
  try {
    await run();
    return spies.slice(1).flatMap((spy) => spy.mock.calls as unknown[]);
  } finally {
    for (const spy of spies) spy.mockRestore();
  }
}

const sent = () => (api.POST as unknown as { mock: { calls: unknown[] } }).mock.calls.length;
const job = { id: 'ai-1', type: 'ai_upgrade', status: 'queued', songId: song.id };

const reviewSheet = (
  <ReviewSheet songId={song.id} title={song.title} trigger={<Button aria-label="Review it" />}>
    Review
  </ReviewSheet>
);
const openReview = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'Review it' }));
  return within(await screen.findByRole('dialog', { name: 'Review Paper Comet' }));
};

test('the Review sheet shows the reason; Looks good and Re-sync words act on the song', async () => {
  renderWith(reviewSheet);
  let sheet = await openReview();
  expect(sheet.getByText('53 of 68 lines word-synced; lyrics moved −1.4 s')).toBeTruthy();

  const calls = await calling(async () => {
    fireEvent.click(sheet.getByRole('button', { name: 'Looks good' }));
    expect(await screen.findByText('Marked as checked')).toBeTruthy();
    sheet = await openReview();
    fireEvent.click(sheet.getByRole('button', { name: 'Re-sync words' }));
    expect(await screen.findByText('Re-syncing the words')).toBeTruthy();
  }, job);
  expect(calls).toEqual([
    ['/songs/{id}/review', { params: { path: { id: 's-1' } } }],
    ['/songs/{id}/resync', { params: { path: { id: 's-1' } } }],
  ]);
});

test('Try other lyrics lists the LRCLIB records; picking one replaces the lyrics', async () => {
  const records: LyricsCandidate[] = [
    {
      lrclibId: '7',
      album: 'Night Kites',
      durationMs: 228_000,
      lines: 34,
      hasWordSync: false,
      current: true,
    },
    {
      lrclibId: '8',
      album: 'Live at the Pier',
      durationMs: 229_000,
      lines: 36,
      hasWordSync: true,
      current: false,
    },
  ];
  renderWith(reviewSheet, records);
  const sheet = await openReview();
  fireEvent.click(sheet.getByRole('button', { name: 'Try other lyrics' }));
  const list = within(sheet.getByRole('region', { name: 'Other lyrics' }));
  // The record in use can't be picked again.
  expect(list.getByText('3:48 · 34 lines · in use')).toBeTruthy();
  expect(list.getByRole('button', { name: /^Night Kites/ })).toHaveProperty('disabled', true);
  const calls = await calling(async () => {
    expect(list.getByText('3:49 · 36 lines · word-timed')).toBeTruthy();
    fireEvent.click(list.getByRole('button', { name: /^Live at the Pier/ }));
    expect(await screen.findByText('Syncing the new lyrics')).toBeTruthy();
  }, job);
  expect(calls).toEqual([
    ['/songs/{id}/lyrics', { params: { path: { id: 's-1' } }, body: { lrclibId: '8' } }],
  ]);
});

test('Use my .lrc sends the file; a file the server refuses says why', async () => {
  renderWith(reviewSheet);
  const sheet = await openReview();
  const input = sheet.getByLabelText('Your .lrc file');
  const lrc = '[00:01.00]Glass lanterns hum\n[00:04.50]Over the paper sea\n';
  const calls = await calling(async () => {
    fireEvent.change(input, { target: { files: [new File([lrc], 'mine.lrc')] } });
    expect(await screen.findByText('Syncing the new lyrics')).toBeTruthy();
  }, job);
  expect(calls).toEqual([
    ['/songs/{id}/lyrics', { params: { path: { id: 's-1' } }, body: { lrc } }],
  ]);

  const refused = 'The .lrc file has no timed lines.';
  await calling(
    async () => {
      const again = await openReview();
      fireEvent.change(again.getByLabelText('Your .lrc file'), {
        target: { files: [new File(['just words'], 'plain.lrc')] },
      });
      expect(await screen.findByText(refused)).toBeTruthy();
    },
    refused,
    400,
  );
  expect(screen.getByText('Couldn’t use these lyrics')).toBeTruthy();
});

const entry: CatalogEntry = {
  id: 'the-inventions-paper-comet',
  title: 'Paper Comet',
  artist: 'The Inventions',
  genres: [],
  duet: false,
  packs: ['mine'],
  status: 'ready',
  songId: song.id,
};
const options = <SongOptions entry={entry} songId={song.id} />;
const openMenu = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'More for Paper Comet' }));
  return within(await screen.findByRole('dialog', { name: 'Paper Comet' }));
};

test('Remove from library asks first, then removes the song', async () => {
  renderWith(options);
  const calls = await calling(
    async () => {
      fireEvent.click((await openMenu()).getByRole('button', { name: 'Remove from library' }));
      const confirm = await screen.findByRole('dialog', { name: 'Remove Paper Comet?' });
      fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel' }));
      expect(api.DELETE).not.toHaveBeenCalled();

      fireEvent.click((await openMenu()).getByRole('button', { name: 'Remove from library' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
      expect(await screen.findByText('Removed from your library')).toBeTruthy();
    },
    undefined,
    204,
  );
  expect(calls).toEqual([['/songs/{id}', { params: { path: { id: 's-1' } } }]]);
});

test('Choose another upload lists the other uploads; picking one fetches it', async () => {
  const uploads: OnlineCandidate[] = [
    {
      id: 'AbCdEfGhIjK',
      url: 'https://www.youtube.com/watch?v=AbCdEfGhIjK',
      title: 'Paper Comet (Audio)',
      channel: 'The Inventions',
      durationMs: 228_000,
    },
  ];
  renderWith(options, [], uploads);
  const calls = await calling(async () => {
    fireEvent.click((await openMenu()).getByRole('button', { name: 'Choose another upload…' }));
    expect(await screen.findByText('The Inventions · 3:48')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /^Paper Comet \(Audio\)/ }));
    expect(await screen.findByText('Getting that upload')).toBeTruthy();
  }, job);
  expect(calls).toEqual([
    [
      '/catalog/{id}/fetch',
      { params: { path: { id: entry.id } }, body: { videoId: 'AbCdEfGhIjK' } },
    ],
  ]);
});

test('Paste a YouTube link takes only a video link, and fetches that video', async () => {
  renderWith(options);
  const calls = await calling(async () => {
    fireEvent.click((await openMenu()).getByRole('button', { name: 'Paste a YouTube link…' }));
    const link = await screen.findByRole('textbox', { name: 'YouTube link' });
    fireEvent.change(link, { target: { value: 'https://example.test/song' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get this upload' }));
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(sent()).toBe(0);

    fireEvent.change(link, { target: { value: ' https://youtu.be/AbCdEfGhIjK?t=3 ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Get this upload' }));
    await waitFor(() => expect(sent()).toBe(1));
  }, job);
  expect(calls).toEqual([
    [
      '/catalog/{id}/fetch',
      { params: { path: { id: entry.id } }, body: { videoId: 'AbCdEfGhIjK' } },
    ],
  ]);
});

test('an entry without a song offers to pick an upload, not to remove it', async () => {
  renderWith(<SongOptions entry={{ ...entry, status: 'unavailable', songId: undefined }} />);
  const menu = await openMenu();
  expect(menu.getByRole('button', { name: 'Paste a YouTube link…' })).toBeTruthy();
  expect(menu.getByRole('button', { name: 'Choose another upload…' })).toBeTruthy();
  expect(menu.queryByRole('button', { name: 'Remove from library' })).toBeNull();
});

test('a playing song loads its nudge and lyrics again when its AI job ends, or its lyrics change', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(jobsQuery.queryKey, [{ ...job, status: 'running' }] as Job[]);
  const invalidated = spyOn(client, 'invalidateQueries');
  const ended = mock(() => {});
  function Playing({ sha }: { sha: string }) {
    useSongInStep(song.id, sha, ended);
    return null;
  }
  const view = render(
    <QueryClientProvider client={client}>
      <Playing sha="a" />
    </QueryClientProvider>,
  );
  const keys = () => invalidated.mock.calls.map(([filters]) => filters?.queryKey);
  expect(keys()).toEqual([]);
  act(() => client.setQueryData(jobsQuery.queryKey, [{ ...job, status: 'done' }] as Job[]));
  await waitFor(() =>
    expect(keys()).toEqual([
      ['songs', song.id],
      ['lyrics', song.id],
    ]),
  );
  expect(ended).toHaveBeenCalledTimes(1);
  // Another view loaded the song with new lyrics: they load too.
  view.rerender(
    <QueryClientProvider client={client}>
      <Playing sha="b" />
    </QueryClientProvider>,
  );
  await waitFor(() => expect(keys()).toHaveLength(3));
  expect(keys().at(-1)).toEqual(['lyrics', song.id]);
  expect(ended).toHaveBeenCalledTimes(1);
});
