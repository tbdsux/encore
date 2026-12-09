/**
 * CD+G graphics, the lyrics screen of MP3+CDG karaoke songs: a 300×216 picture of 16 colours,
 * drawn by the 24-byte packets of a .cdg file, 300 of them each second of the song.
 */

/** The part of the picture a player shows; the rest is the border. */
export const CDG_WIDTH = 288;
export const CDG_HEIGHT = 192;

const WIDTH = 300;
const HEIGHT = 216;
const PACKET = 24;
const PACKETS_PER_MS = 0.3;
const CDG_COMMAND = 0x09;

export class Cdg {
  private readonly pixels = new Uint8Array(WIDTH * HEIGHT);
  private readonly palette = new Uint8Array(16 * 3);
  /** Packets played so far. */
  private played = 0;
  private hOffset = 0;
  private vOffset = 0;
  private changed = true;

  private readonly file: Uint8Array;

  constructor(file: Uint8Array) {
    this.file = file;
  }

  /**
   * Plays the packets up to `ms` into the song (from the start when it goes back) and reports
   * whether the picture changed since the last call.
   */
  seek(ms: number): boolean {
    const target = Math.min(Math.floor(ms * PACKETS_PER_MS), Math.floor(this.file.length / PACKET));
    if (target < this.played) {
      this.pixels.fill(0);
      this.palette.fill(0);
      this.played = this.hOffset = this.vOffset = 0;
      this.changed = true;
    }
    for (; this.played < target; this.played++) this.packet(this.played * PACKET);
    const changed = this.changed;
    this.changed = false;
    return changed;
  }

  /** Writes the visible picture into `image`, CDG_WIDTH × CDG_HEIGHT RGBA pixels. */
  draw(image: { data: Uint8ClampedArray }): void {
    for (let y = 0; y < CDG_HEIGHT; y++) {
      for (let x = 0; x < CDG_WIDTH; x++) {
        const color = this.pixels[(y + 12 + this.vOffset) * WIDTH + x + 6 + this.hOffset]! * 3;
        const at = (y * CDG_WIDTH + x) * 4;
        image.data[at] = this.palette[color]!;
        image.data[at + 1] = this.palette[color + 1]!;
        image.data[at + 2] = this.palette[color + 2]!;
        image.data[at + 3] = 255;
      }
    }
  }

  private packet(at: number): void {
    if ((this.file[at]! & 0x3f) !== CDG_COMMAND) return;
    const data = (i: number) => this.file[at + 4 + i]! & 0x3f;
    switch (this.file[at + 1]! & 0x3f) {
      case 1: // memory preset: clear the screen
        this.pixels.fill(data(0) & 0x0f);
        break;
      case 2: // border preset
        this.fill(data(0) & 0x0f, (x, y) => x < 6 || x >= WIDTH - 6 || y < 12 || y >= HEIGHT - 12);
        break;
      case 6: // tile block
      case 38: // tile block, XOR
        this.tile(data, (this.file[at + 1]! & 0x3f) === 38);
        break;
      case 20: // scroll, filling with a colour
      case 24: // scroll, wrapping around
        this.scroll(data, (this.file[at + 1]! & 0x3f) === 24);
        break;
      case 30: // colours 0–7
      case 31: // colours 8–15
        for (let i = 0; i < 8; i++) {
          const [high, low] = [data(2 * i), data(2 * i + 1)];
          const color = ((this.file[at + 1]! & 0x3f) === 31 ? 8 : 0) + i;
          // 4 bits a channel: rrrr gggg bbbb over two 6-bit bytes.
          this.palette[color * 3] = ((high >> 2) & 0x0f) * 17;
          this.palette[color * 3 + 1] = (((high & 0x03) << 2) | (low >> 4)) * 17;
          this.palette[color * 3 + 2] = (low & 0x0f) * 17;
        }
        break;
      default:
        return; // transparency and unknown instructions draw nothing
    }
    this.changed = true;
  }

  private fill(color: number, where: (x: number, y: number) => boolean): void {
    for (let y = 0; y < HEIGHT; y++) {
      for (let x = 0; x < WIDTH; x++) if (where(x, y)) this.pixels[y * WIDTH + x] = color;
    }
  }

  /** A 6×12 tile: each of 12 rows is 6 bits, the left pixel first, set bits in the second colour. */
  private tile(data: (i: number) => number, xor: boolean): void {
    const colors = [data(0) & 0x0f, data(1) & 0x0f];
    const top = (data(2) & 0x1f) * 12;
    const left = (data(3) & 0x3f) * 6;
    if (top + 12 > HEIGHT || left + 6 > WIDTH) return;
    for (let row = 0; row < 12; row++) {
      const bits = data(4 + row);
      for (let col = 0; col < 6; col++) {
        const at = (top + row) * WIDTH + left + col;
        const color = colors[(bits >> (5 - col)) & 1]!;
        this.pixels[at] = xor ? this.pixels[at]! ^ color : color;
      }
    }
  }

  /** Moves the picture a tile in any direction and sets the smooth-scroll offsets. */
  private scroll(data: (i: number) => number, wrap: boolean): void {
    const fillColor = data(0) & 0x0f;
    const [h, v] = [data(1), data(2)];
    this.hOffset = Math.min(h & 0x07, 5);
    this.vOffset = Math.min(v & 0x0f, 11);
    const dx = [0, 6, -6][(h >> 4) & 0x03] ?? 0;
    const dy = [0, 12, -12][(v >> 4) & 0x03] ?? 0;
    if (dx === 0 && dy === 0) return;
    const before = this.pixels.slice();
    for (let y = 0; y < HEIGHT; y++) {
      for (let x = 0; x < WIDTH; x++) {
        const [fromX, fromY] = [x - dx, y - dy];
        const inside = fromX >= 0 && fromX < WIDTH && fromY >= 0 && fromY < HEIGHT;
        this.pixels[y * WIDTH + x] = inside
          ? before[fromY * WIDTH + fromX]!
          : wrap
            ? before[((fromY + HEIGHT) % HEIGHT) * WIDTH + ((fromX + WIDTH) % WIDTH)]!
            : fillColor;
      }
    }
  }
}
