// Invisibility fades in and out over one second instead of snapping to the
// ghost alpha, so both the owner and nearby viewers see a smooth transition.
export const INVIS_ALPHA = 0.02;
export const INVIS_FADE_SECONDS = 1;

/** Moves the current alpha toward the target over INVIS_FADE_SECONDS. */
export function stepInvisibilityAlpha(current: number, invisible: boolean, dtSeconds: number): number {
  const target = invisible ? INVIS_ALPHA : 1;
  const step = ((1 - INVIS_ALPHA) / INVIS_FADE_SECONDS) * Math.max(0, dtSeconds);
  if (current > target) return Math.max(target, current - step);
  if (current < target) return Math.min(target, current + step);
  return target;
}
