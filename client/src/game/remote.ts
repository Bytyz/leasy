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
    this.prev = this.curr;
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
    };
    if (this.curr) {
      this.prev = this.curr;
      this.curr = frame;
    } else {
      this.curr = frame;
      this.prev = frame;
    }
    this.lastSeen = now;
  }

  sample(renderTime: number): RemoteSample | null {
    const a = this.prev;
    const b = this.curr;
    if (!a || !b) return null;
    const span = b.time - a.time;
    let t = span > 1 ? (renderTime - a.time) / span : 1;
    if (t < 0) t = 0;
    if (t > 1) t = 1;

    const pathA = [a.head, ...a.points];
    const pathB = [b.head, ...b.points];
    const ra = resamplePath(pathA, 64);
    const rb = resamplePath(pathB, 64);
    const path: Point[] = [];
    for (let i = 0; i < ra.length; i++) {
      path.push({
        x: lerp(ra[i].x, rb[i].x, t),
        y: lerp(ra[i].y, rb[i].y, t),
      });
    }
    const mass = lerp(a.mass, b.mass, t);
    const radius = this.cfg.radiusBase + this.cfg.radiusScale * Math.sqrt(Math.max(0, mass));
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
