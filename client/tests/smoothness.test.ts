import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  REMOTE_RETENTION_MS,
  RemoteSnake,
  SnapshotClock,
  isRemoteListed,
  shouldForgetRemote,
} from '../src/game/remote.ts';
import { PredictedSnake, type PredictionConfig } from '../src/game/predicted.ts';
import type { SnakeState } from '../src/net/protocol.ts';

const cfg: PredictionConfig = {
  baseSpeed: 180,
  boostSpeed: 320,
  turnRate: 6.5,
  minBoostMass: 20,
  boostDrain: 0.05,
  radiusBase: 7,
  radiusScale: 1.05,
  spacingFactor: 0.6,
  baseSegments: 14,
  segmentsPerMass: 0.275,
  maxSegments: 160,
};

function snakeAt(x: number): SnakeState {
  return {
    id: 7,
    flags: 0,
    boost: false,
    self: false,
    stopped: false,
    speedUp: false,
    speedDown: false,
    protected: false,
    invisible: false,
    inverted: false,
    seed: false,
    skin: 0,
    mass: 30,
    bodyLen: 20,
    head: { x, y: 0 },
    angle: 0,
    name: 'test',
    emote: null,
    points: [
      { x: x - 10, y: 0 },
      { x: x - 20, y: 0 },
    ],
  };
}

test('rendered snake radius is capped like the server head hit circle', () => {
  const predicted = new PredictedSnake(cfg, 0, 0, 0, 20000, 0, 'huge');
  assert.equal(predicted.radius, 80);
  const remote = new RemoteSnake(cfg, { ...snakeAt(0), mass: 20000 }, 1000, 0);
  const sample = remote.sample(100);
  assert.ok(sample);
  assert.equal(sample.radius, 80);
});

test('remotes missing from the latest snapshot stop rendering immediately', () => {
  // Regression: invisible snakes are omitted from snapshots beyond the
  // server reveal radius. The 500 ms retention buffer must not keep drawing
  // their stale pose at full opacity.
  assert.equal(isRemoteListed(7, 7), true);
  assert.equal(isRemoteListed(7, 8), false);
  assert.equal(isRemoteListed(0, 1), false);

  const lastSeen = 1000;
  assert.equal(
    shouldForgetRemote(7, 8, lastSeen + 1, lastSeen),
    false,
    'entry stays in memory briefly for smooth reappearance',
  );
  assert.equal(
    shouldForgetRemote(7, 8, lastSeen + REMOTE_RETENTION_MS, lastSeen),
    false,
  );
  assert.equal(
    shouldForgetRemote(7, 8, lastSeen + REMOTE_RETENTION_MS + 1, lastSeen),
    true,
    'unlisted entry is disposed after the retention window',
  );
  assert.equal(
    shouldForgetRemote(8, 8, lastSeen + REMOTE_RETENTION_MS + 1, lastSeen),
    false,
    'a snake listed again is kept',
  );
});

test('remote snake uses a 3-frame buffer on the server tick timeline', () => {
  const remote = new RemoteSnake(cfg, snakeAt(0), 1000, 0);
  remote.push(snakeAt(180), 1100, 100);
  remote.push(snakeAt(360), 1200, 200);

  // Midpoint of the newest interval.
  let sample = remote.sample(150);
  assert.ok(sample);
  assert.ok(Math.abs(sample.head.x - 270) < 1e-6);

  // When playback is still in the previous interval, the older frame is used
  // instead of freezing on the newest pair.
  sample = remote.sample(90);
  assert.ok(sample);
  assert.ok(Math.abs(sample.head.x - 162) < 1e-6);

  // Extrapolation past the newest frame is bounded to 20 ms.
  sample = remote.sample(225);
  assert.ok(sample);
  assert.ok(Math.abs(sample.head.x - 396) < 1e-6);

  // A duplicate tick does not create a zero-span step.
  remote.push(snakeAt(9999), 1250, 200);
  sample = remote.sample(200);
  assert.ok(sample);
  assert.ok(Math.abs(sample.head.x - 360) < 1e-6);
});

