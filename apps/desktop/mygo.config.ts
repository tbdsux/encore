import { defineConfig } from 'mygo-cli';

// The release workflow sets these when the repository has a Developer ID certificate. Without
// them builds are signed ad hoc, which macOS blocks on other Macs until the user allows it.
const { MACOS_SIGNING_IDENTITY: signingIdentity, NOTARY_KEYCHAIN: keychain } = process.env;

// https://mygo.run: `mygo dev` loads devUrl, `mygo build` packages the app into `build/`.
export default defineConfig({
  name: 'Encore',
  slug: 'encore',
  // macOS keys permissions and the page's storage on it: keep it once released.
  identifier: 'dev.tbdsux.encore.desktop',
  // Releases take theirs from the tag (`mygo build -version`).
  version: '0.1.0',
  license: 'MIT',
  copyright: '© 2026 Joshue Abance',
  icon: 'icon.png', // drawn from icon.svg, on Apple's icon grid
  devUrl: 'http://localhost:3000',
  devCommand: 'bun run --cwd ../web dev',
  // No frontendDist: main.go embeds the web build itself and serves it with the core API on
  // mygo:// (see main.go), so the build command only copies it in. `bun run build` at the root
  // builds apps/web first.
  buildCommand: 'bun run embed-web',
  bindings: '../web/src/mygo.gen.ts',
  out: 'build',
  macos: {
    minimumSystemVersion: '13.0', // Go 1.27's own
    infoPlist: {
      LSApplicationCategoryType: 'public.app-category.music',
      NSMicrophoneUsageDescription:
        'Encore listens to your singing to score it. It never records it or plays it back.',
    },
    entitlements: 'entitlements.plist',
    signingIdentity,
    notarize: keychain ? { keychainProfile: 'notary', keychain } : undefined,
  },
});
