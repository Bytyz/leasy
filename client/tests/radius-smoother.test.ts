// The displayed playable-circle radius eases toward snapshot updates instead
// of jumping at 10 Hz, with slight critically damped inertia.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RadiusSmoother } from '../src/game/radius-smoother.ts';

test('radius smoother eases toward targets with inertia and settles', () => {
  const smoother = new RadiusSmoother(1000);
  assert.equal(smoother.step(1000, 1 / 60), 1000);
  const first = smoother.step(1250, 1 / 60);
  assert.ok(first > 1000 && first < 1005, `first visual step = ${first}`);
  let previous = first;
  for (let i = 0; i < 30; i++) {
    const next = smoother.step(1250, 1 / 60);
    assert.ok(next >= previous && next <= 1250, `radius overshot or reversed: ${previous} -> ${next}`);
    previous = next;
  }
  // Still lagging slightly after 0.5 s: that is the visual inertia.
  assert.ok(previous > 1000 && previous < 1250);
  for (let i = 0; i < 180; i++) smoother.step(1250, 1 / 60);
  assert.equal(smoother.radius, 1250);
});

test('radius smoother stays stable for long frames and follows direction changes', () => {
  const smoother = new RadiusSmoother(1000);
  const afterLongFrame = smoother.step(2000, 0.25);
  assert.ok(afterLongFrame > 1000 && afterLongFrame < 2000, `long frame = ${afterLongFrame}`);
  const moved = smoother.step(1000, 0.05);
  assert.ok(moved >= 1000 && moved <= 2000, `target reversal = ${moved}`);
  for (let i = 0; i < 240; i++) smoother.step(1000, 1 / 60);
  assert.equal(smoother.radius, 1000);
  smoother.reset(800);
  assert.equal(smoother.step(800, 0.016), 800);
});
