// Virtual joystick math for touch steering over the radar minimap.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  JOYSTICK_DEADZONE_RATIO,
  JOYSTICK_MAX_RADIUS_RATIO,
  sampleJoystick,
} from '../src/joystick.ts';

test('joystick clamps the knob and reports the pointer angle', () => {
  assert.ok(JOYSTICK_MAX_RADIUS_RATIO > 0.2 && JOYSTICK_MAX_RADIUS_RATIO < 0.35);
  assert.ok(JOYSTICK_DEADZONE_RATIO > 0 && JOYSTICK_DEADZONE_RATIO < 0.3);

  const center = sampleJoystick(100, 100, 100, 100, 30);
  assert.deepEqual(center, { dx: 0, dy: 0, angle: null });

  const right = sampleJoystick(150, 100, 100, 100, 30);
  assert.equal(right.dx, 30);
  assert.equal(right.dy, 0);
  assert.equal(right.angle, 0);

  const left = sampleJoystick(0, 100, 100, 100, 30);
  assert.equal(left.dx, -30);
  assert.equal(left.dy, 0);
  assert.ok(Math.abs(left.angle - Math.PI) < 1e-12);

  const up = sampleJoystick(100, 40, 100, 100, 30);
  assert.equal(up.dx, 0);
  assert.equal(up.dy, -30);
  assert.ok(Math.abs(up.angle + Math.PI / 2) < 1e-12);

  const tiny = sampleJoystick(102, 100, 100, 100, 30);
  assert.equal(tiny.angle, null);
  assert.ok(tiny.dx > 0 && tiny.dx < 103 - 100);
  assert.ok(Math.hypot(tiny.dx, tiny.dy) <= 30 + 1e-9);
});
