// Tick-exact prediction of the own snake's head (protocol v23).
//
// The client steps its snake with exactly the server's integrator
// (moveSnake + turnTowardPlayer in server/internal/game) at the server's tick
// length, one step per server tick, and tags every input with the tick at
// which it stepped it. The server queues the input and applies it on that
// same tick, so when a snapshot for tick T arrives the client can rebuild
// the server's state at its own latest tick P exactly: start from the
// snapshot's state and replay its recorded inputs for T+1..P. The difference
// to the client's own state is then only what the client could not know
// (an input that arrived late, a collision, an orb effect), instead of
// timing noise that grows with every turn.
import { boostDrainPerSecond, SPEED_RESPONSE_RATE, TURN_MAX_ACCEL, TURN_RESPONSE } from '../net/constants.ts';

export interface TickState {
  x: number;
  y: number;
  angle: number;
  turnVel: number;
  speed: number;
  /** Boost drains it, and boost stops at minBoostMass; food is not predicted. */
  mass: number;
}

export interface TickMotionConfig {
  baseSpeed: number;
  boostSpeed: number;
  turnRate: number;
  minBoostMass: number;
  boostDrain: number;
}

/** What the server knows about the snake at a tick besides the input. */
export interface TickEnv {
  /** RMB slow active at tick. */
  slowed(tick: number): boolean;
  /** Speed bonus factor at tick (1, 1.2 or 0.8). */
  speedFactor(tick: number): number;
}

/** Ticks kept for replay: more than any round trip the client survives. */
export const TICK_HISTORY = 128;

const TWO_PI = Math.PI * 2;

/** Go's normalizeAngle: [0, 2π). */
function normalizeAngle(a: number): number {
  a %= TWO_PI;
  return a < 0 ? a + TWO_PI : a;
}

/** Go's angleDelta: shortest signed difference from a to b. */
export function angleDelta(a: number, b: number): number {
  let d = (b - a + Math.PI) % TWO_PI;
  if (d < 0) d += TWO_PI;
  return d - Math.PI;
}

function clamp(v: number, lo: number, hi: number): number {
  return v < lo ? lo : v > hi ? hi : v;
}

/**
 * One server tick of a human snake: the same operations in the same order as
 * moveSnake, so client and server agree to floating-point rounding. `boost`
 * is the requested boost: it only takes effect above the minimum boost mass.
 */
export function stepTick(
  s: TickState,
  steer: number,
  boost: boolean,
  slowed: boolean,
  speedFactor: number,
  cfg: TickMotionConfig,
  dt: number,
  out: TickState,
): TickState {
  const diff = angleDelta(s.angle, steer);
  const desired = clamp(diff * TURN_RESPONSE, -cfg.turnRate, cfg.turnRate);
  const maxDV = TURN_MAX_ACCEL * dt;
  const turnVel = s.turnVel + clamp(desired - s.turnVel, -maxDV, maxDV);
  const angle = normalizeAngle(s.angle + turnVel * dt);
  const boosting = boost && s.mass > cfg.minBoostMass;
  let mass = s.mass;
  if (boosting) {
    mass = Math.max(cfg.minBoostMass, mass - boostDrainPerSecond(mass, cfg.minBoostMass, cfg.boostDrain) * dt);
  }
  let targetSpeed = boosting ? cfg.boostSpeed : cfg.baseSpeed;
  if (speedFactor !== 1) targetSpeed += (speedFactor - 1) * cfg.baseSpeed;
  if (slowed) targetSpeed *= 0.5;
  let speed = s.speed <= 0 ? cfg.baseSpeed : s.speed;
  speed += (targetSpeed - speed) * (1 - Math.exp(-dt * SPEED_RESPONSE_RATE));
  out.x = s.x + Math.cos(angle) * speed * dt;
  out.y = s.y + Math.sin(angle) * speed * dt;
  out.angle = angle;
  out.turnVel = turnVel;
  out.speed = speed;
  out.mass = mass;
  return out;
}

export function copyState(from: TickState, to: TickState): TickState {
  to.x = from.x;
  to.y = from.y;
  to.angle = from.angle;
  to.turnVel = from.turnVel;
  to.speed = from.speed;
  to.mass = from.mass;
  return to;
}

function emptyState(): TickState {
  return { x: 0, y: 0, angle: 0, turnVel: 0, speed: 0, mass: 0 };
}

/**
 * Result of reconciling with an authoritative state: 'stale' is a snapshot
 * from before the history was last restarted (nothing to compare with).
 */
export type ReconcileResult = 'ok' | 'corrected' | 'reset' | 'stale';

/** Thresholds below which a replayed state is treated as equal. */
export interface ReconcileTolerance {
  position: number;
  angle: number;
  turnVel: number;
  speed: number;
}

export class TickPredictor {
  /** Latest committed tick; its state is the snake after that tick. */
  tick = -1;
  // Tick the history was last restarted at: older states are not valid.
  private first = -1;
  private readonly states: TickState[] = [];
  private readonly steer = new Float64Array(TICK_HISTORY);
  private readonly boost = new Uint8Array(TICK_HISTORY);
  // Ticks whose motion is frozen (orb reverse): the state is held as is.
  private readonly frozen = new Uint8Array(TICK_HISTORY);
  private readonly scratch = emptyState();
  private readonly replay = emptyState();
  private readonly replayBase = emptyState();

  private readonly cfg: TickMotionConfig;
  private readonly dt: number;

  constructor(cfg: TickMotionConfig, dt: number) {
    this.cfg = cfg;
    this.dt = dt;
    for (let i = 0; i < TICK_HISTORY; i++) this.states.push(emptyState());
  }

  get ready(): boolean {
    return this.tick >= 0;
  }

