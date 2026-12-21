import type { Point, SnakeState } from '../net/protocol';
import { snakeRadius } from '../net/constants.ts';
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
  /**
   * Arc-length resample of head + points as interleaved x, y pairs
   * (REMOTE_RESAMPLE_COUNT points). Buffers are recycled from dropped frames.
   */
  sampled: Float64Array;
  resampled: boolean;
}

const MAX_FRAMES = 3;
const EXTRAPOLATION_MS = 20;
const CLOCK_WINDOW_MS = 2500;
const CLOCK_SMOOTH_RATE = 2.5;
// Fixed resample count keeps point correspondence stable when the server LOD
// changes its control-point count, and 128 samples are plenty for the ribbon's
// own smoothing pass.
const REMOTE_RESAMPLE_COUNT = 128;
const RESAMPLE_FLOATS = REMOTE_RESAMPLE_COUNT * 2;
// Exponential low-pass on rendered remote snakes removes residual snapshot-rate
// pulsing/kinks from both the head path and the bending body. Its input leads
// by the snapshot-to-snapshot (chord) velocity, so steady motion is followed
// without the filter's own lag (55 ms of travel: 10-18 units behind, and
// bodies cut inward at bends); only the variation within an interval is
// smoothed. (Leading by the instantaneous velocity would cancel the filter.)
const RENDER_SMOOTH_MS = 55;
const RENDER_SNAP_DISTANCE = 160;
/** How long an absent remote keeps its interpolation buffer before disposal. */
export const REMOTE_RETENTION_MS = 500;

/**
 * Only snakes listed in the latest snapshot may be drawn. The server omits
 * invisible snakes beyond its reveal radius, so an unlisted entry must be
 * hidden immediately even while its buffer is kept briefly for smooth return.
 */
export function isRemoteListed(seenGen: number, snapshotGen: number): boolean {
  return seenGen === snapshotGen;
}

