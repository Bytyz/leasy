import { Container, Sprite, Texture } from 'pixi.js';
import { ORB_RADIUS, OrbType } from '../net/constants.ts';
import type { OrbState } from '../net/protocol';
import { createOrbGlowTexture, createOrbTexture, ORB_TYPE_COUNT } from './textures';
import { seed01 } from './util';

// Bonus orbs: emoji sprites (plus a flickering glow for most types) moving
// along the server velocity between snapshots.

// The 192px texture keeps the emoji at the same world size as a 96px glyph
// scaled by 15/64.
const ORB_SCALE = ORB_RADIUS / 64;
// Orbs rock +-15 degrees around their heading.
const ORB_WOBBLE_RADIANS = (15 * Math.PI) / 180;
// Reverse and magnet orbs also spin continuously around their own center.
const ORB_SPIN_SPEED = 1.8; // rad/s
// Orbs move up to 300 units/s while snapshots arrive at 10 Hz. Render them at
// the extrapolated current server position (using the velocity sent in the
// snapshot) so visual contact with the head matches the server's edge-to-edge
// orb collision instead of lagging behind by a whole snapshot interval.
const ORB_EXTRAPOLATION_MAX_MS = 220;
const ORB_CORRECTION_RATE = 30; // 1/s, decay of snapshot correction offsets

interface OrbVisual {
  id: number;
  type: number;
  sprite: Sprite;
  glow: Sprite | null;
  x: number;
  y: number;
  targetX: number;
  targetY: number;
  vx: number;
  vy: number;
  /** Local arrival time of the snapshot this orb state came from. */
  arrivalMs: number;
  /** Smoothing offset used to keep snapshot corrections visually continuous. */
  offsetX: number;
  offsetY: number;
  phase: number;
  /** Remaining bomb arming time; bombs blink transparent and are harmless. */
  armRemainingMs: number;
  /** Snapshot generation that last listed this orb. */
  seenGen: number;
}

function orbHorizonSeconds(elapsedMs: number, roundTripMs: number): number {
  // The snapshot was generated one-way latency before it arrived.
  const oneWay = Math.min(0.15, Math.max(0, roundTripMs) / 2000);
  return Math.min(
    ORB_EXTRAPOLATION_MAX_MS / 1000,
    Math.max(0, elapsedMs) / 1000 + oneWay,
  );
}

export class OrbLayer {
  /** Glow halos; added to the world beneath `container`. */
  readonly glowContainer = new Container();
  readonly container = new Container();
  private readonly textures = new Map<number, Texture>();
  private readonly glowTextures = new Map<number, Texture>();
  private readonly visuals = new Map<number, OrbVisual>();
  private generation = 0;

  /** Bakes the orb textures; call once the renderer is up. */
  init(): void {
    for (let type = 0; type < ORB_TYPE_COUNT; type++) {
      this.textures.set(type, createOrbTexture(type));
      if (type !== 0) this.glowTextures.set(type, createOrbGlowTexture(type));
    }
  }

  /** Orb picture texture for `type` (falls back to the bomb). */
  texture(type: number): Texture | undefined {
    return this.textures.get(type) ?? this.textures.get(0);
  }

  clear(): void {
    for (const visual of this.visuals.values()) {
      visual.sprite.destroy();
      visual.glow?.destroy();
    }
    this.visuals.clear();
  }

  private makeGlow(type: number, x: number, y: number): Sprite | null {
    const texture = this.glowTextures.get(type);
    if (!texture) return null;
    const glow = new Sprite(texture);
    glow.anchor.set(0.5);
    glow.position.set(x, y);
    glow.scale.set(ORB_SCALE);
    glow.alpha = 0.6;
    // Glow lives beneath the picture in its own top-level layer above snakes.
    this.glowContainer.addChild(glow);
    return glow;
  }