test('remote interpolation keeps curved motion C1-smooth across snapshots', () => {
  const at = (x: number, y: number): SnakeState => ({
    ...snakeAt(x),
    head: { x, y },
    points: [
      { x: x - 20, y },
      { x: x - 40, y },
    ],
  });
  const remote = new RemoteSnake(cfg, at(100, 0), 1000, 0);
  remote.push(at(100 * Math.cos(0.4), 100 * Math.sin(0.4)), 1100, 100);
  remote.push(at(100 * Math.cos(0.8), 100 * Math.sin(0.8)), 1200, 200);
  const p99 = { ...remote.sample(99)!.head };
  const p100 = { ...remote.sample(100)!.head };
  const p101 = { ...remote.sample(101)!.head };
  const before = Math.atan2(p100.y - p99.y, p100.x - p99.x);
  const after = Math.atan2(p101.y - p100.y, p101.x - p100.x);
  let diff = Math.abs(after - before);
  if (diff > Math.PI) diff = Math.PI * 2 - diff;
  assert.ok(diff < 0.08, `velocity direction jumped by ${diff} rad at snapshot boundary`);
});

test('remote render smoothing follows steady motion without lag', () => {
  const remote = new RemoteSnake(cfg, snakeAt(0), 1000, 0);
  remote.push(snakeAt(180), 1100, 100);
  remote.push(snakeAt(360), 1200, 200);
  const first = remote.render(100, 1000 / 60);
  assert.ok(first);
  assert.equal(first.path.length, 128);
  assert.ok(Math.abs(first.head.x - 180) < 1e-6);

  // Constant velocity: the led filter lands exactly on the raw target (210
  // at 116.67 ms) instead of trailing it by the filter's 55 ms.
  const second = remote.render(100 + 1000 / 60, 1000 / 60);
  assert.ok(second);
  assert.ok(Math.abs(second.head.x - 210) < 1e-6, `smoothed head = ${second.head.x}`);
  assert.equal(second.path.length, 128);
});

test('remote render smoothing eases a speed change without reversing', () => {
  const remote = new RemoteSnake(cfg, snakeAt(0), 1000, 0);
  remote.push(snakeAt(180), 1100, 100);
  remote.push(snakeAt(360), 1200, 200);
  remote.render(100, 1000 / 60);
  // The snake slows from 1.8 to 0.6 units/ms at 200 ms.
  let pushed = false;
  let prev = remote.render(100, 1000 / 60)!.head.x;
  let maxDiff = 0;
  for (let t = 100 + 1000 / 60; t <= 290; t += 1000 / 60) {
    if (!pushed && t >= 190) {
      remote.push(snakeAt(420), 1300, 300);
      pushed = true;
    }
    const rendered = remote.render(t, 1000 / 60)!.head.x;
    const raw = remote.sample(t)!.head.x;
    assert.ok(rendered >= prev - 1e-9, `rendered head reversed at ${t}: ${prev} -> ${rendered}`);
    maxDiff = Math.max(maxDiff, Math.abs(rendered - raw));
    prev = rendered;
  }
  // The velocity step is smoothed (rendered differs from raw for a moment)
  // but stays close to it.
  assert.ok(maxDiff > 0.5 && maxDiff < 20, `max rendered/raw gap ${maxDiff}`);
});

test('snapshot clock smooths a latency drop without jumping the timeline', () => {
  const clock = new SnapshotClock();
  clock.reset();
  clock.observe(0, 1000);
  assert.equal(clock.serverTimeAt(1000), 0);

  // A later arrival with the same minimum latency leaves the offset stable.
  clock.observe(100, 1100);
  clock.advance(100);
  assert.ok(Math.abs(clock.serverTimeAt(1200) - 200) < 1e-6);

  // When the minimum latency drops, the offset eases toward it instead of
  // snapping on the next frame.
  clock.observe(200, 1100);
  clock.advance(16);
  const partial = clock.serverTimeAt(1116);
  assert.ok(partial > 116 && partial < 216);
  for (let i = 0; i < 240; i++) clock.advance(16);
  assert.ok(Math.abs(clock.serverTimeAt(1116) - (1116 - 900)) < 0.5);
});

