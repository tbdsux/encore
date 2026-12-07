import { defineConfig } from 'mygo-cli';

// https://mygo.run: `mygo dev` loads devUrl, `mygo build` packages the app into `build/`.
export default defineConfig({
  name: 'Encore',
  slug: 'encore',
  // Placeholder until the project has a GitHub organization (as the Go module paths).
  identifier: 'io.github.encore-karaoke.encore',
  version: '0.1.0',
  license: 'MIT',
  devUrl: 'http://localhost:3000',
  devCommand: 'bun run --cwd ../web dev',
  // No frontendDist: main.go embeds the web build itself and serves it with the core API on
  // mygo:// (see main.go), so the build command only copies it in. `bun run build` at the root
  // builds apps/web first.
  buildCommand: 'bun run embed-web',
  bindings: '../web/src/mygo.gen.ts',
  out: 'build',
});
