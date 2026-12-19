import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  arrowDirection,
  arrowStartInput,
  inputForHeading,
  steerTargetForInput,
} from '../src/game/steering.ts';

const TWO_PI = Math.PI * 2;

function norm(angle: number): number {
  return ((angle % TWO_PI) + TWO_PI) % TWO_PI;
}

function nearAngle(actual: number, expected: number, what: string): void {
  let diff = (actual - expected) % TWO_PI;
  if (diff > Math.PI) diff -= TWO_PI;
  if (diff < -Math.PI) diff += TWO_PI;
  assert.ok(Math.abs(diff) < 1e-12, `${what}: ${actual} vs ${expected}`);
}

test('control inversion mirrors the steering target across the vertical axis', () => {
  assert.equal(steerTargetForInput(0.7, false), 0.7);
  assert.equal(steerTargetForInput(-0.5, false), -0.5);

  nearAngle(steerTargetForInput(0, true), Math.PI, 'right input steers left');
  nearAngle(steerTargetForInput(0.7, true), Math.PI - 0.7, 'general angle');
  nearAngle(steerTargetForInput(Math.PI, true), 0, 'left input steers right');
  nearAngle(steerTargetForInput(-0.7, true), Math.PI + 0.7, 'negative angle');
});

test('heading to input is the same self-inverse mirror as input to target', () => {
  for (const angle of [-Math.PI, -1.2, -0.7, 0, 0.7, 1.2, Math.PI, Math.PI / 2]) {
    const raw = inputForHeading(angle, true);
    nearAngle(steerTargetForInput(raw, true), angle, `mirror twice for ${angle}`);
    assert.equal(inputForHeading(angle, false), angle);
  }
});

test('arrow keys match by code or fallback key', () => {
  assert.equal(arrowDirection('ArrowLeft', 'ArrowLeft'), 'left');
  assert.equal(arrowDirection('ArrowRight', 'ArrowRight'), 'right');
  assert.equal(arrowDirection('ArrowUp', 'ArrowUp'), 'up');
  assert.equal(arrowDirection('ArrowDown', 'ArrowDown'), 'down');
  // Some embedded/assistive keyboards send an empty code; event.key still works.
  assert.equal(arrowDirection('', 'ArrowRight'), 'right');
  assert.equal(arrowDirection('', 'ArrowLeft'), 'left');
  assert.equal(arrowDirection('', ''), null);
  assert.equal(arrowDirection('KeyA', 'a'), null);
});

test('arrow steering starts from raw input equivalent to the current heading', () => {
  // No heading yet: keep the existing pointer input.
  assert.equal(arrowStartInput(null, 1.234, true), 1.234);
  assert.equal(arrowStartInput(null, 1.234, false), 1.234);

  // Not inverted: heading is raw input directly.
  assert.equal(arrowStartInput(0.7, 1.2, false), 0.7);

  // Inverted horizontal heading: starting from ownAngle verbatim used to jump
  // to pi - heading (a U-turn). The raw input must map back to the heading.
  const heading = 0.7;
  const raw = arrowStartInput(heading, 99, true);
  nearAngle(raw, Math.PI - heading, 'raw input for inverted heading');
  nearAngle(
    steerTargetForInput(raw, true),
    heading,
    'predictor keeps the current heading when arrows start',
  );
  assert.ok(
    Math.abs(norm(steerTargetForInput(heading, true)) - heading) > 1,
    'the old verbatim heading copy would have caused a large turn',
  );
});
