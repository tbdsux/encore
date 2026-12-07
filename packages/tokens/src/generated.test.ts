import { describe, expect, test } from 'bun:test';

import { generate, loadTokens, tailwindName, toRgb } from '../scripts/generate';

const files = await generate();
const { base, stage } = await loadTokens();

test('generated files match the token sources (run `bun run generate`)', async () => {
  const onDisk = await Promise.all(
    Object.keys(files).map(async (path) => [
      path,
      await Bun.file(new URL(`../${path}`, import.meta.url)).text(),
    ]),
  );
  expect(Object.fromEntries(onDisk)).toEqual(files);
});

describe('every token reaches every output', () => {
  const css = files['src/tokens.gen.css'] ?? '';
  const theme = files['src/theme.gen.css'] ?? '';
  const constants = base.length + stage.length;

  test('CSS custom properties', () => {
    for (const t of base) expect(css).toContain(`--encore-${t.path.join('-')}: `);
    const stageBlock = css.slice(css.indexOf("[data-theme='stage']"));
    for (const t of stage) expect(stageBlock).toContain(`--encore-${t.path.join('-')}: `);
  });

  test('Tailwind theme maps every themeable token', () => {
    const mapped = base.filter((t) => tailwindName(t.path));
    expect(mapped.length).toBeGreaterThan(50);
    for (const t of mapped) expect(theme).toContain(`${tailwindName(t.path)}: var(--encore-`);
    expect(theme).toContain('--color-surface-base: var(--encore-color-surface-base);');
    expect(theme).toContain('--spacing-4: var(--encore-space-4);');
  });

  test('Swift and Kotlin declare one constant per token', () => {
    expect(files['src/EncoreTokens.gen.swift']?.match(/public static let /g)).toHaveLength(
      constants,
    );
    expect(files['src/EncoreTokens.gen.kt']?.match(/^\s+val /gm)).toHaveLength(constants);
  });
});

test('stage overrides only paths that exist in the base tokens', () => {
  const paths = new Set(base.map((t) => t.path.join('.')));
  for (const t of stage) expect(paths).toContain(t.path.join('.'));
});

const lyricKeys = (preset: string) =>
  base.filter((t) => t.path[0] === 'lyric' && t.path[1] === preset).map((t) => t.path[2]);

test('lyric presets share the same keys', () => {
  expect(lyricKeys('modern')).toEqual(lyricKeys('classic'));
});

test('oklch converts to the expected sRGB bytes', () => {
  expect(toRgb({ colorSpace: 'oklch', components: [1, 0, 0] })).toEqual([255, 255, 255]);
  expect(toRgb({ colorSpace: 'oklch', components: [0, 0, 0] })).toEqual([0, 0, 0]);
  // CSS Color 4 reference: oklch(0.628 0.2577 29.23) is sRGB red.
  expect(toRgb({ colorSpace: 'oklch', components: [0.62796, 0.25768, 29.2339] })).toEqual([
    255, 0, 0,
  ]);
});
