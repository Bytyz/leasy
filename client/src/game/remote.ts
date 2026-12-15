import type { Point, SnakeState } from '../net/protocol';
import type { PredictionConfig } from './predicted';

export interface RemoteSample {
  head: Point;
  path: Point[];
  angle: number;
  mass: number;
  radius: number;
  skin: number;
  name: string;
  boost: boolean;
}

interface Frame {
  time: number;
  head: Point;
  points: Point[];
  angle: number;
  mass: number;
  skin: number;
  name: string;
  boost: boolean;
  sampled: Point[] | null;
  sampledCount: number;
}

function copyPoint(p: Point): Point {
  return { x: p.x, y: p.y };
}

function pathLength(path: Point[]): number {
  let d = 0;
  for (let i = 1; i < path.length; i++) {
    d += Math.hypot(path[i].x - path[i - 1].x, path[i].y - path[i - 1].y);
  }
  return d;
}

function resamplePath(path: Point[], count: number): Point[] {
  if (path.length === 0) return [];
  if (path.length === 1 || count < 2) {
    return Array.from({ length: count }, () => copyPoint(path[0]));
  }
  const total = pathLength(path);
  if (total < 1e-6) {
    return Array.from({ length: count }, () => copyPoint(path[0]));
  }
  const out: Point[] = [copyPoint(path[0])];
  const step = total / (count - 1);
  let target = step;
  let travelled = 0;
  let idx = 1;
  while (out.length < count && idx < path.length) {
    const a = path[idx - 1];
    const b = path[idx];
    const seg = Math.hypot(b.x - a.x, b.y - a.y);
    if (seg < 1e-9) {
      idx++;
      continue;
    }
    while (out.length < count && travelled + seg >= target) {
      const t = (target - travelled) / seg;
      out.push({ x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t });
      target += step;
    }
    travelled += seg;
    idx++;
  }
  while (out.length < count) out.push(copyPoint(path[path.length - 1]));
  return out;
}

function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t;
}

function lerpAngle(a: number, b: number, t: number): number {
  let d = ((b - a + Math.PI) % (Math.PI * 2)) - Math.PI;
  if (d < -Math.PI) d += Math.PI * 2;
  return a + d * t;
}

export class RemoteSnake {
  readonly id: number;
  private cfg: PredictionConfig;
  private prev: Frame | null = null;
  private curr: Frame | null = null;
  lastSeen = 0;

  constructor(cfg: PredictionConfig, snake: SnakeState, now: number) {
    this.id = snake.id;
    this.cfg = cfg;
    this.push(snake, now);
  }

  updateMeta(snake: SnakeState): void {
    if (this.curr) {
      this.curr.skin = snake.skin;
      this.curr.name = snake.name;
      this.curr.boost = snake.boost;
    }
  }

  push(snake: SnakeState, now: number): void {
    const frame: Frame = {
      time: now,
      head: copyPoint(snake.head),
      points: snake.points.map(copyPoint),
      angle: snake.angle,
      mass: snake.mass,
      skin: snake.skin,
      name: snake.name,
      boost: snake.boost,
      sampled: null,
      sampledCount: 0,
    };
    if (this.curr) {
      this.prev = this.curr;
      this.curr = frame;
    } else {
      this.curr = frame;
      this.prev = frame;
    }
    this.lastSeen = now;
    this.refreshSampled();
  }

  // The server sends an adaptive outline (more points at bends). Resample the
  // two newest outlines with at least twice as many points as the richest
  // control polygon, so interpolation and the client-side spline keep every
  // bend instead of cutting it with a fixed 64-point resample.
  private refreshSampled(): void {
    const a = this.prev;
    const b = this.curr;
    if (!a || !b) return;
    const controls = Math.max(1 + a.points.length, 1 + b.points.length);
    const count = Math.max(64, Math.min(256, controls * 2));
    if (!a.sampled || a.sampledCount !== count) {
      a.sampled = resamplePath([a.head, ...a.points], count);
      a.sampledCount = count;
    }
    if (!b.sampled || b.sampledCount !== count) {
      b.sampled = resamplePath([b.head, ...b.points], count);
      b.sampledCount = count;
    }
  }

  sample(renderTime: number): RemoteSample | null {
    const a = this.prev;
    const b = this.curr;
    if (!a || !b) return null;
    const span = b.time - a.time;
    // Allow a tiny forward extrapolation (<= 20 ms of motion) at the end of a
    // snapshot interval. Body indices move almost linearly over that window,
    // which keeps the drawn contour closer to the authoritative server pose.
    const maxT = span > 1 ? 1 + Math.min(0.35, 20 / span) : 1;
    let t = span > 1 ? (renderTime - a.time) / span : 1;
    if (t < 0) t = 0;
    if (t > maxT) t = maxT;

    const pathA = a.sampled ?? resamplePath([a.head, ...a.points], 64);
    const pathB = b.sampled ?? resamplePath([b.head, ...b.points], 64);
    const n = Math.min(pathA.length, pathB.length);
    const path: Point[] = new Array(n);
    for (let i = 0; i < n; i++) {
      path[i] = {
        x: lerp(pathA[i].x, pathB[i].x, t),
        y: lerp(pathA[i].y, pathB[i].y, t),
      };
    }
    const mass = lerp(a.mass, b.mass, t);
    // Use the newest snapshot's mass for the drawn thickness so it matches the
    // authoritative collision radius instead of lagging behind growth.
    const radius = this.cfg.radiusBase + this.cfg.radiusScale * Math.sqrt(Math.max(0, b.mass));
    return {
      head: path[0],
      path,
      angle: lerpAngle(a.angle, b.angle, t),
      mass,
      radius,
      skin: b.skin,
      name: b.name,
      boost: b.boost,
    };
  }
}
