import { describe, expect, test } from 'bun:test';

import { positionAt } from './player';

describe('positionAt', () => {
  const anchor = { output: 10, input: 30, rate: 1.25 };

  test('moves at the playback rate from the anchor', () => {
    expect(positionAt(anchor, 12)).toBe(32.5);
  });

  test('holds at the anchor before it and while paused', () => {
    expect(positionAt(anchor, 9)).toBe(30);
    expect(positionAt({ ...anchor, rate: 0 }, 100)).toBe(30);
  });
});
