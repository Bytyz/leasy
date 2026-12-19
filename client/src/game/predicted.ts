import type { Point, Welcome } from '../net/protocol';

// Must match maxBodyRadius in server/internal/game/collisions.go: the server
// caps the collision/orb hit radius at 80 world units, so the rendered head
// circle is capped too and bonuses are collected exactly on its circumference.
export const MAX_SNAKE_RADIUS = 80;

export function snakeRadius(radiusBase: number, radiusScale: number, mass: number): number {
  return Math.min(
    MAX_SNAKE_RADIUS,
    radiusBase + radiusScale * Math.sqrt(Math.max(0, mass)),
  );
}

export interface PredictionConfig {
  baseSpeed: number;
  boostSpeed: number;
  turnRate: number;
  minBoostMass: number;
  radiusBase: number;
  radiusScale: number;
  spacingFactor: number;
  baseSegments: number;
  segmentsPerMass: number;
  maxSegments: number;
}

export function predictionConfig(welcome: Welcome): PredictionConfig {
  return {
    baseSpeed: welcome.baseSpeed,
    boostSpeed: welcome.boostSpeed,
    turnRate: welcome.turnRate,
    minBoostMass: welcome.minBoostMass,
    radiusBase: welcome.radiusBase,
    radiusScale: welcome.radiusScale,
    spacingFactor: welcome.spacingFactor,
    baseSegments: welcome.baseSegments,
    segmentsPerMass: welcome.segmentsPerMass,
    maxSegments: welcome.maxSegments,
  };
}

function angleDelta(from: number, to: number): number {
  let d = ((to - from + Math.PI) % (Math.PI * 2)) - Math.PI;
  if (d < -Math.PI) d += Math.PI * 2;
  return d;
}

// Human steering inertia: turn rate ramps up in ~0.1s and reverses through
// zero. Must match turnTowardPlayer in server/internal/game/util.go.
const TURN_RESPONSE = 10;
const TURN_MAX_ACCEL = 42;

// Keep the trail decimated independently of the fixed simulation step, so a
// high tick rate does not multiply trail memory/scan cost.
const MIN_TRAIL_STEP = 1.2;
const OFFSET_DECAY_RATE = 14;
// Tail length smoothing: keep in sync with server/internal/game/util.go
// (tailGrowRate / tailShrinkRate / tailGrowMaxSpeed).
const TAIL_GROW_RATE = 8;
const TAIL_SHRINK_RATE = 12;
const TAIL_GROW_MAX_SPEED = 600;
// Speed inertia: must match speedResponseRate in server/internal/game/snake.go.
export const SPEED_RESPONSE_RATE = 6;

function smoothBodyLength(current: number, target: number, dt: number): number {
  if (current <= 0) return target;
  const diff = target - current;
  if (diff > 0) {
    let step = diff * (1 - Math.exp(-dt * TAIL_GROW_RATE));
    const maxStep = TAIL_GROW_MAX_SPEED * dt;
    if (step > maxStep) step = maxStep;
    if (step > diff) step = diff;
    return current + step;
  }
  if (diff < 0) {
    let step = -diff * (1 - Math.exp(-dt * TAIL_SHRINK_RATE));
    const maxStep = TAIL_GROW_MAX_SPEED * dt;
    if (step > maxStep) step = maxStep;
    if (step > -diff) step = -diff;
    return current - step;
  }
  return current;
}

export class PredictedSnake {
  x = 0;
  y = 0;
  angle = 0;
  mass = 20;
  skin = 0;
  name = '';
  speed = 0;

  private cfg: PredictionConfig;
  private turnVel = 0;
  private trail: Point[] = [];
  private trailLen = 0;
  private bodyLen = 0;
  // Render-only reconciliation offset: snapshots reconcile the simulation
  // (x/y + trail) exactly, while this offset decays to zero so the visible
  // snake glides to the corrected pose instead of jumping.
  private offX = 0;
  private offY = 0;

  constructor(cfg: PredictionConfig, x: number, y: number, angle: number, mass: number, skin: number, name: string) {
    this.cfg = cfg;
    this.reset(x, y, angle, mass, skin, name);
  }

