import { expect, mock, test } from 'bun:test';

import { desktopPlatform, detectPlatform, webPlatform } from './platform';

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

test('the desktop picks a folder through the Go binding; cancel is null', async () => {
  const callWith = mock(() => Promise.resolve('/Volumes/Party/Karaoke'));
  Object.assign(globalThis, { mygo: { callWith } });
  try {
    expect(await desktopPlatform.pickFolder?.()).toBe('/Volumes/Party/Karaoke');
    expect(callWith).toHaveBeenCalledWith('Library.PickFolder', [], undefined);
    callWith.mockImplementation(() => Promise.resolve(''));
    expect(await desktopPlatform.pickFolder?.()).toBeNull();
  } finally {
    Reflect.deleteProperty(globalThis, 'mygo');
  }
});

test('the desktop keeps its screen on through the Go binding', () => {
  const callWith = mock(() => Promise.resolve());
  Object.assign(globalThis, { mygo: { callWith } });
  try {
    desktopPlatform.keepAwake(true);
    expect(callWith).toHaveBeenCalledWith('Screen.KeepAwake', [true], undefined);
  } finally {
    Reflect.deleteProperty(globalThis, 'mygo');
  }
});

test('a browser holds one wake lock while asked, and takes it again after the page was hidden', async () => {
  const locks: { released: boolean; release: () => Promise<void> }[] = [];
  const request = mock(() => {
    const lock = {
      released: false,
      release: () => {
        lock.released = true;
        return Promise.resolve();
      },
    };
    locks.push(lock);
    return Promise.resolve(lock);
  });
  const held = () => locks.filter((lock) => !lock.released).length;
  webPlatform.keepAwake(true); // a plain HTTP page has no wake lock: nothing breaks
  await Bun.sleep(0);
  Object.defineProperty(navigator, 'wakeLock', { value: { request }, configurable: true });
  try {
    webPlatform.keepAwake(true);
    webPlatform.keepAwake(true);
    await Bun.sleep(0);
    expect(request).toHaveBeenCalledTimes(1);
    locks[0]!.released = true; // the browser drops it as the page hides
    document.dispatchEvent(new Event('visibilitychange'));
    await Bun.sleep(0);
    expect([request.mock.calls.length, held()]).toEqual([2, 1]);
    webPlatform.keepAwake(false);
    await Bun.sleep(0);
    expect(held()).toBe(0);
  } finally {
    Reflect.deleteProperty(navigator, 'wakeLock');
  }
});

test('a browser has no native folder dialog: it browses the server’s folders', () => {
  expect(webPlatform.pickFolder).toBeUndefined();
});
