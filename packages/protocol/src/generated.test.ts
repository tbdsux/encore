import { expect, test } from 'bun:test';

import { generate } from '../scripts/generate';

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
