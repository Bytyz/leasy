// Reconciliation of the locally predicted snake: the tick predictor steps
// exactly like the server and replays unacknowledged ticks; a correction
// bends only the newest part of the body and is invisible when applied.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PredictedSnake, correctionWeight, type PredictionConfig } from '../src/game/predicted.ts';
import { readFileSync } from 'node:fs';
import {
  interpolateTicks,
  stepTick,
  TICK_HISTORY,
  TickPredictor,
  type TickEnv,
  type TickMotionConfig,
  type TickState,
} from '../src/game/tick-predictor.ts';

const cfg: PredictionConfig = {
  baseSpeed: 180,
  boostSpeed: 320,
  turnRate: 4.16,
  minBoostMass: 20,
  boostDrain: 0.05,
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

interface MotionFixture {
  tickRate: number;
  baseSpeed: number;
  boostSpeed: number;
  turnRate: number;
  minBoostMass: number;
  boostDrain: number;
  start: TickState;
  ticks: { steer: number; boost?: boolean; slowed?: boolean; speedFactor: number; after: TickState }[];
}

const fixtures = JSON.parse(
  readFileSync(new URL('../../protocol/fixtures/constants.json', import.meta.url), 'utf8'),
) as { playerMotion: MotionFixture; playerMotionDrain: MotionFixture };
const motion = fixtures.playerMotion;
const motionCfg: TickMotionConfig = {
  baseSpeed: motion.baseSpeed,
  boostSpeed: motion.boostSpeed,
  turnRate: motion.turnRate,
  minBoostMass: motion.minBoostMass,
  boostDrain: motion.boostDrain,
};
const DT = 1 / motion.tickRate;

for (const name of ['playerMotion', 'playerMotionDrain'] as const) {
  test(`tick step reproduces the server moveSnake exactly (${name})`, () => {
    let s: TickState = { ...fixtures[name].start };
    for (const [i, t] of fixtures[name].ticks.entries()) {
      s = stepTick(s, t.steer, !!t.boost, !!t.slowed, t.speedFactor, motionCfg, DT, { ...s });
      for (const k of ['x', 'y', 'angle', 'turnVel', 'speed', 'mass'] as const) {
        assert.ok(Math.abs(s[k] - t.after[k]) < 1e-9, `tick ${i} ${k}: ${s[k]} vs ${t.after[k]}`);
      }
    }
  });
}

const env: TickEnv = { slowed: () => false, speedFactor: () => 1 };
const tol = { position: 0.44, angle: 1e-3, turnVel: 0.02, speed: 0.5 };

/** Steers a zigzag with boost bursts: input of tick t. */
function inputAt(t: number): { steer: number; boost: boolean } {
  return { steer: Math.floor(t / 7) % 2 === 0 ? 0.4 : 2.6, boost: t % 23 < 9 };
}

test('replaying from the server state of a tagged-input server matches exactly', () => {
  const start: TickState = { x: 0, y: 0, angle: 0, turnVel: 0, speed: motion.baseSpeed, mass: 100 };
  const client = new TickPredictor(motionCfg, DT);
  client.reset(100, start);
  // The server applies each input on the tick it was tagged with.
  let server: TickState = { ...start };
  const serverAt = new Map<number, TickState>();
  for (let t = 101; t <= 160; t++) {
    const input = inputAt(t);
    client.commit(input.steer, input.boost, env);
    server = stepTick(server, input.steer, input.boost, false, 1, motionCfg, DT, { ...server });
    serverAt.set(t, server);
  }
  // Snapshots of older ticks reconcile without any correction.
  for (const at of [150, 155, 160]) {
    assert.equal(client.reconcile(at, serverAt.get(at)!, env, tol), 'ok');
  }
  // A server-side push (e.g. a collision) at tick 150 is replayed forward.
  const pushed = { ...serverAt.get(150)!, x: serverAt.get(150)!.x + 6 };
  assert.equal(client.reconcile(150, pushed, env, tol), 'corrected');
  let expect: TickState = { ...pushed };
  for (let t = 151; t <= 160; t++) {
    const input = inputAt(t);
    expect = stepTick(expect, input.steer, input.boost, false, 1, motionCfg, DT, { ...expect });
  }
  const own = client.state;
  assert.ok(Math.hypot(own.x - expect.x, own.y - expect.y) < 1e-9);
  assert.ok(Math.abs(own.angle - expect.angle) < 1e-12);
  // The history was rewritten: the same snapshot again needs no correction.
  assert.equal(client.reconcile(150, pushed, env, tol), 'ok');
});

test('replay honours ticks with a slow deadline and frozen ticks', () => {
  const start: TickState = { x: 0, y: 0, angle: 1, turnVel: 0, speed: motion.baseSpeed, mass: 100 };
  const slowEnv: TickEnv = { slowed: (t) => t < 110, speedFactor: () => 1 };
  const client = new TickPredictor(motionCfg, DT);
  client.reset(100, start);
  for (let t = 101; t <= 120; t++) {
    if (t === 112 || t === 113) client.commitFrozen(1, false);
    else client.commit(1, false, env); // the slow is not known yet
  }
  let server: TickState = { ...start };
  for (let t = 101; t <= 105; t++) server = stepTick(server, 1, false, true, 1, motionCfg, DT, { ...server });
  assert.equal(client.reconcile(105, server, slowEnv, tol), 'corrected');
  let expect = { ...server };
  for (let t = 106; t <= 120; t++) {
    if (t === 112 || t === 113) continue;
    expect = stepTick(expect, 1, false, t < 110, 1, motionCfg, DT, { ...expect });
  }
  assert.ok(Math.hypot(client.state.x - expect.x, client.state.y - expect.y) < 1e-9);
});

test('reconcile asks for a reset outside the tick history', () => {
  const client = new TickPredictor(motionCfg, DT);
  const s: TickState = { x: 0, y: 0, angle: 0, turnVel: 0, speed: 180, mass: 100 };
  assert.equal(client.reconcile(5, s, env, tol), 'reset');
  client.reset(10, s);
  for (let t = 0; t < TICK_HISTORY + 5; t++) client.commit(0, false, env);
  assert.equal(client.reconcile(client.tick + 1, s, env, tol), 'reset');
  assert.equal(client.reconcile(client.tick - TICK_HISTORY, s, env, tol), 'reset');
  assert.notEqual(client.reconcile(client.tick - TICK_HISTORY + 1, s, env, tol), 'reset');
});

test('tick interpolation passes through both tick states', () => {
  const a: TickState = { x: 0, y: 0, angle: 0, turnVel: 0, speed: 300, mass: 100 };
  const b = stepTick(a, 2, true, false, 1, motionCfg, DT, { ...a });
  const out = { x: 0, y: 0, angle: 0 };
  interpolateTicks(a, b, 0, DT, out);
  assert.deepEqual([out.x, out.y, out.angle], [a.x, a.y, a.angle]);
  interpolateTicks(a, b, 1, DT, out);
  assert.ok(Math.abs(out.x - b.x) < 1e-12 && Math.abs(out.y - b.y) < 1e-12 && Math.abs(out.angle - b.angle) < 1e-12);
  interpolateTicks(a, b, 0.5, DT, out);
  assert.ok(out.x > a.x && out.x < b.x);
});

test('boost running out of mass is predicted without a correction', () => {
  // The server state arrives several ticks late, as in the game.
  const lead = 6;
  const states: TickState[] = [
    { x: 0, y: 0, angle: 0, turnVel: 0, speed: motion.baseSpeed, mass: motion.minBoostMass + 1 },
  ];
  const client = new TickPredictor(motionCfg, DT);
  client.reset(0, states[0]);
  for (let t = 1; t <= 90; t++) {
    const prev = states[t - 1];
    states.push(stepTick(prev, 0.5, true, false, 1, motionCfg, DT, { ...prev }));
    client.commit(0.5, true, env);
    if (t % 3 === 0 && t > lead) assert.equal(client.reconcile(t - lead, states[t - lead], env, tol), 'ok', `tick ${t}`);
  }
  assert.equal(client.state.mass, motion.minBoostMass);
  assert.ok(client.state.speed < motion.baseSpeed + 1, 'back to base speed');
});

test('food eaten on the server extends the predicted boost', () => {
  const start: TickState = { x: 0, y: 0, angle: 0, turnVel: 0, speed: motion.baseSpeed, mass: motion.minBoostMass };
  const client = new TickPredictor(motionCfg, DT);
  client.reset(0, start);
  // Not boosting yet, so only the mass differs: no correction is needed, but
  // the next ticks must know about it.
  client.commit(0, false, env);
  client.commit(0, false, env);
  const fed = { ...stepTick(start, 0, false, false, 1, motionCfg, DT, { ...start }), mass: motion.minBoostMass + 5 };
  assert.equal(client.reconcile(1, fed, env, tol), 'ok');
  const before = client.state.speed;
  assert.ok(client.commit(0, true, env).speed > before, 'boost starts right away');
});
