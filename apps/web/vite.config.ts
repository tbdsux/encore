import tailwindcss from '@tailwindcss/vite';
import { tanstackStart } from '@tanstack/react-start/plugin/vite';
import viteReact from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';
import { generateSW } from 'workbox-build';

// The Go core (Step 5) serves `/api/v1` and `/ws` here; the static build is embedded in it.
const GO_SERVER = 'http://localhost:8080';
const CLIENT_DIR = 'dist/client';

/**
 * Writes the service worker once the SPA shell exists. Start prerenders `index.html` after the
 * client build, so a plugin that runs per environment (vite-plugin-pwa) would precache without it.
 */
function serviceWorker(): Plugin {
  return {
    name: 'encore:service-worker',
    apply: 'build',
    enforce: 'post',
    buildApp: {
      order: 'post',
      async handler() {
        await generateSW({
          globDirectory: CLIENT_DIR,
          globPatterns: ['**/*.{html,js,css,svg,woff2,webmanifest}'],
          swDest: `${CLIENT_DIR}/sw.js`,
          navigateFallback: '/index.html',
          navigateFallbackDenylist: [/^\/api\//, /^\/ws\//],
          clientsClaim: true,
          skipWaiting: true,
          sourcemap: false,
        });
      },
    },
  };
}

export default defineConfig({
  server: {
    port: 3000,
    strictPort: true,
    proxy: {
      // The page's host passes through, so the party room's join URL names this server.
      '/api': { target: GO_SERVER },
      '/ws': { target: GO_SERVER, ws: true },
    },
  },
  plugins: [
    tailwindcss(),
    // Static SPA: one prerendered shell (`dist/client/index.html`) that every route falls back to.
    tanstackStart({ spa: { enabled: true, prerender: { outputPath: '/index' } } }),
    // Must come after tanstackStart().
    viteReact(),
    serviceWorker(),
  ],
});