test('predicted snake reconciles without a visible jump and glides to the server pose', () => {
  const stillCfg = { ...cfg, baseSpeed: 0, boostSpeed: 0 };
  const predicted = new PredictedSnake(stillCfg, 0, 0, 0, 30, 0, 'self');
  predicted.applyCorrection(60, 0);
  predicted.addVisualOffset(-60, 0);
  assert.ok(Math.abs(predicted.renderX) < 1e-9, 'render head stays put on snapshot');

  let prev = predicted.renderX;
  for (let i = 0; i < 30; i++) {
    predicted.update(1 / 240, 0, false, false);
    assert.ok(predicted.renderX >= prev - 1e-6, 'visual correction glides forward monotonically');
    prev = predicted.renderX;
  }
  assert.ok(predicted.renderX > 20, 'offset decays toward the authoritative pose');
  assert.ok(Math.abs(predicted.sampleBody()[0].x - predicted.renderX) < 1e-6);
});

function bodyPathLength(path: { x: number; y: number }[]): number {
  let d = 0;
  for (let i = 1; i < path.length; i++) d += Math.hypot(path[i].x - path[i - 1].x, path[i].y - path[i - 1].y);
  return d;
}

test('predicted snake grows its tail smoothly after a mass jump', () => {
  const predicted = new PredictedSnake(cfg, 0, 0, 0, 30, 0, 'self');
  for (let i = 0; i < 480; i++) predicted.update(1 / 240, 0, false, false);
  const before = bodyPathLength(predicted.sampleBody());

  predicted.mass = 300;
  predicted.update(1 / 240, 0, false, false);
  const afterOneStep = bodyPathLength(predicted.sampleBody());
  // The tail starts extending gently; it must not snap to the new target
  // length in one frame.
  assert.ok(afterOneStep > before, 'tail starts growing');
  assert.ok(afterOneStep - before < 8, `tail jumped by ${afterOneStep - before} in one step`);

  for (let i = 0; i < 120; i++) predicted.update(1 / 240, 0, false, false);
  const later = bodyPathLength(predicted.sampleBody());
  assert.ok(later > afterOneStep + 20, 'tail keeps growing over time');
  assert.ok(later < 1100, 'large growth is spread over time, not teleported');
  const body = predicted.sampleBody();
  for (const p of body) assert.ok(p.x <= predicted.renderX + 1e-6, 'body stays behind the head');
});

test('predicted tail pins to the oldest trail point instead of reversing', () => {
  const stillCfg = { ...cfg, baseSpeed: 0, boostSpeed: 0 };
  const predicted = new PredictedSnake(stillCfg, 0, 0, 0, 30, 0, 'self');
  const oldest = predicted.sampleBody()[predicted.sampleBody().length - 1];
  predicted.mass = 500;
  predicted.update(1 / 240, 0, false, false);
  const body = predicted.sampleBody();
  const tail = body[body.length - 1];
  assert.ok(Math.abs(tail.x - oldest.x) < 1e-6, 'tail stays pinned at the oldest known trail point');
  for (const p of body) assert.ok(p.x >= oldest.x - 1e-6, 'no body point extrapolates past trail history');
});

