import type { LeaderboardEntry } from '../net/protocol';
import { RADAR_SWEEP_TRAIL, radarSweepAngle } from './arena-backdrop';

// 2D-canvas minimap: arena circle, radar sweep, leaderboard dots and self.

// Keep in sync with the first-place leaderboard color.
const LEADER_FIRST_COLOR = '#ff4d5e';
const MINIMAP_INTERVAL_MS = 80;

export class Minimap {
  private readonly canvas: HTMLCanvasElement;
  private lastDraw = 0;

  constructor(canvas: HTMLCanvasElement) {
    this.canvas = canvas;
  }

  /** Redraws at most every MINIMAP_INTERVAL_MS unless forced. */
  update(
    now: number,
    force: boolean,
    playRadius: number,
    leaderboard: LeaderboardEntry[],
    playerId: number,
    self: { renderX: number; renderY: number } | null,
  ): void {
    if (!force && now - this.lastDraw < MINIMAP_INTERVAL_MS) return;
    this.lastDraw = now;
    const canvas = this.canvas;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const w = canvas.width;
    const h = canvas.height;
    ctx.clearRect(0, 0, w, h);
    const cx = w / 2;
    const cy = h / 2;
    const r = Math.min(w, h) / 2 - 5;
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.fillStyle = 'rgba(6, 12, 24, 0.55)';
    ctx.fill();

    // Rotating radar sweep clipped to the minimap circle, in sync with the
    // world-space sweep.
    const sweep = radarSweepAngle(now);
    ctx.save();
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.clip();
    const slices = 8;
    for (let k = 0; k < slices; k++) {
      const a1 = sweep - (RADAR_SWEEP_TRAIL * k) / slices;
      const a0 = sweep - (RADAR_SWEEP_TRAIL * (k + 1)) / slices;
      ctx.beginPath();
      ctx.moveTo(cx, cy);
      ctx.arc(cx, cy, r, a0, a1, false);
      ctx.closePath();
      const alpha = 0.02 + 0.22 * Math.pow(1 - (k + 0.5) / slices, 1.6);
      ctx.fillStyle = `rgba(79, 229, 216, ${alpha.toFixed(3)})`;
      ctx.fill();
    }
    const ex = cx + Math.cos(sweep) * r;
    const ey = cy + Math.sin(sweep) * r;
    ctx.strokeStyle = 'rgba(111, 245, 232, 0.22)';
    ctx.lineWidth = 4.5;
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.lineTo(ex, ey);
    ctx.stroke();
    ctx.strokeStyle = 'rgba(175, 255, 246, 0.9)';
    ctx.lineWidth = 1.7;
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.lineTo(ex, ey);
    ctx.stroke();
    ctx.restore();

    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.strokeStyle = 'rgba(255, 110, 135, 0.55)';
    ctx.lineWidth = 1.5;
    ctx.stroke();

    const scale = r / playRadius;
    for (const [index, entry] of leaderboard.entries()) {
      // Invisible snakes are listed without a position.
      if (entry.hidden) continue;
      ctx.beginPath();
      ctx.arc(
        cx + entry.x * scale,
        cy + entry.y * scale,
        index === 0 ? 2.8 : 2.4,
        0,
        Math.PI * 2,
      );
      ctx.fillStyle = index === 0 ? LEADER_FIRST_COLOR : 'rgba(255, 209, 102, 0.9)';
      ctx.fill();
    }
    if (self) {
      const selfIsFirst = leaderboard[0]?.id === playerId;
      const sx = cx + self.renderX * scale;
      const sy = cy + self.renderY * scale;
      ctx.beginPath();
      ctx.arc(sx, sy, 3.4, 0, Math.PI * 2);
      ctx.fillStyle = selfIsFirst ? LEADER_FIRST_COLOR : '#ffffff';
      ctx.fill();
      if (selfIsFirst) {
        ctx.strokeStyle = 'rgba(255, 255, 255, 0.9)';
        ctx.lineWidth = 1.1;
        ctx.stroke();
      }
    }
  }
}