/** Unlisted remotes are disposed once the retention window has elapsed. */
export function shouldForgetRemote(
  seenGen: number,
  snapshotGen: number,
  now: number,
  lastSeen: number,
): boolean {
  return !isRemoteListed(seenGen, snapshotGen) && now - lastSeen > REMOTE_RETENTION_MS;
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

/** Fills all `count` slots of `out` (x, y pairs) with one point. */
function fillPoint(out: Float64Array, from: number, count: number, x: number, y: number): void {
  for (let i = from; i < count; i++) {
    out[i * 2] = x;
    out[i * 2 + 1] = y;
  }
}

// Resamples the polyline head, ...points by arc length into `count` points
// (interleaved x, y in `out`), so every visual point is parameterised by
// distance along the body (s), not by a control-polygon/segment index. The
// concatenated path is walked in place instead of being materialised.
function resamplePath(head: Point, points: Point[], out: Float64Array, count: number): void {
  const L = points.length + 1;
  if (L === 1 || count < 2) {
    fillPoint(out, 0, count, head.x, head.y);
    return;
  }
  let total = 0;
  let px = head.x;
  let py = head.y;
  for (let i = 0; i < points.length; i++) {
    const p = points[i];
    total += Math.hypot(p.x - px, p.y - py);
    px = p.x;
    py = p.y;
  }
  if (total < 1e-6) {
    fillPoint(out, 0, count, head.x, head.y);
    return;
  }
  out[0] = head.x;
  out[1] = head.y;
  let written = 1;
  const step = total / (count - 1);
  let target = step;
  let travelled = 0;
  let idx = 1;
  while (written < count && idx < L) {
    const a = idx === 1 ? head : points[idx - 2];
    const b = points[idx - 1];
    const seg = Math.hypot(b.x - a.x, b.y - a.y);
    if (seg < 1e-9) {
      idx++;
      continue;
    }
    while (written < count && travelled + seg >= target) {
      const t = (target - travelled) / seg;
      out[written * 2] = a.x + (b.x - a.x) * t;
      out[written * 2 + 1] = a.y + (b.y - a.y) * t;
      written++;
      target += step;
    }
    travelled += seg;
    idx++;
  }
  const last = points[points.length - 1];
  fillPoint(out, written, count, last.x, last.y);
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

  /**
   * Local time at which a snapshot of `serverMs` arrives without network
   * jitter (the minimum observed delay); `fallbackMs` before any sample.
   */
  localTimeOf(serverMs: number, fallbackMs: number): number {
    if (!Number.isFinite(this.offset)) return fallbackMs;
    return serverMs + this.offset;
  }
}

export class RemoteSnake {
  readonly id: number;
  private cfg: PredictionConfig;
  private frames: Frame[] = [];
  private outPoints: Point[] = [];
  private out: RemoteSample;
  private smoothPoints: Point[] = [];
  private smoothAngle = 0;
  private smoothReady = false;
  private renderOut: RemoteSample;
  // Chord of the frame pair the last sample() used, for render()'s lead:
  // per-point velocity = (chordTo - chordFrom) / chordSpan (units per ms).
  private chordFrom: Float64Array | null = null;
  private chordTo: Float64Array | null = null;
  private chordSpan = 0;
  private chordAngleRate = 0; // radians per ms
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
    this.renderOut = {
      head: { x: 0, y: 0 },
      path: this.smoothPoints,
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
    // Decoded snapshots hand out fresh head/points objects that nobody
    // mutates afterwards, so the frame keeps them without copying.
    const dropped = this.frames.length >= MAX_FRAMES ? this.frames.shift()! : null;
    const frame: Frame = {
      serverMs,
      head: snake.head,
      points: snake.points,
      angle: snake.angle,
      mass: snake.mass,
      skin: snake.skin,
      name: snake.name,
      boost: snake.boost,
      sampled: dropped ? dropped.sampled : new Float64Array(RESAMPLE_FLOATS),
      resampled: false,
    };
    this.frames.push(frame);
  }

  /** Reverses the buffered body immediately when a reverse orb is collected. */
  reverse(x: number, y: number, angle: number): void {
    const last = this.frames[this.frames.length - 1];
    if (!last) return;
    // Frame points are never mutated in place, so the reversed frame can
    // share the point objects; only the array order is new.
    const path = [last.head, ...last.points];
    const len = pathLength(path);
    const headToTarget = Math.hypot(last.head.x - x, last.head.y - y);
    let angleDiff = ((angle - last.angle + Math.PI) % (Math.PI * 2)) - Math.PI;
    if (angleDiff < -Math.PI) angleDiff += Math.PI * 2;
    // If a post-swap snapshot arrived before the client animation ended, the
    // newest frame is already head->tail in the new orientation. Reversing it
    // again would fold the body; keep it and drop stale old-orientation frames.
    if (len > 1e-6 && headToTarget < len * 0.45 && Math.abs(angleDiff) < 0.35) {
      last.angle = angle;
      this.frames = [last];
      this.smoothReady = false;
      return;
    }
    path.reverse();
    if (path.length === 0) {
      path.push({ x, y });
    }
    // Keep the reversed frame's own tail point as the new head: replacing it
    // with the server's older tail coordinates cuts a chord across curved
    // bodies and produces a visible kink.
    this.frames = [
      {
        serverMs: last.serverMs,
        head: path[0],
        points: path.slice(1),
        angle,
        mass: last.mass,
        skin: last.skin,
        name: last.name,
        boost: last.boost,
        sampled: last.sampled,
        resampled: false,
      },
    ];
    this.smoothReady = false;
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

    for (const f of frames) {
      if (!f.resampled) {
        resamplePath(f.head, f.points, f.sampled, REMOTE_RESAMPLE_COUNT);
        f.resampled = true;
      }
    }

    let ia = 0;
    let ib = 0;
    let t = 0;
    if (count === 1) {
      ia = ib = 0;
    } else if (serverMs <= frames[0].serverMs) {
      ia = 0;
      ib = 1;
      t = 0;
    } else if (serverMs >= frames[count - 1].serverMs) {
      ia = count - 2;
      ib = count - 1;
      const span = frames[ib].serverMs - frames[ia].serverMs;
      if (span > 0) {
        const maxT = 1 + Math.min(0.35, EXTRAPOLATION_MS / span);
        t = Math.max(0, Math.min(maxT, (serverMs - frames[ia].serverMs) / span));
      } else {
        t = 1;
      }
    } else {
      for (let i = count - 1; i > 0; i--) {
        if (frames[i - 1].serverMs <= serverMs) {
          ia = i - 1;
          ib = i;
          break;
        }
      }
      const span = frames[ib].serverMs - frames[ia].serverMs;
      t = span > 0 ? (serverMs - frames[ia].serverMs) / span : 1;
    }

    const a = frames[ia];
    const b = frames[ib];
    const prevFrame = ia > 0 ? frames[ia - 1] : null;
    const pa = a.sampled;
    const pb = b.sampled;
    const pp = prevFrame ? prevFrame.sampled : null;
    const span = b.serverMs - a.serverMs;
    const prevSpan = prevFrame ? a.serverMs - prevFrame.serverMs : 0;
    const prevRatio = pp && prevSpan > 1e-6 && span > 1e-6 ? span / prevSpan : 0;
    const n = REMOTE_RESAMPLE_COUNT;
    const pts = this.outPoints;
    while (pts.length < n) pts.push({ x: 0, y: 0 });
    if (pts.length > n) pts.length = n;
    if (t <= 0.0001 || ia === ib) {
      for (let i = 0; i < n; i++) {
        pts[i].x = pa[i * 2];
        pts[i].y = pa[i * 2 + 1];
      }
    } else if (t >= 1) {
      // Extrapolate linearly from the newest frame, matching the end tangent
      // of the Hermite segment so there is no velocity jump at t = 1.
      const e = t - 1;
      for (let i = 0; i < n; i++) {
        const ix = i * 2;
        const iy = ix + 1;
        pts[i].x = pb[ix] + (pb[ix] - pa[ix]) * e;
        pts[i].y = pb[iy] + (pb[iy] - pa[iy]) * e;
      }
    } else {
      // Cubic Hermite on the server timeline with backward-chord tangents:
      // continuous velocity across snapshot boundaries, so rapidly turning /
      // boosting snakes render as smooth arcs instead of 10 Hz kinked chords.
      const t2 = t * t;
      const t3 = t2 * t;
      const h00 = 2 * t3 - 3 * t2 + 1;
      const h10 = t3 - 2 * t2 + t;
      const h01 = -2 * t3 + 3 * t2;
      const h11 = t3 - t2;
      for (let i = 0; i < n; i++) {
        const ix = i * 2;
        const iy = ix + 1;
        const dx = pb[ix] - pa[ix];
        const dy = pb[iy] - pa[iy];
        const maX = pp ? (pa[ix] - pp[ix]) * prevRatio : dx;
        const maY = pp ? (pa[iy] - pp[iy]) * prevRatio : dy;
        pts[i].x = h00 * pa[ix] + h10 * maX + h01 * pb[ix] + h11 * dx;
        pts[i].y = h00 * pa[iy] + h10 * maY + h01 * pb[iy] + h11 * dy;
      }
    }

    let outAngle: number;
    if (t <= 0.0001 || t >= 1 || !pp || ia === ib) {
      outAngle = lerpAngle(a.angle, b.angle, t);
    } else {
      let delta = ((b.angle - a.angle + Math.PI) % (Math.PI * 2)) - Math.PI;
      if (delta < -Math.PI) delta += Math.PI * 2;
      let prevDelta = ((a.angle - prevFrame!.angle + Math.PI) % (Math.PI * 2)) - Math.PI;
      if (prevDelta < -Math.PI) prevDelta += Math.PI * 2;
      const t2 = t * t;
      const t3 = t2 * t;
      const h10 = t3 - 2 * t2 + t;
      const h01 = -2 * t3 + 3 * t2;
      const h11 = t3 - t2;
      outAngle = a.angle + h10 * prevDelta * prevRatio + h01 * delta + h11 * delta;
    }

    if (ia !== ib && span > 1e-6) {
      this.chordFrom = pa;
      this.chordTo = pb;
      this.chordSpan = span;
      let delta = ((b.angle - a.angle + Math.PI) % (Math.PI * 2)) - Math.PI;
      if (delta < -Math.PI) delta += Math.PI * 2;
      this.chordAngleRate = delta / span;
    } else {
      this.chordFrom = this.chordTo = null;
      this.chordSpan = 0;
      this.chordAngleRate = 0;
    }

    const latest = frames[count - 1];
    const out = this.out;
    out.head = pts[0];
    out.path = pts;
    out.angle = outAngle;
    out.mass = lerp(a.mass, b.mass, t);
    // Drawn thickness follows the newest authoritative snapshot, matching the
    // collision radius immediately after growth instead of lagging behind.
    out.radius = snakeRadius(this.cfg.radiusBase, this.cfg.radiusScale, latest.mass);
    out.skin = latest.skin;
    out.name = latest.name;
    out.boost = latest.boost;
    return out;
  }

  /**
   * Render-time sample: raw snapshot interpolation followed by a frame-rate
   * independent exponential low-pass over all path points and the heading,
   * led by the chord velocity (see RENDER_SMOOTH_MS). This removes residual
   * 10 Hz velocity/curvature pulsing on bots that turn and boost, giving
   * smooth arcs and smoothly bending bodies, without trailing steady motion.
   */
  render(serverMs: number, dtMs: number): RemoteSample | null {
    const raw = this.sample(serverMs);
    if (!raw) return null;
    const src = raw.path;
    const n = src.length;
    const dt = Math.max(0, Math.min(100, dtMs));
    const alpha = dt > 0 ? 1 - Math.exp(-dt / RENDER_SMOOTH_MS) : 0;
    let snap = !this.smoothReady || this.smoothPoints.length !== n;
    if (!snap) {
      const jump = Math.hypot(src[0].x - this.smoothPoints[0].x, src[0].y - this.smoothPoints[0].y);
      if (jump > RENDER_SNAP_DISTANCE) snap = true;
    }
    if (snap) {
      if (this.smoothPoints.length !== n) {
        this.smoothPoints = src.map(copyPoint);
        this.renderOut.path = this.smoothPoints;
      } else {
        for (let i = 0; i < n; i++) {
          this.smoothPoints[i].x = src[i].x;
          this.smoothPoints[i].y = src[i].y;
        }
      }
      this.smoothAngle = raw.angle;
      this.smoothReady = true;
    } else if (alpha > 0) {
      // Lead that makes this discrete filter track a constant velocity with
      // zero steady-state error: (1 - alpha) / alpha * dt (about tau - dt/2).
      const leadMs = (dt * (1 - alpha)) / alpha;
      const from = this.chordFrom;
      const to = this.chordTo;
      const k = from && to ? leadMs / this.chordSpan : 0;
      for (let i = 0; i < n; i++) {
        let tx = src[i].x;
        let ty = src[i].y;
        if (k !== 0) {
          const ix = i * 2;
          tx += (to![ix] - from![ix]) * k;
          ty += (to![ix + 1] - from![ix + 1]) * k;
        }
        this.smoothPoints[i].x += (tx - this.smoothPoints[i].x) * alpha;
        this.smoothPoints[i].y += (ty - this.smoothPoints[i].y) * alpha;
      }
      this.smoothAngle = lerpAngle(this.smoothAngle, raw.angle + this.chordAngleRate * leadMs, alpha);
    }
    const out = this.renderOut;
    out.head = this.smoothPoints[0];
    out.path = this.smoothPoints;
    out.angle = this.smoothAngle;
    out.mass = raw.mass;
    out.radius = raw.radius;
    out.skin = raw.skin;
    out.name = raw.name;
    out.boost = raw.boost;
    return out;
  }
}
