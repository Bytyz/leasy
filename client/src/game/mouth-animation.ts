// Appearance/disappearance timing for ground mouths: they grow from the
// center on spawn and collapse back to point 0 when removed or relocated.

export const MOUTH_APPEAR_MS = 450;
export const MOUTH_DISAPPEAR_MS = 400;
// Idle mouths chew once per active lifetime, on average when about a third
// of that lifetime remains (randomized smoothly between 25% and 5/12).
export const MOUTH_IDLE_CHEW_REMAIN_MIN = 0.25;
export const MOUTH_IDLE_CHEW_REMAIN_MAX = 5 / 12;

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

/**
 * Delay from first observing an active mouth until its single idle chewing
 * animation, given the remaining active time reported by the server.
 */
export function mouthIdleChewDelay(activeRemainingMs: number, id: number): number {
  const remainFraction =
    MOUTH_IDLE_CHEW_REMAIN_MIN +
    seed01(id % 0xffffffff, 197) * (MOUTH_IDLE_CHEW_REMAIN_MAX - MOUTH_IDLE_CHEW_REMAIN_MIN);
  return Math.max(0, activeRemainingMs * (1 - remainFraction));
}
