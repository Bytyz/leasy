// The displayed playable-circle radius eases toward snapshot updates with
// velocity feed-forward, so the border and hazard tint glide evenly instead
// of pulsing at the 10 Hz snapshot rate.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RadiusSmoother } from '../src/game/radius-smoother.ts';

test('radius smoother eases toward a fixed target with inertia and settles', () => {
  const smoother = new RadiusSmoother(1000);
  let now = 1000;
  smoother.setTarget(1000, now);
  assert.equal(smoother.step(1 / 60, now), 1000);
  smoother.setTarget(1250, now);
  now += 1000 / 60;
  const first = smoother.step(1 / 60, now);
  assert.ok(first > 1000 && first < 1005, `first visual step = ${first}`);
  let previous = first;
  for (let i = 0; i < 30; i++) {
    now += 1000 / 60;
    // Repeated snapshots with the same value mean the server stopped moving.
    if (i % 6 === 5) smoother.setTarget(1250, now);
    const next = smoother.step(1 / 60, now);
    assert.ok(next >= previous && next <= 1250, `radius overshot or reversed: ${previous} -> ${next}`);
    previous = next;
  }
  assert.ok(previous > 1000 && previous < 1250);
  for (let i = 0; i < 300; i++) {
    now += 1000 / 60;
    if (i % 6 === 5) smoother.setTarget(1250, now);
    smoother.step(1 / 60, now);
  }
  assert.equal(smoother.radius, 1250);
});

test('radius smoother follows a 10 Hz shrinking zone without speed ripple', () => {
  const smoother = new RadiusSmoother(8000);
  let now = 1000;
  let target = 8000;
  smoother.setTarget(target, now);
  let previous = smoother.radius;
  const deltas: number[] = [];
  for (let frame = 0; frame < 240; frame++) {
    now += 1000 / 60;
    if ((frame + 1) % 6 === 0) {
      // Server shrinking at 36 units/s, delivered in 10 Hz snapshots.
      target -= 3.6;
      smoother.setTarget(target, now);
    }
    const next = smoother.step(1 / 60, now);
    if (frame >= 90) deltas.push(next - previous);
    previous = next;
  }
  // In steady motion every 60 fps frame should advance by almost exactly
  // 36/60 = 0.6 units; no 10 Hz stop/go ripple.
  const min = Math.min(...deltas);
  const max = Math.max(...deltas);
  assert.ok(max - min < 0.03, `frame delta ripple = ${min.toFixed(4)}..${max.toFixed(4)}`);
  assert.ok(Math.abs(smoother.radius - target) < 2, `lag = ${target - smoother.radius}`);

  // Once the server stops changing the radius, repeated equal snapshots let
  // the velocity estimate decay and the zone settles exactly.
  for (let frame = 0; frame < 180; frame++) {
    now += 1000 / 60;
    if ((frame + 1) % 6 === 0) smoother.setTarget(target, now);
    smoother.step(1 / 60, now);
  }
  assert.equal(smoother.radius, target);
});

test('radius smoother stays stable for long frames and stale targets', () => {
  const smoother = new RadiusSmoother(1000);
  smoother.setTarget(2000, 1000);
  const afterLongFrame = smoother.step(0.25, 1250);
  assert.ok(afterLongFrame > 1000 && afterLongFrame < 2000, `long frame = ${afterLongFrame}`);
  // No snapshots for a long time: extrapolation stops and it returns to the
  // last authoritative value.
  for (let i = 0; i < 180; i++) smoother.step(1 / 60, 1250 + (i + 1) * 16);
  assert.equal(smoother.radius, 2000);
  smoother.setTarget(1000, 9000);
  for (let i = 0; i < 180; i++) smoother.step(1 / 60, 9000 + (i + 1) * 16);
  assert.equal(smoother.radius, 1000);
  smoother.reset(800);
  assert.equal(smoother.step(0.016, 20000), 800);
});

test('radius smoother eases an instant zone snap without overshooting', () => {
  // The server snaps the zone at start-up and for queued join waves: one
  // snapshot jumps 1000 -> 19200. The display must glide there, not fly past
  // it by extrapolating the jump as a velocity.
  const smoother = new RadiusSmoother(1000);
  let now = 1000;
  smoother.setTarget(1000, now);
  smoother.step(1 / 60, now);
  let previous = smoother.radius;
  let settledAt = -1;
  for (let frame = 0; frame < 180; frame++) {
    now += 1000 / 60;
    if (frame % 6 === 0) smoother.setTarget(19200, now);
    const next = smoother.step(1 / 60, now);
    assert.ok(next >= previous - 1e-9, `snap reversed: ${previous} -> ${next}`);
    assert.ok(next <= 19200 + 5, `snap overshot: ${next}`);
    if (settledAt < 0 && Math.abs(next - 19200) < 1) settledAt = frame;
    previous = next;
  }
  assert.ok(settledAt >= 0 && settledAt < 120, `settled at frame ${settledAt}`);
});