  reset(x: number, y: number, angle: number, mass: number, skin: number, name: string): void {
    this.x = x;
    this.y = y;
    this.angle = angle;
    this.mass = mass;
    this.skin = skin;
    this.name = name;
    this.speed = this.cfg.baseSpeed;
    this.turnVel = 0;
    this.offX = 0;
    this.offY = 0;
    this.trail = [];
    const spacing = this.spacing();
    const segments = this.targetSegments();
    const dirX = Math.cos(angle);
    const dirY = Math.sin(angle);
    // Oldest (tail) to newest (head).
    for (let i = segments - 1; i >= 0; i--) {
      this.trail.push({ x: x - dirX * spacing * i, y: y - dirY * spacing * i });
    }
    this.bodyLen = segments > 1 ? spacing * (segments - 1) : 0;
    this.trailLen = this.bodyLen;
  }

  get radius(): number {
    // Use the actual current mass for the drawn head/body thickness so the
    // visible contour matches the server's collision radius immediately after
    // eating. visualMass below only smooths tail-length growth.
    return snakeRadius(this.cfg.radiusBase, this.cfg.radiusScale, this.mass);
  }

  /** Head position including the decaying reconciliation offset. */
  get renderX(): number {
    return this.x + this.offX;
  }

  get renderY(): number {
    return this.y + this.offY;
  }

  spacing(): number {
    return Math.max(4, this.radius * this.cfg.spacingFactor);
  }

  targetSegments(): number {
    const n = this.cfg.baseSegments + this.mass * this.cfg.segmentsPerMass;
    return Math.max(8, Math.min(this.cfg.maxSegments, Math.floor(n)));
  }

  private targetBodyLength(): number {
    const n = this.targetSegments();
    return n > 1 ? this.spacing() * (n - 1) : 0;
  }

  /** One fixed simulation step. */
  update(dt: number, targetAngle: number, wantBoost: boolean, slowed = false, speedFactor = 1): void {
    const targetLen = this.targetBodyLength();
    this.bodyLen = smoothBodyLength(this.bodyLen, targetLen, dt);
    const diff = angleDelta(this.angle, targetAngle);
    const desired = Math.max(-this.cfg.turnRate, Math.min(this.cfg.turnRate, diff * TURN_RESPONSE));
    const maxDV = TURN_MAX_ACCEL * dt;
    const dv = Math.max(-maxDV, Math.min(maxDV, desired - this.turnVel));
    this.turnVel += dv;
    this.angle += this.turnVel * dt;
    const boosting = wantBoost && this.mass > this.cfg.minBoostMass;
    // RMB slow: movement (base or boost) is halved for 1 second on the server.
    let targetSpeed = boosting ? this.cfg.boostSpeed : this.cfg.baseSpeed;
    if (speedFactor !== 1) targetSpeed += (speedFactor - 1) * this.cfg.baseSpeed;
    if (slowed) targetSpeed *= 0.5;
    if (this.speed <= 0) this.speed = this.cfg.baseSpeed;
    this.speed += (targetSpeed - this.speed) * (1 - Math.exp(-dt * SPEED_RESPONSE_RATE));
    this.x += Math.cos(this.angle) * this.speed * dt;
    this.y += Math.sin(this.angle) * this.speed * dt;

    const last = this.trail[this.trail.length - 1];
    const stepDist = last ? Math.hypot(this.x - last.x, this.y - last.y) : 0;
    if (!last || stepDist >= MIN_TRAIL_STEP) {
      this.trail.push({ x: this.x, y: this.y });
      if (last) this.trailLen += stepDist;
      const maxKeep = Math.max(this.bodyLen, targetLen) * 1.25 + 100;
      if (this.trailLen > maxKeep + 16 && this.trail.length > 2) {
        let remove = 0;
        let removedLen = 0;
        while (this.trailLen - removedLen > maxKeep && remove < this.trail.length - 2) {
          const a = this.trail[remove];
          const b = this.trail[remove + 1];
          removedLen += Math.hypot(b.x - a.x, b.y - a.y);
          remove++;
        }
        if (remove > 0) {
          this.trail.splice(0, remove);
          this.trailLen -= removedLen;
        }
      }
    }

    if (this.offX !== 0 || this.offY !== 0) {
      const decay = Math.exp(-dt * OFFSET_DECAY_RATE);
      this.offX *= decay;
      this.offY *= decay;
      if (Math.abs(this.offX) + Math.abs(this.offY) < 0.01) {
        this.offX = 0;
        this.offY = 0;
      }
    }
  }

