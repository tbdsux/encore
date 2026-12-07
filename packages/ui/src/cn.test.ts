import { expect, test } from 'bun:test';

import { cn } from './cn';

test('cn joins conditional classes', () => {
  expect(cn('px-4', false, null, undefined, ['py-2', { 'font-bold': true, hidden: false }])).toBe(
    'px-4 py-2 font-bold',
  );
});

test('cn lets later token utilities win', () => {
  expect(cn('bg-surface-raised px-4', 'bg-accent-solid px-6')).toBe('bg-accent-solid px-6');
  expect(cn('rounded-full text-fg-primary', 'rounded-lg text-fg-muted')).toBe(
    'rounded-lg text-fg-muted',
  );
});
