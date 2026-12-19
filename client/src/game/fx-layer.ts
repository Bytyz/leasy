import { Container, Graphics } from 'pixi.js';
import type { Point } from '../net/protocol';

// Short-lived vector effects drawn into one shared Graphics: the local death
// impact burst, remote snake death pops and orb blast rings.

const POP_DURATION_MS = 650;
const BLAST_DURATION_MS = 520;
const MAX_POPS = 24;
const MAX_BLASTS = 16;

interface PopEffect {
  path: Point[];
  center: Point;
  radius: number;
  color: number;
  start: number;
}

interface BlastEffect {
  x: number;
  y: number;
  radius: number;
  start: number;
}

interface ImpactEffect {
  x: number;
  y: number;
  start: number;
  radius: number;
}

export class FxLayer {
  readonly container = new Container();
  private readonly gfx = new Graphics();
  private impact: ImpactEffect | null = null;
  private pops: PopEffect[] = [];
  private blasts: BlastEffect[] = [];
  // True while the Graphics holds geometry from the last draw; lets idle
  // frames skip clear() entirely.
  private drawn = false;

  constructor() {
    this.container.addChild(this.gfx);
  }

  /** Drops every running effect. */
  clear(): void {
    this.impact = null;
    this.pops = [];
    this.blasts = [];
    this.gfx.clear();
    this.drawn = false;
  }

  setImpact(x: number, y: number, radius: number, start: number): void {
    this.impact = { x, y, start, radius };
  }

  /** Bursts a body path (already copied by the caller) into bubbles. */
  addPop(path: Point[], radius: number, color: number, start: number): void {
    let cx = 0;
    let cy = 0;
    for (const p of path) {
      cx += p.x;
      cy += p.y;
    }
    cx /= path.length;
    cy /= path.length;
    this.pops.push({
      path,
      center: { x: cx, y: cy },
      radius,
      color,
      start,
    });
    if (this.pops.length > MAX_POPS) this.pops.splice(0, this.pops.length - MAX_POPS);
  }

  addBlast(x: number, y: number, radius: number, start: number): void {
    this.blasts.push({ x, y, radius, start });
    if (this.blasts.length > MAX_BLASTS) this.blasts.splice(0, this.blasts.length - MAX_BLASTS);
  }

  draw(now: number): void {
    if (!this.impact && this.pops.length === 0 && this.blasts.length === 0) {
      if (this.drawn) {
        this.gfx.clear();
        this.drawn = false;
      }
      return;
    }
    this.gfx.clear();
    this.drawImpact(now);
    this.drawPops(now);
    this.drawBlasts(now);
    this.drawn = true;
  }

  private drawBlasts(now: number): void {
    if (this.blasts.length === 0) return;
    let write = 0;
    for (const blast of this.blasts) {
      const elapsed = now - blast.start;
      if (elapsed >= BLAST_DURATION_MS) continue;
      this.blasts[write++] = blast;
      const t = elapsed / BLAST_DURATION_MS;
      const ease = 1 - (1 - t) * (1 - t);
      const ringR = blast.radius * (0.25 + 0.8 * ease);
      const fade = 1 - t;
      this.gfx.circle(blast.x, blast.y, ringR).stroke({
        width: Math.max(1.5, blast.radius * 0.12 * fade),
        color: 0xffb347,
        alpha: fade * 0.9,
      });
      this.gfx.circle(blast.x, blast.y, ringR * 0.72).stroke({
        width: Math.max(1, blast.radius * 0.065 * fade),
        color: 0xfff0b8,
        alpha: fade * 0.8,
      });
      this.gfx.circle(blast.x, blast.y, ringR * 0.52).fill({
        color: 0xff8a3d,
        alpha: fade * fade * 0.3,
      });
      for (let i = 0; i < 8; i++) {
        const ang = (i / 8) * Math.PI * 2 + 0.35;
        const r0 = blast.radius * (0.28 + 0.72 * ease);
        const r1 = r0 + blast.radius * 0.2 * fade;
        this.gfx
          .moveTo(blast.x + Math.cos(ang) * r0, blast.y + Math.sin(ang) * r0)
          .lineTo(blast.x + Math.cos(ang) * r1, blast.y + Math.sin(ang) * r1)
          .stroke({ width: Math.max(1, blast.radius * 0.035 * fade), color: 0xffd166, alpha: fade * 0.85 });
      }
    }
    this.blasts.length = write;
  }

