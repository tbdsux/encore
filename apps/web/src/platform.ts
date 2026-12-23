import { useEffect } from 'react';

import { Library, Screen, Stage } from './mygo.gen';

/**
 * What the shared UI needs from its host (plan §8.4). Backend features go through the Go API;
 * only host-specific capabilities (Stage window, native folder dialog, LAN server toggle) live here.
 */
export interface PlatformAdapter {
  readonly kind: 'web' | 'desktop';
  /** Show the Stage: a browser tab on the web, a borderless second-screen window on desktop. */
  openStage(): void;
  /**
   * Desktop only: pick a folder with the native dialog; resolves with its path, or `null` when the
   * user cancels. It adds nothing: the page adds it as a music folder through the API. A browser
   * browses the server's folders instead (`GET /library/browse`).
   */
  pickFolder?: () => Promise<string | null>;
  /** Keep this device's screen on, or let it sleep again; the page leaving lets it sleep too. */
  keepAwake(on: boolean): void;
}

/** MyGo injects its runtime into every page it hosts as `window.mygo`; a browser tab has none. */
export function detectPlatform(
  win: object | undefined = globalThis.window,
): PlatformAdapter['kind'] {
  return win !== undefined && 'mygo' in win ? 'desktop' : 'web';
}

let awake = false;
let lock: WakeLockSentinel | undefined;
let syncing = Promise.resolve();
/** Takes or drops the page's wake lock to match `awake`, one step at a time. */
async function matchLock(last: Promise<void>) {
  await last;
  try {
    if (!awake) {
      await lock?.release();
      lock = undefined;
    } else if (document.visibilityState === 'visible' && (!lock || lock.released)) {
      lock = await navigator.wakeLock.request('screen');
    }
  } catch {
    // no wake lock on a plain HTTP page, or refused (a low battery)
  }
}
const syncLock = () => {
  syncing = matchLock(syncing);
};

export const webPlatform: PlatformAdapter = {
  kind: 'web',
  keepAwake(on) {
    awake = on;
    // The browser drops the lock while the page is hidden: take it again after.
    document.addEventListener('visibilitychange', syncLock);
    syncLock();
  },
  openStage: () => void window.open('/stage', 'encore-stage'),
};

/** The MyGo webview (apps/desktop), through the typed bindings `mygo generate` writes. */
export const desktopPlatform: PlatformAdapter = {
  kind: 'desktop',
  openStage: () => void Stage.open(),
  pickFolder: async () => (await Library.pickFolder()) || null,
  keepAwake: (on) => void Screen.keepAwake(on),
};

/** The adapter for the host this page runs in. */
export function usePlatform(): PlatformAdapter {
  return detectPlatform() === 'desktop' ? desktopPlatform : webPlatform;
}

/** Keeps this device's screen on while `on`, as long as the component is mounted. */
export function useKeepAwake(on: boolean) {
  const platform = usePlatform();
  useEffect(() => platform.keepAwake(on), [platform, on]);
  useEffect(() => () => platform.keepAwake(false), [platform]);
}
