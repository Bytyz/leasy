// Positional proximity for the nearby-rival death sound: center of the camera
// view is loudest, corners are quietest, and anything off-screen is silent.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { screenSoundCloseness } from '../src/game/util.ts';

test('nearby death sound is loudest at the center and silent outside the view', () => {
  assert.equal(screenSoundCloseness(0, 0, 0, 0, 640, 360), 1);
  assert.equal(screenSoundCloseness(640, 360, 0, 0, 640, 360), 0);
  const edge = screenSoundCloseness(640, 0, 0, 0, 640, 360);
  assert.ok(edge !== null && Math.abs(edge - (1 - Math.SQRT1_2)) < 1e-12);
  assert.equal(screenSoundCloseness(641, 0, 0, 0, 640, 360), null);
  assert.equal(screenSoundCloseness(0, -361, 0, 0, 640, 360), null);
  assert.equal(screenSoundCloseness(0, 0, 0, 0, 0, 360), null);
});
