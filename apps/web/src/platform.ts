/**
 * What the shared UI needs from its host (plan §8.4). Backend features go through the Go API;
 * only host-specific capabilities (Stage window, native folder picker, LAN server toggle) live here.
 */
export interface PlatformAdapter {
  readonly kind: 'web' | 'desktop';
  /** Show the Stage: a browser tab on the web, a borderless second-screen window on desktop. */
  openStage(): void;
}

/** MyGo injects its runtime into every page it hosts as `window.mygo`; a browser tab has none. */
export function detectPlatform(
  win: object | undefined = globalThis.window,
): PlatformAdapter['kind'] {
  return win !== undefined && 'mygo' in win ? 'desktop' : 'web';
}

export const webPlatform: PlatformAdapter = {
  kind: 'web',
  openStage: () => void window.open('/stage', 'encore-stage'),
};

/** The adapter for the host this page runs in. */
export function usePlatform(): PlatformAdapter {
  if (detectPlatform() === 'desktop') {
    // Step 5 seam: return the MyGo adapter, built on the bindings from `mygo generate`, here.
    // Until apps/desktop exists the desktop webview behaves like a browser tab.
  }
  return webPlatform;
}
