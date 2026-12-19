// Steering input/target transforms for the control-inversion debuff.
//
// While inversion is active the steering target is mirrored across the
// vertical axis: target = pi - input. The mirror is its own inverse, so the
// same transform maps a heading back to the raw input that steers to it.

function mirrorAngle(angle: number): number {
  const twoPi = Math.PI * 2;
  return (((Math.PI - angle) % twoPi) + twoPi) % twoPi;
}

/** Steering target used by the predictor/server for a raw input angle. */
export function steerTargetForInput(inputAngle: number, inverted: boolean): number {
  return inverted ? mirrorAngle(inputAngle) : inputAngle;
}

/** Raw input angle that steers to `heading` (used to re-anchor the pointer). */
export function inputForHeading(heading: number, inverted: boolean): number {
  return inverted ? mirrorAngle(heading) : heading;
}

/**
 * Pointer input when arrow steering starts from the current heading.
 * `pointerAngle` is always a raw input angle, so during inversion the current
 * heading must be mirrored back to raw input; copying the heading verbatim
 * would steer to pi - heading (an immediate U-turn).
 */
export function arrowStartInput(
  ownAngle: number | null,
  currentInput: number,
  inverted: boolean,
): number {
  return ownAngle === null ? currentInput : inputForHeading(ownAngle, inverted);
}

export type ArrowDirection = 'left' | 'right' | 'up' | 'down' | null;

/** Matches arrow keys by layout-independent code, falling back to event.key. */
export function arrowDirection(code: string, key: string): ArrowDirection {
  for (const value of [code, key]) {
    switch (value) {
      case 'ArrowLeft':
        return 'left';
      case 'ArrowRight':
        return 'right';
      case 'ArrowUp':
        return 'up';
      case 'ArrowDown':
        return 'down';
    }
  }
  return null;
}
