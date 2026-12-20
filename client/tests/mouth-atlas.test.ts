// The JPEG color layer and the grayscale alpha mask recombine into one atlas
// with a transparent gutter around every frame.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  MOUTH_ATLAS_GUTTER,
  MOUTH_FRAME_COUNT,
  MOUTH_FRAME_SIZE,
  MOUTH_SHEET_COLS,
  packMouthAtlas,
} from '../src/game/mouth-atlas.ts';

const ROWS = Math.ceil(MOUTH_FRAME_COUNT / MOUTH_SHEET_COLS);
const W = MOUTH_SHEET_COLS * MOUTH_FRAME_SIZE;
const H = ROWS * MOUTH_FRAME_SIZE;

function sheet(fill: (x: number, y: number) => [number, number, number]): Uint8ClampedArray {
  const px = new Uint8ClampedArray(W * H * 4);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const [r, g, b] = fill(x, y);
      const o = (y * W + x) * 4;
      px[o] = r;
      px[o + 1] = g;
      px[o + 2] = b;
      px[o + 3] = 255;
    }
  }
  return px;
}

test('mouth atlas recombines color and mask per frame with a transparent gutter', () => {
  const frameOf = (x: number, y: number): number =>
    Math.floor(y / MOUTH_FRAME_SIZE) * MOUTH_SHEET_COLS + Math.floor(x / MOUTH_FRAME_SIZE);
  // Color encodes the frame index; the mask is opaque except a transparent
  // first column inside each frame and a 128 alpha on the last one.
  const color = sheet((x, y) => [frameOf(x, y) * 10, 7, 9]);
  const mask = sheet((x) => {
    const fx = x % MOUTH_FRAME_SIZE;
    const a = fx === 0 ? 0 : fx === MOUTH_FRAME_SIZE - 1 ? 128 : 255;
    return [a, a, a];
  });
  const atlas = packMouthAtlas(color, mask, W, H);
  assert.ok(atlas);
  const cell = MOUTH_FRAME_SIZE + 2 * MOUTH_ATLAS_GUTTER;
  assert.equal(atlas.width, MOUTH_SHEET_COLS * cell);
  assert.equal(atlas.height, ROWS * cell);
  assert.equal(atlas.frames.length, MOUTH_FRAME_COUNT);
  const at = (x: number, y: number): number[] => {
    const o = (y * atlas.width + x) * 4;
    return Array.from(atlas.data.subarray(o, o + 4));
  };
  for (let f = 0; f < MOUTH_FRAME_COUNT; f++) {
    const r = atlas.frames[f];
    assert.deepEqual(r, {
      x: (f % MOUTH_SHEET_COLS) * cell + MOUTH_ATLAS_GUTTER,
      y: Math.floor(f / MOUTH_SHEET_COLS) * cell + MOUTH_ATLAS_GUTTER,
      width: MOUTH_FRAME_SIZE,
      height: MOUTH_FRAME_SIZE,
    });
    const midY = r.y + 50;
    assert.deepEqual(at(r.x + 1, midY), [f * 10, 7, 9, 255], `frame ${f} body`);
    assert.deepEqual(at(r.x, midY), [0, 0, 0, 0], `frame ${f} masked column`);
    assert.deepEqual(at(r.x + MOUTH_FRAME_SIZE - 1, midY), [f * 10, 7, 9, 128], `frame ${f} soft edge`);
    // Gutter texels on both sides stay transparent.
    assert.deepEqual(at(r.x - 1, midY), [0, 0, 0, 0], `frame ${f} left gutter`);
    assert.deepEqual(at(r.x + MOUTH_FRAME_SIZE, midY), [0, 0, 0, 0], `frame ${f} right gutter`);
    assert.deepEqual(at(r.x + 1, r.y - 1), [0, 0, 0, 0], `frame ${f} top gutter`);
  }
});

test('mouth atlas rejects a sheet smaller than the frame grid', () => {
  const px = new Uint8ClampedArray(4 * 4 * 4);
  assert.equal(packMouthAtlas(px, px, 4, 4), null);
});