  /** State after the latest committed tick. */
  get state(): TickState {
    return this.states[this.slot(this.tick)];
  }

  clear(): void {
    this.tick = -1;
  }

  /** Starts over from a known state at tick. */
  reset(tick: number, state: TickState): void {
    this.tick = tick;
    this.first = tick;
    const i = this.slot(tick);
    copyState(state, this.states[i]);
    this.frozen[i] = 0;
  }

  /** Steps the next tick with the given input and records it for replay. */
  commit(steer: number, boost: boolean, env: TickEnv): TickState {
    const prev = this.states[this.slot(this.tick)];
    const next = this.tick + 1;
    const i = this.slot(next);
    this.steer[i] = steer;
    this.boost[i] = boost ? 1 : 0;
    this.frozen[i] = 0;
    stepTick(prev, steer, boost, env.slowed(next), env.speedFactor(next), this.cfg, this.dt, this.scratch);
    copyState(this.scratch, this.states[i]);
    this.tick = next;
    return this.states[i];
  }

  /** Commits a tick in which the snake does not move (orb reverse freeze). */
  commitFrozen(steer: number, boost: boolean): void {
    const prev = this.states[this.slot(this.tick)];
    const next = this.tick + 1;
    const i = this.slot(next);
    this.steer[i] = steer;
    this.boost[i] = boost ? 1 : 0;
    this.frozen[i] = 1;
    copyState(prev, this.states[i]);
    this.tick = next;
  }

  /** The state one tick ahead with the given input, without committing. */
  preview(steer: number, boost: boolean, env: TickEnv, out: TickState): TickState {
    const next = this.tick + 1;
    return stepTick(this.state, steer, boost, env.slowed(next), env.speedFactor(next), this.cfg, this.dt, out);
  }

  /**
   * Reconciles with the server's state after tick `at`. Replays the recorded
   * inputs of the later ticks from it; if the result differs from the
   * committed state beyond `tol`, the replayed states replace the recorded
   * ones ('corrected'). 'reset' means the tick is outside the history (the
   * caller restarts from the server state).
   *
   * Components of the server state that agree with the recorded state at
   * `at` within the wire precision (`tol`) are taken from the recorded state:
   * the snapshot's values are rounded, and rebasing on them would make the
   * next snapshot's rounding error add to this one's. The mass always comes
   * from the server: it includes food the client did not predict.
   */
  reconcile(at: number, server: TickState, env: TickEnv, tol: ReconcileTolerance): ReconcileResult {
    if (!this.ready || at > this.tick || at <= this.tick - TICK_HISTORY) return 'reset';
    if (at < this.first) return 'stale';
    const base = this.replayBase;
    copyState(server, base);
    const then = this.states[this.slot(at)];
    if (Math.hypot(server.x - then.x, server.y - then.y) <= tol.position) {
      base.x = then.x;
      base.y = then.y;
    }
    if (Math.abs(angleDelta(then.angle, server.angle)) <= tol.angle) base.angle = then.angle;
    if (Math.abs(server.turnVel - then.turnVel) <= tol.turnVel) base.turnVel = then.turnVel;
    if (Math.abs(server.speed - then.speed) <= tol.speed) base.speed = then.speed;
    const r = copyState(base, this.replay);
    for (let t = at + 1; t <= this.tick; t++) {
      const i = this.slot(t);
      if (this.frozen[i]) continue;
      stepTick(r, this.steer[i], this.boost[i] === 1, env.slowed(t), env.speedFactor(t), this.cfg, this.dt, r);
    }
    const own = this.state;
    if (
      Math.hypot(r.x - own.x, r.y - own.y) <= tol.position &&
      Math.abs(angleDelta(own.angle, r.angle)) <= tol.angle &&
      Math.abs(r.turnVel - own.turnVel) <= tol.turnVel &&
      Math.abs(r.speed - own.speed) <= tol.speed
    ) {
      own.mass = r.mass;
      return 'ok';
    }
    // Rewrite the history from the server's state so later snapshots replay
    // from consistent states too.
    copyState(base, this.states[this.slot(at)]);
    for (let t = at + 1; t <= this.tick; t++) {
      const i = this.slot(t);
      const prev = this.states[this.slot(t - 1)];
      if (this.frozen[i]) {
        copyState(prev, this.states[i]);
        continue;
      }
      stepTick(prev, this.steer[i], this.boost[i] === 1, env.slowed(t), env.speedFactor(t), this.cfg, this.dt, this.scratch);
      copyState(this.scratch, this.states[i]);
    }
    return 'corrected';
  }

  private slot(tick: number): number {
    return ((tick % TICK_HISTORY) + TICK_HISTORY) % TICK_HISTORY;
  }
}

/**
 * Smooth head pose between two consecutive tick states: a cubic Hermite
 * curve whose end tangents are each state's heading times the distance it
 * travels per tick, so consecutive segments join without a kink.
 */
export function interpolateTicks(
  a: TickState,
  b: TickState,
  f: number,
  dt: number,
  out: { x: number; y: number; angle: number },
): void {
  const f2 = f * f;
  const f3 = f2 * f;
  const h00 = 2 * f3 - 3 * f2 + 1;
  const h10 = f3 - 2 * f2 + f;
  const h01 = -2 * f3 + 3 * f2;
  const h11 = f3 - f2;
  const ma = a.speed * dt;
  const mb = b.speed * dt;
  out.x = h00 * a.x + h10 * ma * Math.cos(a.angle) + h01 * b.x + h11 * mb * Math.cos(b.angle);
  out.y = h00 * a.y + h10 * ma * Math.sin(a.angle) + h01 * b.y + h11 * mb * Math.sin(b.angle);
  out.angle = a.angle + angleDelta(a.angle, b.angle) * f;
}
