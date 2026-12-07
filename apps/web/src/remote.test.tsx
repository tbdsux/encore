import { expect, test } from 'bun:test';

import { ToastProvider, TooltipProvider } from '@encore/ui';
import { fireEvent, render, screen } from '@testing-library/react';

import { Route } from './routes/remote';

const Remote = Route.options.component!;

test('a guest joins with a name and an avatar, then sees the songs', () => {
  render(
    <TooltipProvider>
      <ToastProvider>
        <Remote />
      </ToastProvider>
    </TooltipProvider>,
  );

  const join = screen.getByRole('button', { name: 'Join' });
  expect(join).toHaveProperty('disabled', true);

  fireEvent.change(screen.getByRole('textbox', { name: 'Your name' }), {
    target: { value: '  Dana ' },
  });
  fireEvent.click(screen.getByRole('radio', { name: '🐸' }));
  fireEvent.click(join);

  expect(screen.getByText('Dana')).toBeTruthy();
  expect(screen.getByRole('searchbox', { name: 'Search songs' })).toBeTruthy();
  expect(screen.getByRole('button', { name: /Neon Harbor/ })).toBeTruthy();
  expect(JSON.parse(localStorage.getItem('encore.guest')!)).toMatchObject({
    nickname: 'Dana',
    avatar: { emoji: '🐸' },
  });
});
