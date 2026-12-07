import { expect, test } from 'bun:test';
import { fileURLToPath } from 'node:url';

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

const themeCss = await Bun.file(
  fileURLToPath(import.meta.resolve('@encore/tokens/theme.css')),
).text();

test('cn merges every value the token theme emits', () => {
  // Theme namespace → a utility that reads it.
  const utilities = {
    color: 'bg',
    spacing: 'h',
    radius: 'rounded',
    text: 'text',
    'font-weight': 'font',
    leading: 'leading',
    ease: 'ease',
  };
  for (const [namespace, utility] of Object.entries(utilities)) {
    const names = [...themeCss.matchAll(new RegExp(`^\\s*--${namespace}-([\\w-]+):`, 'gm'))].map(
      (match) => match[1],
    );
    expect(names.length).toBeGreaterThan(1);
    for (const name of names) {
      expect(cn(`${utility}-${names[0]}`, `${utility}-${name}`)).toBe(`${utility}-${name}`);
    }
  }
});

test('cn keeps font family and weight apart and lets size overrides win', () => {
  expect(cn('font-display font-heavy')).toBe('font-display font-heavy');
  expect(cn('font-sans font-regular')).toBe('font-sans font-regular');
  expect(cn('font-display text-xl font-bold', 'font-heavy')).toBe(
    'font-display text-xl font-heavy',
  );
  expect(cn('h-touch gap-2 px-6 text-lg', 'h-12')).toBe('gap-2 px-6 text-lg h-12');
  expect(cn('size-touch min-h-touch', 'size-10 min-h-12')).toBe('size-10 min-h-12');
  expect(cn('animate-disc-spin ease-standard', 'animate-none ease-exit')).toBe(
    'animate-none ease-exit',
  );
});
