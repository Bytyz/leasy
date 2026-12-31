import type { Point, Welcome } from '../net/protocol';
import {
  SPEED_RESPONSE_RATE,
  TAIL_GROW_MAX_SPEED,
  TAIL_GROW_RATE,
  TAIL_SHRINK_RATE,
  TURN_MAX_ACCEL,
  TURN_RESPONSE,
  snakeRadius,
} from '../net/constants.ts';

export interface PredictionConfig {
  baseSpeed: number;
  boostSpeed: number;
  turnRate: number;
  minBoostMass: number;
  boostDrain: number;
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
    boostDrain: welcome.boostDrain,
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

// Human steering inertia (TURN_RESPONSE / TURN_MAX_ACCEL): turn rate ramps
// up in ~0.1s and reverses through zero, like turnTowardEased on the server.

// Keep the trail decimated independently of the fixed simulation step, so a
// high tick rate does not multiply trail memory/scan cost.
const MIN_TRAIL_STEP = 1.2;
const OFFSET_DECAY_RATE = 14;
// Reconciliation bends only the newest part of the body: the head takes the
// full correction and the trail a weight falling smoothly to zero over this
// arc length behind it (at least, or 6 head radii). The error comes from
// where the last turns happened (a few hundred ms of path); older body stays
// where it was laid, as it does on the server. Shifting the whole snake slid
// the entire body sideways on every correction and let the far body drift
// away from the server's by the sum of all corrections.
const CORRECTION_BLEND_MIN = 150;
const CORRECTION_BLEND_RADII = 6;

/** Weight of a correction at arc length `s` behind the head: 1 -> 0, C1-smooth. */
export function correctionWeight(s: number, blendLength: number): number {
  if (s <= 0) return 1;
  if (s >= blendLength) return 0;
  const u = s / blendLength;
  return 1 - u * u * (3 - 2 * u);
}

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
  // Render-only arc-length offset: a correction that bends the neck changes
  // the path length in front of the older body, and the body is sampled at
  // fixed arc lengths from the head, so without this the whole tail would
  // slide along its path at the moment of correction. Decays like offX/offY.
  private offS = 0;
  // Render-only heading offset, decaying like offX/offY.
  private offA = 0;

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
    this.offS = 0;
    this.offA = 0;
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

  /** Heading including the decaying reconciliation offset. */
  get renderAngle(): number {
    return this.angle + this.offA;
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
    this.advanceTrail(dt, targetLen);
  }

  /**
   * Moves the head to a pose computed elsewhere (the tick-exact predictor)
   * and lets the body follow, as update() does after its own physics.
   */
  followHead(x: number, y: number, angle: number, speed: number, dt: number): void {
    const targetLen = this.targetBodyLength();
    this.bodyLen = smoothBodyLength(this.bodyLen, targetLen, dt);
    this.x = x;
    this.y = y;
    this.angle = angle;
    this.speed = speed;
    this.advanceTrail(dt, targetLen);
  }

