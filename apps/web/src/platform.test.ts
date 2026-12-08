import { expect, mock, test } from 'bun:test';

import { desktopPlatform, detectPlatform } from './platform';

test('a page MyGo hosts is the desktop webview', () => {
  expect(detectPlatform({ mygo: {} })).toBe('desktop');
});

test('a browser tab, or no window at all (prerender), is the web', () => {
  expect(detectPlatform({})).toBe('web');
  expect(detectPlatform(undefined)).toBe('web');
  expect(detectPlatform(window)).toBe('web');
});

test('the desktop opens the Stage window through the Go binding', () => {
  // The shape of the runtime MyGo injects, as far as the generated client uses it.
  const callWith = mock(() => Promise.resolve());
  Object.assign(globalThis, { mygo: { callWith } });
  try {
    desktopPlatform.openStage();
    expect(callWith).toHaveBeenCalledWith('Stage.Open', [], undefined);
  } finally {
    Reflect.deleteProperty(globalThis, 'mygo');
  }
});

test('the desktop picks the music folder through the Go binding; cancel is null', async () => {
  const callWith = mock(() => Promise.resolve(''));
  Object.assign(globalThis, { mygo: { callWith } });
  try {
    expect(await desktopPlatform.chooseMusicFolder?.()).toBeNull();
    expect(callWith).toHaveBeenCalledWith('Library.ChooseFolder', [], undefined);
  } finally {
    Reflect.deleteProperty(globalThis, 'mygo');
  }
});
