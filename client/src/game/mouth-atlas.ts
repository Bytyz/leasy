// Packs the mouth chewing sheet into a single texture atlas.
//
// The sheet ships as a JPEG color layer plus a grayscale PNG alpha mask
// (server/cmd/mouthsheet): the artwork is photographic, so the lossless RGBA
// PNG was ~1 MB against ~330 KB for the pair. The client recombines them
// here, once, into one RGBA atlas: one GPU texture for all frames (sprites
// batch, no per-frame texture switches) instead of 24 separate canvases.
//
// Frames get a transparent 1 px gutter so bilinear filtering at a sprite's
// edge never picks up a texel of the neighboring frame.

export const MOUTH_FRAME_SIZE = 192;
export const MOUTH_SHEET_COLS = 6;
export const MOUTH_FRAME_COUNT = 24; // 6x4 sheet generated from the mouth artwork
export const MOUTH_ATLAS_GUTTER = 1;

export interface MouthFrameRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface MouthAtlas {
  width: number;
  height: number;
  /** Non-premultiplied RGBA, ready for ImageData. */
  data: Uint8ClampedArray<ArrayBuffer>;
  frames: MouthFrameRect[];
}

/**
 * Builds the atlas from the decoded color and mask pixels (both RGBA, as
 * getImageData returns them, `sheetWidth` pixels wide). The mask's red
 * channel is the alpha. Returns null when the sheet is too small for the
 * expected frame grid.
 */
export function packMouthAtlas(
  color: Uint8ClampedArray,
  mask: Uint8ClampedArray,
  sheetWidth: number,
  sheetHeight: number,
): MouthAtlas | null {
  const rows = Math.ceil(MOUTH_FRAME_COUNT / MOUTH_SHEET_COLS);
  const size = MOUTH_FRAME_SIZE;
  if (
    sheetWidth < MOUTH_SHEET_COLS * size ||
    sheetHeight < rows * size ||
    color.length < sheetWidth * sheetHeight * 4 ||
    mask.length < sheetWidth * sheetHeight * 4
  ) {
    return null;
  }
  const cell = size + 2 * MOUTH_ATLAS_GUTTER;
  const width = MOUTH_SHEET_COLS * cell;
  const height = rows * cell;
  const data = new Uint8ClampedArray(width * height * 4);
  const frames: MouthFrameRect[] = [];
  for (let f = 0; f < MOUTH_FRAME_COUNT; f++) {
    const col = f % MOUTH_SHEET_COLS;
    const row = Math.floor(f / MOUTH_SHEET_COLS);
    const sx = col * size;
    const sy = row * size;
    const dx = col * cell + MOUTH_ATLAS_GUTTER;
    const dy = row * cell + MOUTH_ATLAS_GUTTER;
    for (let y = 0; y < size; y++) {
      let s = ((sy + y) * sheetWidth + sx) * 4;
      let d = ((dy + y) * width + dx) * 4;
      for (let x = 0; x < size; x++, s += 4, d += 4) {
        const a = mask[s];
        if (a === 0) continue; // stays transparent black
        data[d] = color[s];
        data[d + 1] = color[s + 1];
        data[d + 2] = color[s + 2];
        data[d + 3] = a;
      }
    }
    frames.push({ x: dx, y: dy, width: size, height: size });
  }
  return { width, height, data, frames };
}
