import { Container, Graphics, MeshSimple, Texture } from 'pixi.js';

// Arena floor, radar linework and the red playable-circle border.
//
// The playable circle moves continuously (the server eases it in and out and
// the client smooths it per frame), so nothing here is rebuilt per frame:
// - the background bands/ticks and the border are proportional to the
//   radius, so they are built once at a reference radius and scaled; they
//   are rebuilt only when the scale drifts far enough that the fixed stroke
//   widths would visibly thicken or thin;
// - the red hazard annulus has a fixed outer edge (radar radius), so it is a
//   mesh whose inner ring vertices are rewritten in place.
// This keeps the edge moving every frame at any shrink speed (no stepping)
// without Graphics rebuilds or polygon-with-hole triangulation per frame.

// Rebuild thresholds as scale ratios: tick strokes may drift 5% in width,
// the border strokes 2%.
const BACKGROUND_RESCALE_LIMIT = 1.05;
const BORDER_RESCALE_LIMIT = 1.02;
// Hazard ring resolution: sag between vertices is r*(1-cos(pi/N)), under
// 0.2 units at the largest arena (19200); the border stroke covers it.
const HAZARD_SEGMENTS = 720;
const HAZARD_COLOR = 0xff2646;
const HAZARD_ALPHA = 0.16;

function outsideScale(ratio: number, limit: number): boolean {
  return ratio > limit || ratio < 1 / limit;
}

function makeHazardMesh(): { mesh: MeshSimple; cos: Float32Array; sin: Float32Array } {
  const n = HAZARD_SEGMENTS;
  const cos = new Float32Array(n);
  const sin = new Float32Array(n);
  for (let i = 0; i < n; i++) {
    const a = (i / n) * Math.PI * 2;
    cos[i] = Math.cos(a);
    sin[i] = Math.sin(a);
  }
  // Vertex 2i is on the outer ring, 2i+1 on the inner ring.
  const vertices = new Float32Array(n * 4);
  const uvs = new Float32Array(n * 4);
  const indices = new Uint32Array(n * 6);
  for (let i = 0; i < n; i++) {
    const o0 = 2 * i;
    const i0 = o0 + 1;
    const o1 = (2 * (i + 1)) % (2 * n);
    const i1 = o1 + 1;
    indices.set([o0, i0, o1, o1, i0, i1], i * 6);
  }
  const mesh = new MeshSimple({ texture: Texture.WHITE, vertices, uvs, indices });
  mesh.autoUpdate = false;
  mesh.tint = HAZARD_COLOR;
  mesh.alpha = HAZARD_ALPHA;
  mesh.visible = false;
  return { mesh, cos, sin };
}

// Rotating radar sweep: visible in the arena and mirrored on the minimap.
const RADAR_SWEEP_SPEED = (Math.PI * 2) / 20000; // radians per millisecond (20 s per turn)
export const RADAR_SWEEP_TRAIL = 0.62; // trailing wedge width in radians

export function radarSweepAngle(now: number): number {
  return (now * RADAR_SWEEP_SPEED) % (Math.PI * 2);
}

export class ArenaBackdrop {
  /** Depth bands and resize ticks, below everything else (scaled, see top). */
  readonly background = new Graphics();
  /**
   * Radar linework and sweep. Both are drawn within the radar radius, so no
   * mask is needed (a mask would cost a stencil push/pop every frame, R20).
   */
  readonly decor = new Container();
  /** Semi-transparent red tint outside the playable zone (radar shows through). */
  readonly hazard: MeshSimple;
  /** Playable-circle border, drawn above snakes and effects (scaled, see top). */
  readonly border = new Graphics();
  private readonly radar = new Graphics();
  private readonly sweep = new Graphics();
  private readonly hazardCos: Float32Array;
  private readonly hazardSin: Float32Array;
  private radarRadius = 0;
  private hazardOuter = 0;
  private hazardInner = 0;
  private backgroundRef = 0;
  private borderRef = 0;

  constructor() {
    this.decor.addChild(this.radar, this.sweep);
    const hazard = makeHazardMesh();
    this.hazard = hazard.mesh;
    this.hazardCos = hazard.cos;
    this.hazardSin = hazard.sin;
  }

  /** Full redraw for a new arena (Welcome). */
  draw(radius: number, arenaRadius: number | undefined): void {
    const radarRadius = arenaRadius ?? radius;
    if (this.radarRadius !== radarRadius) {
      this.radarRadius = radarRadius;
      this.buildRadar(radarRadius);
    }
    this.buildBackground(radius);
    this.buildBorder(radius);
    this.hazardInner = 0;
    this.updateHazard(radius);
  }

  /**
   * Follows the smoothed playable radius; called every frame while it moves.
   * Usually only sets two scales and rewrites the hazard's inner ring.
   */
  resize(radius: number, arenaRadius: number | undefined): void {
    if (arenaRadius !== undefined && arenaRadius !== this.radarRadius) {
      this.draw(radius, arenaRadius);
      return;
    }
    if (outsideScale(radius / this.backgroundRef, BACKGROUND_RESCALE_LIMIT)) {
      this.buildBackground(radius);
    } else {
      this.background.scale.set(radius / this.backgroundRef);
    }
    if (outsideScale(radius / this.borderRef, BORDER_RESCALE_LIMIT)) {
      this.buildBorder(radius);
    } else {
      this.border.scale.set(radius / this.borderRef);
    }
    this.updateHazard(radius);
  }

  updateSweep(now: number): void {
    this.sweep.rotation = radarSweepAngle(now);
  }

  private buildBackground(radius: number): void {
    const g = this.background;
    g.clear();
    g.scale.set(1);
    this.backgroundRef = radius;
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
    // The radar map stays visible beyond the playable-zone border; the red
    // hazard annulus is drawn on top of it, below the snakes.
  }

  /** Rewrites the hazard annulus between the playable and radar radii. */
  private updateHazard(radius: number): void {
    const outer = this.radarRadius;
    const mesh = this.hazard;
    if (!(outer > radius)) {
      mesh.visible = false;
      return;
    }
    mesh.visible = true;
    if (outer === this.hazardOuter && radius === this.hazardInner) return;
    const v = mesh.vertices;
    const cos = this.hazardCos;
    const sin = this.hazardSin;
    const writeOuter = outer !== this.hazardOuter;
    for (let i = 0; i < HAZARD_SEGMENTS; i++) {
      const o = i * 4;
      if (writeOuter) {
        v[o] = cos[i] * outer;
        v[o + 1] = sin[i] * outer;
      }
      v[o + 2] = cos[i] * radius;
      v[o + 3] = sin[i] * radius;
    }
    this.hazardOuter = outer;
    this.hazardInner = radius;
    mesh.geometry.getBuffer('aPosition').update();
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

  private buildBorder(radius: number): void {
    const g = this.border;
    g.clear();
    g.scale.set(1);
    this.borderRef = radius;
    g.circle(0, 0, radius).stroke({ width: 18, color: 0xff4f6d, alpha: 0.1 });
    g.circle(0, 0, radius).stroke({ width: 5, color: 0xff5f7c, alpha: 0.65 });
    g.circle(0, 0, radius).stroke({ width: 1.5, color: 0xffc2cc, alpha: 0.55 });
  }
}
