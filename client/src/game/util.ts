// Small helpers shared by the render layers.

/** Deterministic per-id pseudo-random value in [0, 1) for visual variation. */
export function seed01(id: number, salt: number): number {
  let h = (Math.imul(id, 0x9e3779b1) ^ Math.imul(salt + 1, 0x85ebca6b)) >>> 0;
  h ^= h >>> 16;
  h = Math.imul(h, 0x7feb352d) >>> 0;
  h ^= h >>> 15;
  h = Math.imul(h, 0x846ca68b) >>> 0;
  h ^= h >>> 16;
  return (h >>> 0) / 4294967296;
}

/**
 * World-space rectangle used to skip off-screen render work. It is the
 * camera view plus a generous margin, so anything that can touch the screen
 * this frame is inside it.
 */
export interface ViewRect {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

export function pointInView(view: ViewRect, x: number, y: number): boolean {
  return x >= view.minX && x <= view.maxX && y >= view.minY && y <= view.maxY;
}

/**
 * Closeness (0..1) of a world point to the camera center for positional SFX,
 * or null when the point is outside the visible camera rectangle. Center is 1
 * and screen corners are 0.
 */
export function screenSoundCloseness(
  x: number,
  y: number,
  cameraX: number,
  cameraY: number,
  halfW: number,
  halfH: number,
): number | null {
  if (halfW <= 0 || halfH <= 0) return null;
  const nx = (x - cameraX) / halfW;
  const ny = (y - cameraY) / halfH;
  if (Math.abs(nx) > 1 || Math.abs(ny) > 1) return null;
  const edge = Math.min(1, Math.hypot(nx, ny) / Math.SQRT2);
  return 1 - edge;
}
