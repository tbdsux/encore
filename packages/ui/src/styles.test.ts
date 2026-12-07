import { expect, test } from 'bun:test';
import { dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

import { compile } from '@tailwindcss/node';

const path = fileURLToPath(new URL('styles.css', import.meta.url));
const compiler = await compile(await Bun.file(path).text(), {
  base: dirname(path),
  from: path,
  onDependency: () => {},
  // As @tailwindcss/vite does, so imported @font-face URLs point at the font packages.
  shouldRewriteUrls: true,
});

test('styles.css builds token utilities, fonts and the disc spin', () => {
  const css = compiler.build([
    'bg-surface-raised',
    'text-fg-primary',
    'rounded-xl',
    'font-display',
    'h-touch',
    'p-4',
    'ease-emphasized',
    'animate-disc-spin',
    'lyric-sweep',
  ]);
  expect(css).toContain('var(--encore-color-surface-raised)');
  expect(css).toContain('--encore-color-surface-raised: #1c131f');
  expect(css).toContain("[data-theme='stage']");
  expect(css).toContain('var(--encore-radius-xl)');
  expect(css).toContain('var(--encore-font-family-display)');
  expect(css).toContain('var(--encore-space-touch)');
  expect(css).toContain('@keyframes disc-spin');
  expect(css).toContain('background-clip: text');
  expect(css).toContain("font-family: 'Figtree Variable'");
  expect(css).toContain("font-family: 'Bricolage Grotesque Variable'");
  expect(css).toMatch(
    /url\(["']?[^)]*@fontsource-variable\/figtree\/files\/figtree-latin-wght-normal\.woff2/,
  );
});

test('Tailwind default palette is replaced by the tokens', () => {
  expect(compiler.build(['bg-red-500', 'rounded-3xl'])).not.toMatch(/\.bg-red-500|\.rounded-3xl/);
});
