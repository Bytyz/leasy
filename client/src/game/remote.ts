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
  /** Server timeline position in milliseconds (tick / tickRate). */
  serverMs: number;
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

const MAX_FRAMES = 3;
const EXTRAPOLATION_MS = 20;
const CLOCK_WINDOW_MS = 2500;
const CLOCK_SMOOTH_RATE = 2.5;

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

// Resamples by arc length so every visual point is parameterised by distance
// along the body (s), not by a control-polygon/segment index.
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

/**
 * Maps local performance.now() time onto the server tick timeline using the
 * snapshot tick numbers (no protocol change needed). The minimum observed
 * arrival offset filters out network jitter spikes; the estimate is eased so
 * latency changes do not produce playback jumps.
 */
export class SnapshotClock {
  private samples: { at: number; obs: number }[] = [];
  private minObs = NaN;
  private offset = NaN;

  reset(): void {
    this.samples = [];
    this.minObs = NaN;
    this.offset = NaN;
  }

  observe(serverMs: number, arrivalMs: number): void {
    const obs = arrivalMs - serverMs;
    this.samples.push({ at: arrivalMs, obs });
    while (this.samples.length > 0 && arrivalMs - this.samples[0].at > CLOCK_WINDOW_MS) {
      this.samples.shift();
    }
    let min = Infinity;
    for (const s of this.samples) {
      if (s.obs < min) min = s.obs;
    }
    this.minObs = min;
    if (!Number.isFinite(this.offset)) this.offset = min;
  }

  advance(dtMs: number): void {
    if (!Number.isFinite(this.offset) || !Number.isFinite(this.minObs)) return;
    const k = 1 - Math.exp(-Math.max(0, dtMs) * 0.001 * CLOCK_SMOOTH_RATE);
    this.offset += (this.minObs - this.offset) * k;
  }

  serverTimeAt(nowMs: number): number {
    if (!Number.isFinite(this.offset)) return nowMs;
    return nowMs - this.offset;
  }
}

export class RemoteSnake {
  readonly id: number;
  private cfg: PredictionConfig;
  private frames: Frame[] = [];
  private outPoints: Point[] = [];
  private out: RemoteSample;
  lastSeen = 0;

  constructor(cfg: PredictionConfig, snake: SnakeState, now: number, serverMs: number) {
    this.id = snake.id;
    this.cfg = cfg;
    this.out = {
      head: { x: 0, y: 0 },
      path: this.outPoints,
      angle: 0,
      mass: snake.mass,
      radius: 0,
      skin: snake.skin,
      name: snake.name,
      boost: snake.boost,
    };
    this.push(snake, now, serverMs);
  }

  push(snake: SnakeState, now: number, serverMs: number): void {
    this.lastSeen = now;
    const last = this.frames[this.frames.length - 1];
    if (last && serverMs <= last.serverMs) {
      if (serverMs === last.serverMs) {
        last.skin = snake.skin;
        last.name = snake.name;
        last.boost = snake.boost;
      }
      return;
    }
    const frame: Frame = {
      serverMs,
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
    this.frames.push(frame);
    if (this.frames.length > MAX_FRAMES) this.frames.shift();
  }

  latestServerMs(): number {
    const last = this.frames[this.frames.length - 1];
    return last ? last.serverMs : 0;
  }

  /**
   * Samples the body at a point on the server timeline. A 3-frame history
   * lets playback interpolate across the newest interval and, when packets
   * bunch up, fall back to the previous pair instead of freezing; beyond the
   * newest frame motion is extrapolated by at most EXTRAPOLATION_MS.
   */
  sample(serverMs: number): RemoteSample | null {
    const frames = this.frames;
    const count = frames.length;
    if (count === 0) return null;

    let maxControls = 1;
    for (const f of frames) {
      if (1 + f.points.length > maxControls) maxControls = 1 + f.points.length;
    }
    const resampleCount = Math.max(64, Math.min(256, maxControls * 2));
    for (const f of frames) {
      if (!f.sampled || f.sampledCount !== resampleCount) {
        f.sampled = resamplePath([f.head, ...f.points], resampleCount);
        f.sampledCount = resampleCount;
      }
    }

    let a = frames[0];
    let b = frames[0];
    let t = 0;
    if (count === 1) {
      a = b = frames[0];
    } else if (serverMs <= frames[0].serverMs) {
      a = frames[0];
      b = frames[1];
      t = 0;
    } else if (serverMs >= frames[count - 1].serverMs) {
      a = frames[count - 2];
      b = frames[count - 1];
      const span = b.serverMs - a.serverMs;
      if (span > 0) {
        const maxT = 1 + Math.min(0.35, EXTRAPOLATION_MS / span);
        t = Math.max(0, Math.min(maxT, (serverMs - a.serverMs) / span));
      } else {
        t = 1;
      }
    } else {
      for (let i = count - 1; i > 0; i--) {
        if (frames[i - 1].serverMs <= serverMs) {
          a = frames[i - 1];
          b = frames[i];
          break;
        }
      }
      const span = b.serverMs - a.serverMs;
      t = span > 0 ? (serverMs - a.serverMs) / span : 1;
    }

    const pa = a.sampled!;
    const pb = b.sampled!;
    const n = Math.min(pa.length, pb.length);
    const pts = this.outPoints;
    while (pts.length < n) pts.push({ x: 0, y: 0 });
    if (pts.length > n) pts.length = n;
    if (t <= 0.0001) {
      for (let i = 0; i < n; i++) {
        pts[i].x = pa[i].x;
        pts[i].y = pa[i].y;
      }
    } else if (Math.abs(t - 1) <= 0.0001) {
      for (let i = 0; i < n; i++) {
        pts[i].x = pb[i].x;
        pts[i].y = pb[i].y;
      }
    } else {
      for (let i = 0; i < n; i++) {
        pts[i].x = pa[i].x + (pb[i].x - pa[i].x) * t;
        pts[i].y = pa[i].y + (pb[i].y - pa[i].y) * t;
      }
    }

    const latest = frames[count - 1];
    const out = this.out;
    out.head = pts[0];
    out.path = pts;
    out.angle = lerpAngle(a.angle, b.angle, t);
    out.mass = lerp(a.mass, b.mass, t);
    // Drawn thickness follows the newest authoritative snapshot, matching the
    // collision radius immediately after growth instead of lagging behind.
    out.radius = this.cfg.radiusBase + this.cfg.radiusScale * Math.sqrt(Math.max(0, latest.mass));
    out.skin = latest.skin;
    out.name = latest.name;
    out.boost = latest.boost;
    return out;
  }
}
