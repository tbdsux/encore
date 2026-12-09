import { expect, test } from 'bun:test';

import { Cdg, CDG_HEIGHT, CDG_WIDTH } from './cdg';

/** One CD+G packet: command 9, an instruction and up to 16 data bytes. */
const packet = (instruction: number, data: number[] = []) => {
  const p = new Uint8Array(24);
  p.set([0x09, instruction]);
  p.set(data, 4);
  return p;
};

const file = (...packets: Uint8Array[]) => {
  const out = new Uint8Array(packets.length * 24);
  packets.forEach((p, i) => out.set(p, i * 24));
  return out;
};

const pixel = (image: { data: Uint8ClampedArray }, x: number, y: number) =>
  Array.from(image.data.subarray((y * CDG_WIDTH + x) * 4, (y * CDG_WIDTH + x) * 4 + 3));

test('draws the packets played by a point in the song', () => {
  const cdg = new Cdg(
    file(
      // Colour 1 is pure red (rrrr gggg bbbb = f 0 0), colour 2 pure blue.
      packet(30, [0, 0, 0x3c, 0x00, 0x00, 0x0f]),
      packet(1, [1]), // clear to red
      // The tile at row 1, column 1 (pixels 6–11 × 12–23: the visible corner): left half blue.
      packet(6, [1, 2, 1, 1, ...Array<number>(12).fill(0b111000)]),
    ),
  );
  const image = { data: new Uint8ClampedArray(CDG_WIDTH * CDG_HEIGHT * 4) };
  expect(cdg.seek(10)).toBe(true); // 3 packets by 10 ms
  cdg.draw(image);
  expect(pixel(image, 0, 0)).toEqual([0, 0, 255]);
  expect(pixel(image, 3, 0)).toEqual([255, 0, 0]);
  expect(pixel(image, 100, 100)).toEqual([255, 0, 0]);
  expect(cdg.seek(10)).toBe(false); // nothing new to draw
});

test('starts over when the song goes back', () => {
  const cdg = new Cdg(file(packet(30, [0, 0, 0x3c, 0]), packet(1, [1])));
  const image = { data: new Uint8ClampedArray(CDG_WIDTH * CDG_HEIGHT * 4) };
  cdg.seek(1000);
  expect(cdg.seek(3)).toBe(true); // back before the clear: the palette alone
  cdg.draw(image);
  expect(pixel(image, 0, 0)).toEqual([0, 0, 0]);
});

test('scrolls the picture a tile, filling behind it', () => {
  const cdg = new Cdg(
    file(
      packet(30, [0, 0, 0x3c, 0, 0, 0x0f]),
      packet(1, [1]),
      packet(6, [1, 2, 1, 1, ...Array<number>(12).fill(0b111111)]), // a blue tile at the corner
      packet(20, [0, 0b010000, 0]), // scroll right a tile, filling with colour 0 (black)
    ),
  );
  const image = { data: new Uint8ClampedArray(CDG_WIDTH * CDG_HEIGHT * 4) };
  cdg.seek(20);
  cdg.draw(image);
  expect(pixel(image, 0, 0)).toEqual([255, 0, 0]); // what was left of it, in the border
  expect(pixel(image, 6, 0)).toEqual([0, 0, 255]);
});