  private drawPops(now: number): void {
    if (this.pops.length === 0) return;
    let write = 0;
    for (const pop of this.pops) {
      const elapsed = now - pop.start;
      if (elapsed >= POP_DURATION_MS) continue;
      this.pops[write++] = pop;
      const t = elapsed / POP_DURATION_MS;
      const ease = 1 - (1 - t) * (1 - t);
      const fade = 1 - t;
      const r = pop.radius;
      // Expanding pop ring from the body center.
      const ring = r * (0.8 + ease * 4.2);
      this.gfx.circle(pop.center.x, pop.center.y, ring).stroke({
        width: Math.max(1.2, r * 0.4 * fade),
        color: 0xffffff,
        alpha: fade * 0.45,
      });
      this.gfx.circle(pop.center.x, pop.center.y, ring * 0.72).stroke({
        width: Math.max(1, r * 0.22 * fade),
        color: 0xffd166,
        alpha: fade * 0.35,
      });
      // Every body point pops into a colored bubble flying away from the body.
      for (let i = 0; i < pop.path.length; i++) {
        const p = pop.path[i];
        let dx = p.x - pop.center.x;
        let dy = p.y - pop.center.y;
        let len = Math.hypot(dx, dy);
        if (len < 0.001) {
          const a = i * 2.399963;
          dx = Math.cos(a);
          dy = Math.sin(a);
          len = 1;
        } else {
          dx /= len;
          dy /= len;
        }
        const fly = r * (0.35 + ease * (2.0 + (i % 4) * 0.42));
        const x = p.x + dx * fly;
        const y = p.y + dy * fly;
        const chunk = Math.max(1.1, r * (0.82 - t * 0.35) * (0.72 + (i % 3) * 0.14));
        this.gfx.circle(x, y, chunk).fill({ color: pop.color, alpha: fade * 0.85 });
        this.gfx.circle(x, y, chunk * 0.42).fill({ color: 0xffffff, alpha: fade * 0.6 });
      }
    }
    this.pops.length = write;
  }

  private drawImpact(now: number): void {
    if (!this.impact) return;
    const elapsed = now - this.impact.start;
    const t = elapsed / 750;
    if (t >= 1) {
      this.impact = null;
      return;
    }
    const ease = 1 - (1 - t) * (1 - t);
    const r = this.impact.radius;
    for (let i = 0; i < 3; i++) {
      const radius = r * (0.8 + ease * (2.2 + i * 0.8));
      this.gfx.circle(this.impact.x, this.impact.y, radius).stroke({
        width: 3 - i * 0.6,
        color: i === 0 ? 0xffffff : 0xff5f7c,
        alpha: (1 - t) * (0.8 - i * 0.2),
      });
    }
    this.gfx.circle(this.impact.x, this.impact.y, r * (1 + t * 2)).fill({
      color: 0xff5f7c,
      alpha: (1 - t) * 0.16,
    });
    const sparks = 16;
    for (let i = 0; i < sparks; i++) {
      const angle = (i / sparks) * Math.PI * 2 + 0.35;
      const dist = r * (1.2 + ease * (2.2 + (i % 4) * 0.5));
      const px = this.impact.x + Math.cos(angle) * dist;
      const py = this.impact.y + Math.sin(angle) * dist;
      this.gfx.circle(px, py, Math.max(1, r * 0.18 * (1 - t))).fill({
        color: i % 3 === 0 ? 0xffd166 : 0xffffff,
        alpha: 1 - t,
      });
    }
  }
}
