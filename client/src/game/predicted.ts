import type { Point, Welcome } from '../net/protocol';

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

function turnToward(current: number, target: number, maxStep: number): number {
  let d = angleDelta(current, target);
  if (d > maxStep) d = maxStep;
  else if (d < -maxStep) d = -maxStep;
  return current + d;
}

export class PredictedSnake {
  x = 0;
  y = 0;
  angle = 0;
  mass = 20;
  skin = 0;
  name = '';

  private cfg: PredictionConfig;
  private trail: Point[] = [];
  private visualMass = 20;

  constructor(cfg: PredictionConfig, x: number, y: number, angle: number, mass: number, skin: number, name: string) {
    this.cfg = cfg;
    this.reset(x, y, angle, mass, skin, name);
  }

  reset(x: number, y: number, angle: number, mass: number, skin: number, name: string): void {
    this.x = x;
    this.y = y;
    this.angle = angle;
    this.mass = mass;
    this.visualMass = mass;
    this.skin = skin;
    this.name = name;
    this.trail = [];
    const spacing = this.spacing();
    const segments = this.targetSegments();
    const dirX = Math.cos(angle);
    const dirY = Math.sin(angle);
    // Oldest (tail) to newest (head).
    for (let i = segments - 1; i >= 0; i--) {
      this.trail.push({ x: x - dirX * spacing * i, y: y - dirY * spacing * i });
    }
  }

  get radius(): number {
    // Use the actual current mass for the drawn head/body thickness so the
    // visible contour matches the server's collision radius immediately after
    // eating. visualMass below only smooths tail-length growth.
    return this.cfg.radiusBase + this.cfg.radiusScale * Math.sqrt(Math.max(0, this.mass));
  }

  spacing(): number {
    return Math.max(4, this.radius * this.cfg.spacingFactor);
  }

  targetSegments(): number {
    const n = this.cfg.baseSegments + this.visualMass * this.cfg.segmentsPerMass;
    return Math.max(8, Math.min(this.cfg.maxSegments, Math.floor(n)));
  }

  update(dt: number, targetAngle: number, wantBoost: boolean, stopped = false): void {
    const step = Math.min(dt, 0.05);
    // Smooth visual mass so growth/shrink does not snap the tail length.
    this.visualMass += (this.mass - this.visualMass) * Math.min(1, step * 6);
    this.angle = turnToward(this.angle, targetAngle, this.cfg.turnRate * step);
    // RMB stop: the server freezes the snake in place; mirror that here.
    // The head may still turn toward the pointer while the body stays put.
    if (stopped) return;
    const boosting = wantBoost && this.mass > this.cfg.minBoostMass;
    const speed = boosting ? this.cfg.boostSpeed : this.cfg.baseSpeed;
    this.x += Math.cos(this.angle) * speed * step;
    this.y += Math.sin(this.angle) * speed * step;

    this.trail.push({ x: this.x, y: this.y });
    if (this.trail.length > 16000) {
      this.trail.splice(0, 8000);
    }
  }

  /** Shifts the whole predicted snake; used for rare reconciliation snaps. */
  applyCorrection(dx: number, dy: number): void {
    this.x += dx;
    this.y += dy;
    for (const p of this.trail) {
      p.x += dx;
      p.y += dy;
    }
  }

  /** Returns the body path from head to tail, sampled at body spacing. */
  sampleBody(): Point[] {
    const spacing = this.spacing();
    const maxPoints = this.targetSegments();
    const out: Point[] = [{ x: this.x, y: this.y }];
    if (maxPoints <= 1 || this.trail.length === 0) return out;

    let prev = { x: this.x, y: this.y };
    let travelled = 0;
    let nextAt = spacing;
    for (let i = this.trail.length - 1; i >= 0 && out.length < maxPoints; i--) {
      const p = this.trail[i];
      const segLen = Math.hypot(p.x - prev.x, p.y - prev.y);
      if (segLen < 1e-6) {
        prev = p;
        continue;
      }
      while (travelled + segLen >= nextAt && out.length < maxPoints) {
        const t = (nextAt - travelled) / segLen;
        out.push({
          x: prev.x + (p.x - prev.x) * t,
          y: prev.y + (p.y - prev.y) * t,
        });
        nextAt += spacing;
      }
      travelled += segLen;
      prev = p;
    }
    return out;
  }
}
