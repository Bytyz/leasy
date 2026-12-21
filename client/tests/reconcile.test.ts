// Reconciliation of the locally predicted snake: a correction bends only the
// newest part of the body, is invisible at the moment it is applied, and the
// head history keeps the heading for angle corrections.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PredictedSnake, correctionWeight, type PredictionConfig } from '../src/game/predicted.ts';
import { HeadHistory } from '../src/game/head-history.ts';

const cfg: PredictionConfig = {
  baseSpeed: 180,
  boostSpeed: 320,
  turnRate: 4.16,
  minBoostMass: 20,
  radiusBase: 7,
  radiusScale: 1.05,
  spacingFactor: 0.6,
  baseSegments: 14,
  segmentsPerMass: 0.275,
  maxSegments: 400,
};

function movedSnake(): PredictedSnake {
  const snake = new PredictedSnake(cfg, 0, 0, 0, 300, 0, 'me');
  for (let i = 0; i < 240 * 3; i++) snake.update(1 / 240, 0, false);
  return snake;
}

function copy(points: { x: number; y: number }[]): { x: number; y: number }[] {
  return points.map((p) => ({ x: p.x, y: p.y }));
}

test('correction weight falls smoothly from the head to zero', () => {
  assert.equal(correctionWeight(0, 150), 1);
  assert.equal(correctionWeight(150, 150), 0);
  assert.equal(correctionWeight(400, 150), 0);
  assert.ok(Math.abs(correctionWeight(75, 150) - 0.5) < 1e-12);
  let prev = 1;
  for (let s = 0; s <= 150; s += 5) {
    const w = correctionWeight(s, 150);
    assert.ok(w <= prev + 1e-12, 'weight must not increase along the body');
    prev = w;
  }
});

test('a correction moves the head fully and leaves the older body in place', () => {
  const snake = movedSnake();
  const before = copy(snake.sampleBody());
  const blend = snake.correctionBlendLength();
  snake.applyCorrection(0, 10);
  const after = snake.sampleBody();
  assert.equal(after.length, before.length);
  assert.ok(Math.abs(after[0].y - before[0].y - 10) < 1e-9, 'head takes the full correction');
  let behindBlend = 0;
  for (let i = 1; i < after.length; i++) {
    const s = Math.abs(before[0].x - before[i].x); // straight body along x
    const shift = after[i].y - before[i].y;
    assert.ok(shift >= -1e-9 && shift <= 10 + 1e-9, `point ${i} shifted by ${shift}`);
    if (s > blend + 2) {
      behindBlend++;
      assert.ok(Math.abs(shift) < 1e-9, `point ${i} at ${s} behind the head moved by ${shift}`);
    }
  }
  assert.ok(behindBlend > 10, 'the test body must extend past the blend length');
});

test('a correction with its visual offset leaves the drawn snake unchanged', () => {
  const snake = movedSnake();
  // Bend the path first so the trail is not a straight line.
  for (let i = 0; i < 120; i++) snake.update(1 / 240, 1.2, false);
  const before = copy(snake.sampleBody());
  const ds = snake.applyCorrection(6, -8);
  snake.addVisualOffset(-6, 8, ds);
  const after = snake.sampleBody();
  assert.equal(after.length, before.length);
  const blend = snake.correctionBlendLength();
  const spacing = Math.hypot(before[1].x - before[0].x, before[1].y - before[0].y);
  for (let i = 0; i < after.length; i++) {
    const d = Math.hypot(after[i].x - before[i].x, after[i].y - before[i].y);
    // Beyond the bent neck the drawn body must not move at all; inside it
    // the arc-length mapping is approximate on a curve (a fraction of the
    // 10-unit correction, gone with the decaying offset).
    const limit = i * spacing > blend + spacing ? 0.1 : 2.5;
    assert.ok(d < limit, `drawn point ${i} jumped by ${d}`);
  }
  assert.ok(Math.abs(snake.renderX - before[0].x) < 1e-9 && Math.abs(snake.renderY - before[0].y) < 1e-9);
});

test('head history interpolates and rotates the heading', () => {
  const h = new HeadHistory();
  h.reset(0, 0, 0, 0.2);
  h.record(100, 10, 0, 0.6);
  let s = h.sampleAt(50)!;
  assert.ok(Math.abs(s.x - 5) < 1e-12 && Math.abs(s.angle - 0.4) < 1e-12);
  h.rotate(0.1);
  h.offset(1, 2);
  s = h.sampleAt(100)!;
  assert.ok(Math.abs(s.angle - 0.7) < 1e-12 && s.x === 11 && s.y === 2);
});
