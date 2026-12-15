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