  /** Applies the orb list of one snapshot; orbs missing from it are removed. */
  apply(orbs: OrbState[], now: number, roundTripMs: number): void {
    const gen = ++this.generation;
    for (const orb of orbs) {
      const texture = this.textures.get(orb.type) ?? this.textures.get(0);
      let visual = this.visuals.get(orb.id);
      if (!visual) {
        if (!texture) continue;
        const sprite = new Sprite(texture);
        sprite.anchor.set(0.5);
        sprite.scale.set(ORB_SCALE);
        sprite.position.set(orb.x, orb.y);
        this.container.addChild(sprite);
        const glow = orb.type !== 0 ? this.makeGlow(orb.type, orb.x, orb.y) : null;
        const lead = orbHorizonSeconds(0, roundTripMs);
        visual = {
          id: orb.id,
          type: orb.type,
          sprite,
          glow,
          x: orb.x,
          y: orb.y,
          targetX: orb.x,
          targetY: orb.y,
          vx: orb.vx,
          vy: orb.vy,
          arrivalMs: now,
          // Start exactly at the snapshotted point, then glide onto the
          // extrapolated server-time trajectory instead of jumping ahead.
          offsetX: -orb.vx * lead,
          offsetY: -orb.vy * lead,
          phase: seed01(orb.id, 31) * Math.PI * 2,
          armRemainingMs: orb.armRemaining * 1000,
          seenGen: gen,
        };
        this.visuals.set(orb.id, visual);
      } else {
        if (visual.type !== orb.type && texture) {
          visual.type = orb.type;
          visual.sprite.texture = texture;
          visual.armRemainingMs = orb.armRemaining * 1000;
          if (orb.type === OrbType.bomb && visual.glow) {
            visual.glow.destroy();
            visual.glow = null;
          } else if (orb.type !== 0 && !visual.glow) {
            visual.glow = this.makeGlow(orb.type, orb.x, orb.y);
          } else if (visual.glow) {
            visual.glow.texture = this.glowTextures.get(orb.type) ?? visual.glow.texture;
          }
        }
        visual.seenGen = gen;
        visual.targetX = orb.x;
        visual.targetY = orb.y;
        visual.vx = orb.vx;
        visual.vy = orb.vy;
        visual.arrivalMs = now;
        const lead = orbHorizonSeconds(0, roundTripMs);
        // Continue from the currently rendered point and decay this offset
        // smoothly, so the new prediction never makes the orb jump.
        visual.offsetX = visual.x - (orb.x + orb.vx * lead);
        visual.offsetY = visual.y - (orb.y + orb.vy * lead);
      }
    }
    for (const [id, visual] of this.visuals) {
      if (visual.seenGen !== gen) {
        visual.sprite.destroy();
        visual.glow?.destroy();
        this.visuals.delete(id);
      }
    }
  }

  animate(now: number, dt: number, playRadius: number, roundTripMs: number): void {
    if (this.visuals.size === 0) return;
    const correction = Math.exp(-dt * ORB_CORRECTION_RATE);
    const t = now * 0.001;
    const limit = Math.max(0, playRadius - ORB_RADIUS);
    const limit2 = limit * limit;
    for (const visual of this.visuals.values()) {
      visual.offsetX *= correction;
      visual.offsetY *= correction;
      const horizon = orbHorizonSeconds(now - visual.arrivalMs, roundTripMs);
      let x = visual.targetX + visual.vx * horizon + visual.offsetX;
      let y = visual.targetY + visual.vy * horizon + visual.offsetY;
      if (limit2 > 0) {
        const d2 = x * x + y * y;
        if (d2 > limit2) {
          const scale = limit / Math.sqrt(d2);
          x *= scale;
          y *= scale;
        }
      }
      visual.x = x;
      visual.y = y;
      const isBomb = visual.type === OrbType.bomb;
      const arming = visual.armRemainingMs > 0;
      if (arming) visual.armRemainingMs = Math.max(0, visual.armRemainingMs - dt * 1000);
      // Bomb: sharp red blink so the emoji itself stands out while flying.
      const wave = isBomb && !arming ? 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.3 + visual.phase) : 0;
      const flash = wave * wave;
      // Every emoji gently pulses and rocks side to side.
      const pulse = 1 + 0.06 * Math.sin(t * 4.1 + visual.phase) + (isBomb && !arming ? 0.12 * flash : 0);
      const wobble = Math.sin(t * 3.2 + visual.phase * 1.3) * ORB_WOBBLE_RADIANS;
      const spins = visual.type === OrbType.reverse || visual.type === OrbType.magnet;
      let rotation = wobble;
      if (spins) {
        const dir = visual.type === OrbType.reverse ? -1 : 1;
        rotation += dir * t * ORB_SPIN_SPEED + visual.phase;
      }
      visual.sprite.position.set(x, y);
      visual.sprite.scale.set(ORB_SCALE * pulse);
      visual.sprite.rotation = rotation;
      if (isBomb) {
        if (arming) {
          const blink = 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.8 + visual.phase);
          visual.sprite.alpha = 0.25 + 0.75 * blink;
          if (visual.sprite.tint !== 0xffffff) visual.sprite.tint = 0xffffff;
        } else {
          visual.sprite.alpha = 1;
          const gb = Math.round(255 - 170 * flash);
          visual.sprite.tint = (255 << 16) | (gb << 8) | gb;
        }
      } else {
        if (visual.sprite.tint !== 0xffffff) visual.sprite.tint = 0xffffff;
        const blink = 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.8 + visual.phase);
        visual.sprite.alpha = arming ? 0.25 + 0.75 * blink : 1;
        if (visual.glow) {
          // Speed/slow: lamp-like brightness flicker on a fixed soft halo,
          // without changing its size or showing an emoji silhouette. During
          // arming the halo fades with the transparent blink too.
          const gw = 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.4 + visual.phase);
          const gp = Math.pow(gw, 1.6);
          visual.glow.position.set(x, y);
          visual.glow.scale.set(ORB_SCALE);
          visual.glow.alpha = (0.16 + 0.84 * gp) * (arming ? blink : 1);
        }
      }
    }
  }
}
