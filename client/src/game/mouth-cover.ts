// Detects when a ground mouth is fully covered by snake bodies so the mouth
// layer can draw an indicator above the snakes.
import type { Point } from '../net/protocol';

export interface MouthCoverBody {
  path: readonly Point[];
  radius: number;
}

// The covered-mouth hint stays intentionally subtle: it fades between 0 and
// this low maximum instead of showing a bright opaque ghost mouth.
export const OCCLUDED_MOUTH_MAX_ALPHA = 0.35;

/** Flickering alpha (0..OCCLUDED_MOUTH_MAX_ALPHA) for a covered mouth hint. */
export function occludedMouthAlpha(nowMs: number, phase: number): number {
  const wave = 0.5 + 0.5 * Math.sin(nowMs * 0.009 + phase);
  return OCCLUDED_MOUTH_MAX_ALPHA * wave * wave;
}

function pointSegmentDistance(px: number, py: number, x1: number, y1: number, x2: number, y2: number): number {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const len2 = dx * dx + dy * dy;
  let t = len2 > 1e-9 ? ((px - x1) * dx + (py - y1) * dy) / len2 : 0;
  t = Math.max(0, Math.min(1, t));
  return Math.hypot(px - (x1 + dx * t), py - (y1 + dy * t));
}

function pointCovered(px: number, py: number, bodies: readonly MouthCoverBody[]): boolean {
  for (const body of bodies) {
    const path = body.path;
    if (path.length === 0 || body.radius <= 0) continue;
    if (path.length === 1) {
      if (Math.hypot(px - path[0].x, py - path[0].y) <= body.radius) return true;
      continue;
    }
    for (let i = 1; i < path.length; i++) {
      const a = path[i - 1];
      const b = path[i];
      if (pointSegmentDistance(px, py, a.x, a.y, b.x, b.y) <= body.radius) return true;
    }
  }
  return false;
}

/**
 * True when the whole mouth circle is inside the union of the snake bodies.
 * The center is checked first (cheap early-out); inner and outer rings make
 * sure no visible part of the mouth pokes out.
 */
export function mouthCoveredByBodies(
  centerX: number,
  centerY: number,
  radius: number,
  bodies: readonly MouthCoverBody[],
): boolean {
  if (radius <= 0 || bodies.length === 0) return false;
  if (!pointCovered(centerX, centerY, bodies)) return false;
  const inner = radius * 0.55;
  for (let i = 0; i < 8; i++) {
    const angle = (i * Math.PI) / 4;
    if (!pointCovered(centerX + Math.cos(angle) * inner, centerY + Math.sin(angle) * inner, bodies)) return false;
  }
  const outer = radius * 0.95;
  for (let i = 0; i < 12; i++) {
    const angle = (i * Math.PI) / 6;
    if (!pointCovered(centerX + Math.cos(angle) * outer, centerY + Math.sin(angle) * outer, bodies)) return false;
  }
  return true;
}
