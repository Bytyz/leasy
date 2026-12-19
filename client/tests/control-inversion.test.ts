import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  ControlInversion,
  ORB_INVERT_SECONDS,
} from '../src/game/control-inversion.ts';

test('inversion reports start and expiry exactly once', () => {
  const inv = new ControlInversion();
  inv.pickup(1000, 100); // until = 1000 + 10000 - 50
  assert.equal(inv.remaining(1000), ORB_INVERT_SECONDS - 0.05);
  assert.equal(inv.poll(1000, true), true);
  assert.equal(inv.reportedActive, true);
  assert.equal(inv.poll(1500, true), null);
  assert.equal(inv.poll(1000 + ORB_INVERT_SECONDS * 1000 - 51, true), null);
  assert.equal(inv.poll(1000 + ORB_INVERT_SECONDS * 1000 - 50, true), false);
  assert.equal(inv.reportedActive, false);
  assert.equal(inv.remaining(20000), 0);
});

test('refreshing keeps the anchor; a snapshot timer extends the deadline', () => {
  const inv = new ControlInversion();
  inv.pickup(1000, 0);
  assert.equal(inv.poll(1000, true), true);
  inv.pickup(5000, 0);
  assert.equal(inv.active(1000 + ORB_INVERT_SECONDS * 1000 - 1), true);
  assert.equal(inv.active(1000 + ORB_INVERT_SECONDS * 1000), false);

  inv.syncFromSnapshot(6000, ORB_INVERT_SECONDS, 0);
  assert.equal(inv.poll(6000, true), null, 'refresh does not re-anchor');
  assert.equal(inv.active(6000 + ORB_INVERT_SECONDS * 1000 - 1), true);
  assert.equal(inv.active(6000 + ORB_INVERT_SECONDS * 1000), false);
});

test('death while inverted mirrors the pointer back once', () => {
  const inv = new ControlInversion();
  inv.pickup(1000, 0);
  assert.equal(inv.poll(1000, true), true);

  // Dead/no-prediction frames must not silently clear the reported state;
  // the explicit end (markDead/markRespawning) owns the boundary callback.
  assert.equal(inv.poll(99999, false), null);

  assert.equal(inv.end(), true);
  assert.equal(inv.end(), false);
  assert.equal(inv.reportedActive, false);
  assert.equal(inv.active(1000), false);
  assert.equal(inv.poll(1000, true), null, 'respawned snake is not inverted');
});

test('reconnect mid-inversion does not mirror the pointer a second time', () => {
  const inv = new ControlInversion();
  inv.pickup(1000, 100);
  assert.equal(inv.poll(1000, true), true);

  // Welcome/reset clears the local deadline, but frames before the first
  // snapshot have no predicted snake and must not change the reported state.
  inv.resetForWelcome();
  assert.equal(inv.poll(1100, false), null);
  assert.equal(inv.reportedActive, true);

  // The resumed snake is still inverted: no boundary callback is due.
  inv.syncFromSnapshot(1200, ORB_INVERT_SECONDS - 1, 100);
  assert.equal(inv.poll(1200, true), null);
  assert.equal(inv.reportedActive, true);

  // Its expiry still fires once.
  const until = 1200 + (ORB_INVERT_SECONDS - 1) * 1000 - 50;
  assert.equal(inv.poll(until - 1, true), null);
  assert.equal(inv.poll(until, true), false);
});

test('reconnect after the server ended inversion mirrors back once', () => {
  const inv = new ControlInversion();
  inv.pickup(1000, 0);
  assert.equal(inv.poll(1000, true), true);

  inv.resetForWelcome();
  inv.syncFromSnapshot(1200, 0, 100);
  assert.equal(inv.poll(1200, true), false, 'stale inverted pointer is re-anchored');
  assert.equal(inv.reportedActive, false);
  assert.equal(inv.poll(1300, true), null);
});
