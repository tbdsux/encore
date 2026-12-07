import { expect, test } from 'bun:test';

import { detectPlatform } from './platform';

test('a page MyGo hosts is the desktop webview', () => {
  expect(detectPlatform({ mygo: {} })).toBe('desktop');
});

test('a browser tab, or no window at all (prerender), is the web', () => {
  expect(detectPlatform({})).toBe('web');
  expect(detectPlatform(undefined)).toBe('web');
  expect(detectPlatform(window)).toBe('web');
});