test('predicted turning has delay and inertia on reversals', () => {
  const p = new PredictedSnake(cfg, 0, 0, 0, 100, 0, 'self');
  p.update(1 / 60, 0.25, false, false);
  assert.ok(p.angle > 0 && p.angle < 0.015, `first delayed turn = ${p.angle}`);

  const q = new PredictedSnake(cfg, 0, 0, 0, 100, 0, 'self');
  for (let i = 0; i < 6; i++) q.update(1 / 60, Math.PI / 2, false, false);
  const before = q.angle;
  q.update(1 / 60, -Math.PI / 2, false, false);
  assert.ok(q.angle > before, 'reversal keeps momentum instead of flipping instantly');
});

test('predicted speed eases in on boost and out on release', () => {
  const predicted = new PredictedSnake(cfg, 0, 0, 0, 100, 0, 'self');
  const dt = 1 / 60;
  const x0 = predicted.x;
  predicted.update(dt, 0, true, false);
  const firstBoost = (predicted.x - x0) / dt;
  assert.ok(firstBoost > cfg.baseSpeed, 'boost starts accelerating immediately');
  assert.ok(firstBoost < cfg.boostSpeed * 0.9, `boost speed jumped to ${firstBoost}`);

  for (let i = 0; i < 90; i++) predicted.update(dt, 0, true, false);
  const beforeRelease = predicted.x;
  predicted.update(dt, 0, false, false);
  const firstRelease = (predicted.x - beforeRelease) / dt;
  assert.ok(firstRelease < cfg.boostSpeed, 'release starts slowing immediately');
  assert.ok(firstRelease > cfg.baseSpeed * 1.2, `release snapped to base speed ${firstRelease}`);

  for (let i = 0; i < 120; i++) predicted.update(dt, 0, false, false);
  const settled = predicted.x;
  predicted.update(dt, 0, false, false);
  assert.ok(Math.abs((predicted.x - settled) / dt - cfg.baseSpeed) < 1, 'settles back to base speed');
});

test('predicted reverse swaps head and tail and flips the body path', () => {
  const predicted = new PredictedSnake(cfg, 0, 0, 0, 100, 0, 'self');
  for (let i = 0; i < 120; i++) predicted.update(1 / 60, 0.5, false, false);
  const before = predicted.sampleBody();
  const oldHead = { x: predicted.x, y: predicted.y };
  const oldTail = before[before.length - 1];
  const newAngle = predicted.angle + Math.PI;
  predicted.reverse(oldTail.x, oldTail.y, newAngle);
  assert.ok(Math.abs(predicted.x - oldTail.x) < 1e-6);
  assert.ok(Math.abs(predicted.y - oldTail.y) < 1e-6);
  assert.equal(predicted.angle, newAngle);
  const after = predicted.sampleBody();
  assert.ok(Math.hypot(after[0].x - oldTail.x, after[0].y - oldTail.y) < 1e-6);
  assert.ok(Math.hypot(after[after.length - 1].x - oldHead.x, after[after.length - 1].y - oldHead.y) < 2);
});

test('boost mass drain does not teleport the body when segments drop', () => {
  const predicted = new PredictedSnake(cfg, 0, 0, 0, 300, 0, 'self');
  let nextSnap = 100;
  let prev: { x: number; y: number }[] | null = null;
  let maxJump = 0;
  for (let step = 0; step < 360; step++) {
    const ms = ((step + 1) * 1000) / 240;
    if (ms >= nextSnap) {
      predicted.mass -= 0.8; // boost drain at 8 mass/s, 10 Hz snapshots
      nextSnap += 100;
    }
    predicted.update(1 / 240, predicted.angle + 0.6, true, false);
    const body = predicted.sampleBody();
    if (prev) {
      const n = Math.min(body.length, prev.length);
      for (let i = 0; i < n; i++) {
        const d = Math.hypot(body[i].x - prev[i].x, body[i].y - prev[i].y);
        if (d > maxJump) maxJump = d;
      }
    }
    prev = body;
  }
  // Head moves 1.33 units per fixed step; a segment-count change must not
  // shift the sampled spine by a whole segment spacing (~15 units).
  assert.ok(maxJump < 5, `body point jumped ${maxJump.toFixed(2)} units in one step`);
});
