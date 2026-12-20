// Appearance/disappearance timing for ground mouths: they grow from the
// center on spawn and collapse back to point 0 when removed or relocated.

export const MOUTH_APPEAR_MS = 450;
export const MOUTH_DISAPPEAR_MS = 400;
// Idle mouths occasionally chew on their own, but not too often.
export const MOUTH_IDLE_CHEW_MIN_MS = 30000;
export const MOUTH_IDLE_CHEW_MAX_MS = 50000;

import { seed01 } from './util.ts';

function smoothstep01(value: number): number {
  const u = Math.min(1, Math.max(0, value));
  return u * u * (3 - 2 * u);
}

/** 0 at appearStartMs, easing smoothly to 1 after MOUTH_APPEAR_MS. */
export function mouthAppearScale(now: number, appearStartMs: number): number {
  return smoothstep01((now - appearStartMs) / MOUTH_APPEAR_MS);
}

/** 1 at disappearStartMs, easing smoothly to 0 after MOUTH_DISAPPEAR_MS. */
export function mouthDisappearFactor(now: number, disappearStartMs: number): number {
  return 1 - smoothstep01((now - disappearStartMs) / MOUTH_DISAPPEAR_MS);
}

export function mouthDisappearFinished(now: number, disappearStartMs: number): boolean {
  return now - disappearStartMs >= MOUTH_DISAPPEAR_MS;
}

/** Deterministic per-mouth delay before the next idle chewing animation. */
export function mouthIdleChewDelay(id: number, sequence: number): number {
  const t = seed01((id % 0xffffffff) + sequence * 7919, 197);
  return MOUTH_IDLE_CHEW_MIN_MS + t * (MOUTH_IDLE_CHEW_MAX_MS - MOUTH_IDLE_CHEW_MIN_MS);
}