  /** Reverses the predicted body: old tail becomes the new head. */
  reverse(x: number, y: number, angle: number): void {
    const oldTrail = this.trail;
    const oldX = this.x;
    const oldY = this.y;
    const newTrail: Point[] = [{ x: oldX, y: oldY }];
    let acc = 0;
    let px = oldX;
    let py = oldY;
    for (let i = oldTrail.length - 1; i >= 0 && acc < this.bodyLen; i--) {
      const q = oldTrail[i];
      const dx = q.x - px;
      const dy = q.y - py;
      const d = Math.hypot(dx, dy);
      if (d < 1e-6) continue;
      if (acc + d >= this.bodyLen) {
        const t = (this.bodyLen - acc) / d;
        newTrail.push({ x: px + dx * t, y: py + dy * t });
        acc = this.bodyLen;
        break;
      }
      newTrail.push({ x: q.x, y: q.y });
      acc += d;
      px = q.x;
      py = q.y;
    }
    if (newTrail.length === 1) newTrail.push({ x, y });
    else newTrail[newTrail.length - 1] = { x, y };
    let trailLen = 0;
    for (let i = 1; i < newTrail.length; i++) {
      trailLen += Math.hypot(newTrail[i].x - newTrail[i - 1].x, newTrail[i].y - newTrail[i - 1].y);
    }
    this.trail = newTrail;
    this.trailLen = trailLen;
    this.x = x;
    this.y = y;
    this.angle = angle;
    this.speed = this.cfg.baseSpeed;
    this.turnVel = 0;
    this.offX = 0;
    this.offY = 0;
  }

  /** Shifts the whole simulated snake (authoritative reconciliation snap). */
  applyCorrection(dx: number, dy: number): void {
    this.x += dx;
    this.y += dy;
    for (const p of this.trail) {
      p.x += dx;
      p.y += dy;
    }
  }

  /** Adds render-only correction that glides back to zero over ~0.1-0.2 s. */
  addVisualOffset(dx: number, dy: number): void {
    let ox = this.offX + dx;
    let oy = this.offY + dy;
    const len = Math.hypot(ox, oy);
    const maxOffset = 180;
    if (len > maxOffset) {
      ox *= maxOffset / len;
      oy *= maxOffset / len;
    }
    this.offX = ox;
    this.offY = oy;
  }

  /** Returns the body path from head to tail, sampled at body spacing. */
  sampleBody(): Point[] {
    const spacing = this.spacing();
    const ox = this.offX;
    const oy = this.offY;
    const out: Point[] = [{ x: this.x + ox, y: this.y + oy }];
    if (this.trail.length === 0) return out;

    // Interior spine points stay anchored at fixed arc-length multiples from
    // the head; only the final tail point follows the smoothed body length.
    // This keeps the whole sampled polygon from sliding when mass changes.
    const maxInterior = Math.max(1, this.cfg.maxSegments - 2);
    let kInterior = Math.floor(this.bodyLen / spacing);
    if (kInterior < 1) kInterior = 1;
    if (kInterior > maxInterior) kInterior = maxInterior;
    const tailGap = this.bodyLen - kInterior * spacing;
    const hasTail = tailGap > 1e-6;
    const count = kInterior + 1 + (hasTail ? 1 : 0);
    const tailIndex = hasTail ? count - 1 : -1;

    let prev = { x: this.x, y: this.y };
    let travelled = 0;
    for (let i = this.trail.length - 1; i >= 0 && out.length < count; i--) {
      const p = this.trail[i];
      const segLen = Math.hypot(p.x - prev.x, p.y - prev.y);
      if (segLen < 1e-6) {
        prev = p;
        continue;
      }
      while (out.length < count) {
        const idx = out.length;
        const target = idx === tailIndex ? this.bodyLen : idx * spacing;
        if (travelled + segLen < target) break;
        const t = (target - travelled) / segLen;
        out.push({
          x: prev.x + (p.x - prev.x) * t + ox,
          y: prev.y + (p.y - prev.y) * t + oy,
        });
      }
      travelled += segLen;
      prev = p;
    }
    if (out.length < count) {
      const tail = this.trail[0];
      const tx = tail.x + ox;
      const ty = tail.y + oy;
      const lastOut = out[out.length - 1];
      if (Math.hypot(tx - lastOut.x, ty - lastOut.y) > 1e-6) {
        out.push({ x: tx, y: ty });
      }
    }
    return out;
  }
}
