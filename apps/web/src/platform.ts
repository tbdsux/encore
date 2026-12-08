import { Library, Stage } from './mygo.gen';

/**
 * What the shared UI needs from its host (plan §8.4). Backend features go through the Go API;
 * only host-specific capabilities (Stage window, native folder picker, LAN server toggle) live here.
 */
export interface PlatformAdapter {
  readonly kind: 'web' | 'desktop';
  /** Show the Stage: a browser tab on the web, a borderless second-screen window on desktop. */
  openStage(): void;
  /**
   * Desktop only: pick the music folder with the native dialog. Resolves once it is scanned, with
   * the folder, or `null` when the user cancels. The web's server is set up by its host instead.
   */
  chooseMusicFolder?: () => Promise<string | null>;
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

/** The MyGo webview (apps/desktop), through the typed bindings `mygo generate` writes. */
export const desktopPlatform: PlatformAdapter = {
  kind: 'desktop',
  openStage: () => void Stage.open(),
  chooseMusicFolder: async () => (await Library.chooseFolder()) || null,
};

/** The adapter for the host this page runs in. */
export function usePlatform(): PlatformAdapter {
  return detectPlatform() === 'desktop' ? desktopPlatform : webPlatform;
}