  private advanceTrail(dt: number, targetLen: number): void {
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

    if (this.offX !== 0 || this.offY !== 0 || this.offS !== 0 || this.offA !== 0) {
      const decay = Math.exp(-dt * OFFSET_DECAY_RATE);
      this.offX *= decay;
      this.offY *= decay;
      this.offS *= decay;
      this.offA *= decay;
      if (Math.abs(this.offX) + Math.abs(this.offY) + Math.abs(this.offS) < 0.01 && Math.abs(this.offA) < 1e-4) {
        this.offX = 0;
        this.offY = 0;
        this.offS = 0;
        this.offA = 0;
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
    this.offS = 0;
    this.offA = 0;
  }

  /** Arc length behind the head over which a correction fades out. */
  correctionBlendLength(): number {
    return Math.max(CORRECTION_BLEND_MIN, this.radius * CORRECTION_BLEND_RADII);
  }

  /**
   * Authoritative reconciliation snap: moves the head by (dx, dy) and bends
   * the newest part of the trail toward it (see correctionWeight). Returns
   * how much longer the path from the head through the bent part became;
   * pass it to addVisualOffset so the older body does not visibly slide.
   */
  applyCorrection(dx: number, dy: number): number {
    const blend = this.correctionBlendLength();
    // Walk from the head back along the trail using the pre-correction
    // positions, tracking how the moved segments change the trail length.
    let prevOldX = this.x;
    let prevOldY = this.y;
    let prevNewX = this.x + dx;
    let prevNewY = this.y + dy;
    let s = 0;
    let lenDelta = 0;
    let arcDelta = 0;
    for (let i = this.trail.length - 1; i >= 0; i--) {
      const p = this.trail[i];
      const oldX = p.x;
      const oldY = p.y;
      const seg = Math.hypot(oldX - prevOldX, oldY - prevOldY);
      s += seg;
      const w = correctionWeight(s, blend);
      if (w > 0) {
        p.x += dx * w;
        p.y += dy * w;
      }
      const segDelta = Math.hypot(p.x - prevNewX, p.y - prevNewY) - seg;
      arcDelta += segDelta;
      // The head itself is not part of trailLen: only trail-to-trail
      // segments (i < length - 1 links p to its newer neighbour) count.
      if (i < this.trail.length - 1) lenDelta += segDelta;
      if (w <= 0) break;
      prevOldX = oldX;
      prevOldY = oldY;
      prevNewX = p.x;
      prevNewY = p.y;
    }
    this.trailLen += lenDelta;
    this.x += dx;
    this.y += dy;
    return arcDelta;
  }

  /**
   * Adds render-only correction that glides back to zero over ~0.1-0.2 s.
   * It is weighted along the body like applyCorrection, so applying both
   * (with ds = the value applyCorrection returned) leaves the drawn snake
   * where it was.
   */
  /** Render-only heading offset that decays like the positional one. */
  addAngleOffset(da: number): void {
    this.offA = Math.max(-1, Math.min(1, this.offA + da));
  }

  addVisualOffset(dx: number, dy: number, ds = 0): void {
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
    // Keep the sampled arc length monotonic along the body: the weight's
    // slope is at most 1.5 / blend, so |offS| < blend / 1.5 suffices.
    const maxS = this.correctionBlendLength() * 0.5;
    this.offS = Math.max(-maxS, Math.min(maxS, this.offS + ds));
  }

  /**
   * Returns the body path from head to tail, sampled at body spacing. When
   * `out` is given its point objects are overwritten and reused (the render
   * loop passes one scratch array per frame); otherwise a fresh array is
   * returned.
   */
  sampleBody(out: Point[] = []): Point[] {
    const spacing = this.spacing();
    const ox = this.offX;
    const oy = this.offY;
    const os = this.offS;
    const hasOffset = ox !== 0 || oy !== 0 || os !== 0;
    const blend = this.correctionBlendLength();
    let len = writePoint(out, 0, this.x + ox, this.y + oy);
    if (this.trail.length === 0) {
      out.length = len;
      return out;
    }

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

    let prevX = this.x;
    let prevY = this.y;
    let travelled = 0;
    for (let i = this.trail.length - 1; i >= 0 && len < count; i--) {
      const p = this.trail[i];
      const segLen = Math.hypot(p.x - prevX, p.y - prevY);
      if (segLen < 1e-6) {
        prevX = p.x;
        prevY = p.y;
        continue;
      }
      while (len < count) {
        const idx = len;
        const base = idx === tailIndex ? this.bodyLen : idx * spacing;
        const w = hasOffset ? correctionWeight(base, blend) : 0;
        const target = hasOffset ? base + os * (1 - w) : base;
        if (travelled + segLen < target) break;
        const t = (target - travelled) / segLen;
        len = writePoint(out, len, prevX + (p.x - prevX) * t + ox * w, prevY + (p.y - prevY) * t + oy * w);
      }
      travelled += segLen;
      prevX = p.x;
      prevY = p.y;
    }
    if (len < count) {
      const tail = this.trail[0];
      const w = hasOffset ? correctionWeight(travelled, blend) : 0;
      const tx = tail.x + ox * w;
      const ty = tail.y + oy * w;
      const lastOut = out[len - 1];
      if (Math.hypot(tx - lastOut.x, ty - lastOut.y) > 1e-6) {
        len = writePoint(out, len, tx, ty);
      }
    }
    out.length = len;
    return out;
  }
}

/** Writes (x, y) at out[index], reusing an existing point object. */
function writePoint(out: Point[], index: number, x: number, y: number): number {
  if (index < out.length) {
    out[index].x = x;
    out[index].y = y;
  } else {
    out.push({ x, y });
  }
  return index + 1;
}
