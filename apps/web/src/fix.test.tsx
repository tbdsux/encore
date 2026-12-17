import { expect, spyOn, test } from 'bun:test';

import type { Manifest } from '@encore/protocol';
import { Button, ToastProvider } from '@encore/ui';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';

import { api, type LyricsCandidate, lyricsCandidatesQuery, songQuery } from './api';
import { needsReview, reviewReason, ReviewSheet, useSongInStep } from './fix';
import { library } from './mock';

// Invented songs and records.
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

/** Renders `ui` over a query cache holding {@link song} and `records`. */
function renderWith(ui: ReactNode, records: LyricsCandidate[] = []) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(songQuery(song.id).queryKey, song);
  client.setQueryData(lyricsCandidatesQuery(song.id).queryKey, records);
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

const reviewSheet = (
  <ReviewSheet songId={song.id} title={song.title} trigger={<Button aria-label="Review it" />}>
    Review
  </ReviewSheet>
);
const openReview = async () => {
  fireEvent.click(screen.getByRole('button', { name: 'Review it' }));
  return within(await screen.findByRole('dialog', { name: 'Review Paper Comet' }));
};

test('the Review sheet shows the reason and how to re-sync; Looks good marks the song', async () => {
  renderWith(reviewSheet);
  const sheet = await openReview();
  expect(sheet.getByText('53 of 68 lines word-synced; lyrics moved −1.4 s')).toBeTruthy();
  // Word sync is ksong's: the sheet only says how to run it.
  expect(sheet.queryByRole('button', { name: /Re-sync/ })).toBeNull();
  expect(sheet.getByText('ksong separate --resync')).toBeTruthy();

  const calls = await calling(
    async () => {
      fireEvent.click(sheet.getByRole('button', { name: 'Looks good' }));
      expect(await screen.findByText('Marked as checked')).toBeTruthy();
    },
    undefined,
    204,
  );
  expect(calls).toEqual([['/songs/{id}/review', { params: { path: { id: 's-1' } } }]]);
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
  const calls = await calling(
    async () => {
      expect(list.getByText('3:49 · 36 lines · word-timed')).toBeTruthy();
      fireEvent.click(list.getByRole('button', { name: /^Live at the Pier/ }));
      expect(await screen.findByText('Saved the new lyrics')).toBeTruthy();
      const hint = screen.getByText('ksong separate --resync', { selector: 'code' }).parentElement;
      expect(hint?.textContent).toBe(
        'Word-sync them with ksong separate --resync on the song’s folder.',
      );
    },
    undefined,
    204,
  );
  expect(calls).toEqual([
    ['/songs/{id}/lyrics', { params: { path: { id: 's-1' } }, body: { lrclibId: '8' } }],
  ]);
});

test('Use my .lrc sends the file; a file the server refuses says why', async () => {
  renderWith(reviewSheet);
  const sheet = await openReview();
  const input = sheet.getByLabelText('Your .lrc file');
  const lrc = '[00:01.00]Glass lanterns hum\n[00:04.50]Over the paper sea\n';
  const calls = await calling(
    async () => {
      fireEvent.change(input, { target: { files: [new File([lrc], 'mine.lrc')] } });
      expect(await screen.findByText('Saved the new lyrics')).toBeTruthy();
    },
    undefined,
    204,
  );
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

test('Remove from library asks first, then moves the song to the folder’s trash', async () => {
  renderWith(reviewSheet);
  const calls = await calling(
    async () => {
      fireEvent.click((await openReview()).getByRole('button', { name: 'Remove from library' }));
      const confirm = await screen.findByRole('dialog', { name: 'Remove Paper Comet?' });
      expect(confirm.textContent).toContain('.encore-trash');
      fireEvent.click(within(confirm).getByRole('button', { name: 'Cancel' }));
      expect(api.DELETE).not.toHaveBeenCalled();

      fireEvent.click((await openReview()).getByRole('button', { name: 'Remove from library' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
      expect(await screen.findByText('Removed from your library')).toBeTruthy();
    },
    undefined,
    204,
  );
  expect(calls).toEqual([['/songs/{id}', { params: { path: { id: 's-1' } } }]]);
});

test('a split folder bundle needs review until checked, when word sync failed or kept too few lines', () => {
  const bundle: Manifest = {
    ...song,
    source: { type: 'external_adapter', reference: 'https://example.test/watch?v=1' },
    capabilities: { ...song.capabilities, hasThreeStems: true, hasWordSync: true },
  };
  // 53 of 68 lines is under 80%.
  expect(needsReview(bundle)).toBe(true);
  expect(needsReview({ ...bundle, reviewed: true })).toBe(false);
  expect(needsReview({ ...bundle, alignment: { lines: 68, aligned: 60 } })).toBe(false);
  expect(needsReview({ ...bundle, alignment: undefined })).toBe(false);
  const failed = ['Word sync failed: the aligner ran out of memory'];
  expect(needsReview({ ...bundle, alignment: undefined, warnings: failed })).toBe(true);
  const lineTimed = { ...bundle.capabilities, hasWordSync: false };
  expect(needsReview({ ...bundle, alignment: undefined, capabilities: lineTimed })).toBe(true);
  expect(needsReview({ ...bundle, capabilities: lineTimed, assets: {} })).toBe(false);
  // Not split yet, or not a bundle ksong made: nothing to review.
  const unsplit = { ...bundle.capabilities, hasThreeStems: false };
  expect(needsReview({ ...bundle, capabilities: unsplit })).toBe(false);
  expect(needsReview({ ...bundle, source: { ...bundle.source!, type: 'local_folder' } })).toBe(
    false,
  );
});

function Playing({ sha }: { sha: string }) {
  useSongInStep(song.id, sha);
  return null;
}

test('a playing song loads its lyrics again once they change', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const invalidated = spyOn(client, 'invalidateQueries');
  const view = render(
    <QueryClientProvider client={client}>
      <Playing sha="a" />
    </QueryClientProvider>,
  );
  const keys = () => invalidated.mock.calls.map(([filters]) => filters?.queryKey);
  expect(keys()).toEqual([]);
  // The song loaded again with new lyrics, e.g. after ksong separate --resync word-synced them.
  view.rerender(
    <QueryClientProvider client={client}>
      <Playing sha="b" />
    </QueryClientProvider>,
  );
  await waitFor(() => expect(keys()).toEqual([['lyrics', song.id]]));
});
