import { Container, Graphics } from 'pixi.js';

// Arena floor, radar linework and the red playable-circle border.

// Rotating radar sweep: visible in the arena and mirrored on the minimap.
const RADAR_SWEEP_SPEED = (Math.PI * 2) / 20000; // radians per millisecond (20 s per turn)
export const RADAR_SWEEP_TRAIL = 0.62; // trailing wedge width in radians

export function radarSweepAngle(now: number): number {
  return (now * RADAR_SWEEP_SPEED) % (Math.PI * 2);
}

export class ArenaBackdrop {
  /** Depth bands and resize ticks, below everything else. */
  readonly background = new Graphics();
  /** Radar linework and sweep, clipped to the full map extent. */
  readonly decor = new Container();
  /** Semi-transparent red tint outside the playable zone (radar shows through). */
  readonly hazard = new Graphics();
  /** Playable-circle border, drawn above snakes and effects. */
  readonly border = new Graphics();
  private readonly radar = new Graphics();
  private readonly sweep = new Graphics();
  private readonly radarMask = new Graphics();
  private radarRadius = 0;
  private drawnRadius = 8000;

  constructor() {
    this.decor.addChild(this.radar, this.sweep, this.radarMask);
    this.decor.mask = this.radarMask;
  }

  /** Full redraw for a new arena (Welcome). */
  draw(radius: number, arenaRadius: number | undefined): void {
    this.drawBackground(radius, arenaRadius);
    this.drawBorder(radius);
    this.drawHazard(radius);
    this.drawnRadius = radius;
  }

  // The server updates the playable circle as players join and leave. The
  // border and the red hazard tint behind it follow every smoothed change;
  // the filled background/grid is rebuilt only once the change is visible
  // to avoid needless Graphics rebuilds.
  resize(radius: number, arenaRadius: number | undefined): void {
    const redrawThreshold = Math.max(16, radius * 0.0025);
    if (Math.abs(radius - this.drawnRadius) >= redrawThreshold) {
      this.drawBackground(radius, arenaRadius);
      this.drawnRadius = radius;
    }
    this.drawBorder(radius);
    this.drawHazard(radius);
  }

  updateSweep(now: number): void {
    this.sweep.rotation = radarSweepAngle(now);
  }

  private drawBackground(radius: number, arenaRadius: number | undefined): void {
    this.background.clear();
    if (this.radarRadius !== arenaRadius) {
      this.radarRadius = arenaRadius ?? radius;
      this.buildRadar(this.radarRadius);
    }
    // Base depth bands are cheap to redraw; the radar linework itself is
    // static for the full arena radius and only its circular mask/resize
    // ticks follow the dynamic playable circle.
    const g = this.background;
    g.circle(0, 0, radius).fill({ color: 0x05131d, alpha: 0.85 });
    g.circle(0, 0, radius * 0.7).fill({ color: 0x081d29, alpha: 0.45 });
    g.circle(0, 0, radius * 0.35).fill({ color: 0x0b2835, alpha: 0.35 });

    for (let i = 0; i < 96; i++) {
      const a = (i / 96) * Math.PI * 2;
      const major = i % 8 === 0;
      const r0 = radius * (major ? 0.972 : 0.987);
      g.moveTo(Math.cos(a) * r0, Math.sin(a) * r0);
      g.lineTo(Math.cos(a) * radius, Math.sin(a) * radius);
    }
    g.stroke({ width: 2, color: 0x8bf2ec, alpha: 0.16 });

    // Keep the radar map visible beyond the playable-zone border; the red
    // hazard tint is drawn as an annulus on top of it, below the snakes, and
    // updated every frame with the border (see drawHazard).
    this.radarMask.clear().circle(0, 0, this.radarRadius).fill(0xffffff);
  }

  private drawHazard(radius: number): void {
    const g = this.hazard;
    g.clear();
    if (this.radarRadius > radius) {
      g.circle(0, 0, this.radarRadius)
        .fill({ color: 0xff2646, alpha: 0.16 })
        .circle(0, 0, radius)
        .cut();
    }
  }

  private buildSweep(radius: number): void {
    const g = this.sweep;
    g.clear();
    const slices = 16;
    for (let k = 0; k < slices; k++) {
      const a0 = (-RADAR_SWEEP_TRAIL * (k + 1)) / slices;
      const a1 = (-RADAR_SWEEP_TRAIL * k) / slices;
      const pts: number[] = [0, 0];
      for (let s = 0; s <= 3; s++) {
        const a = a0 + ((a1 - a0) * s) / 3;
        pts.push(Math.cos(a) * radius, Math.sin(a) * radius);
      }
      const alpha = 0.004 + 0.085 * Math.pow(1 - (k + 0.5) / slices, 1.6);
      g.poly(pts, true).fill({ color: 0x4fe5d8, alpha });
    }
    g.moveTo(0, 0);
    g.lineTo(radius, 0);
    g.stroke({ width: 12, color: 0x6ff5e8, alpha: 0.055 });
    g.moveTo(0, 0);
    g.lineTo(radius, 0);
    g.stroke({ width: 3.6, color: 0x9dfbf1, alpha: 0.36 });
    g.rotation = radarSweepAngle(performance.now());
  }

  private buildRadar(radius: number): void {
    const g = this.radar;
    g.clear();

    const ringStep = 240;
    const rings = Math.floor(radius / ringStep);
    for (let i = 1; i <= rings; i++) {
      if (i % 5 !== 0) g.circle(0, 0, i * ringStep);
    }
    g.stroke({ width: 1.4, color: 0x58d9d4, alpha: 0.11 });
    for (let i = 5; i <= rings; i += 5) g.circle(0, 0, i * ringStep);
    g.stroke({ width: 3, color: 0x58d9d4, alpha: 0.22 });

    for (let i = 0; i < 120; i++) {
      const a = (i / 120) * Math.PI * 2;
      if (i % 30 === 0) continue;
      g.moveTo(Math.cos(a) * 40, Math.sin(a) * 40);
      g.lineTo(Math.cos(a) * radius, Math.sin(a) * radius);
    }
    g.stroke({ width: 1.3, color: 0x46c4c8, alpha: 0.085 });
    for (let i = 0; i < 4; i++) {
      const a = (i / 4) * Math.PI * 2;
      g.moveTo(Math.cos(a) * 40, Math.sin(a) * 40);
      g.lineTo(Math.cos(a) * radius, Math.sin(a) * radius);
    }
    g.stroke({ width: 2.4, color: 0x46c4c8, alpha: 0.18 });

    g.circle(0, 0, 120).circle(0, 0, 260);
    g.stroke({ width: 2.6, color: 0x7ff0e8, alpha: 0.24 });
    g.circle(0, 0, 34).fill({ color: 0x8ff8f0, alpha: 0.35 });
    for (let i = 5; i <= rings; i += 5) {
      const r = i * ringStep;
      for (let j = 0; j < 8; j++) {
        const a = (j * Math.PI) / 4;
        g.circle(Math.cos(a) * r, Math.sin(a) * r, 6);
      }
    }
    g.fill({ color: 0xa4fff6, alpha: 0.28 });
    this.buildSweep(radius);
  }

  private drawBorder(radius: number): void {
    this.border.clear();
    this.border.circle(0, 0, radius).stroke({ width: 18, color: 0xff4f6d, alpha: 0.1 });
    this.border.circle(0, 0, radius).stroke({ width: 5, color: 0xff5f7c, alpha: 0.65 });
    this.border.circle(0, 0, radius).stroke({ width: 1.5, color: 0xffc2cc, alpha: 0.55 });
  }
}
