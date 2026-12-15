import { test } from 'node:test';
import assert from 'node:assert/strict';
import { SnapshotClock, RemoteSnake } from '../src/game/remote.ts';
import { PredictedSnake, type PredictionConfig } from '../src/game/predicted.ts';
import type { SnakeState } from '../src/net/protocol.ts';

const cfg: PredictionConfig = {
  baseSpeed: 180,
  boostSpeed: 320,
  turnRate: 6.5,
  minBoostMass: 20,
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
    skin: 0,
    mass: 30,
    head: { x, y: 0 },
    angle: 0,
    name: 'test',
    points: [
      { x: x - 10, y: 0 },
      { x: x - 20, y: 0 },
    ],
  };
}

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
