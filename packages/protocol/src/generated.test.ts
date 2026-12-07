import { expect, test } from 'bun:test';

import { generate } from '../scripts/generate';
import type { components } from './api.gen';
import type { Lyrics } from './lyrics.gen';
import type { Manifest } from './manifest.gen';

test('generated types match the schemas (run `bun run generate`)', async () => {
  const generated = await generate();
  const onDisk = await Promise.all(
    Object.keys(generated).map(async (path) => [
      path,
      await Bun.file(new URL(`../${path}`, import.meta.url)).text(),
    ]),
  );
  expect(Object.fromEntries(onDisk)).toEqual(generated);
});

type MutuallyAssignable<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false;

test('OpenAPI Manifest/Lyrics are the .ksong schema types', () => {
  // Enforced by `bun run typecheck`: a `false` here fails to compile.
  const same: [
    MutuallyAssignable<components['schemas']['Manifest'], Manifest>,
    MutuallyAssignable<components['schemas']['Lyrics'], Lyrics>,
  ] = [true, true];
  expect(same).toEqual([true, true]);
});
