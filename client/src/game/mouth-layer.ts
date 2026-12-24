import { Container, Graphics, Rectangle, Sprite, Texture } from 'pixi.js';
import type { MouthState, Point, Welcome } from '../net/protocol';
import { snakeRadius } from '../net/constants';
import {
  MOUTH_APPEAR_MS,
  mouthAppearScale,
  mouthDisappearFactor,
  mouthDisappearFinished,
  mouthIdleChewDelay,
} from './mouth-animation';
import { MOUTH_FRAME_COUNT, packMouthAtlas } from './mouth-atlas';
import { mouthCoveredByBodies, occludedMouthAlpha, type MouthCoverBody } from './mouth-cover';
import { seed01, type ViewRect } from './util';

// Stationary ground mouths: warning ripples, a subtly swaying idle mouth, and
// a fast chewing animation triggered when the server's chew sequence changes.

const MOUTH_MASS = 5000;
// Must match mouthRadiusScale in server/internal/game/mouths.go.
const MOUTH_SIZE_SCALE = 0.5;
const MOUTH_CHEW_MS = 1350;
const MOUTH_WARNING_SECONDS = 5;
// The mouth artwork's outer lip is a ~84px radius circle inside the 192px
// frame; scaling by mouthRadius/84 makes the visual match the server hitbox.
const MOUTH_TEXTURE_RADIUS = 84;
const MOUTH_SWAY_RADIANS = 0.055;

interface MouthVisual {
  id: number;
  x: number;
  y: number;
  warning: boolean;
  warnStartMs: number;
  appearStartMs: number;
  disappearing: boolean;
  disappearStartMs: number;
  chewSeq: number;
  chewStartMs: number;
  idleChewAtMs: number;
  idleChewDone: boolean;
  phase: number;
  sprite: Sprite | null;
  overlaySprite: Sprite | null;
  seenGen: number;
}

export type MouthSoundKind = 'kill' | 'idle' | 'appear' | 'disappear';
export type MouthSoundListener = (x: number, y: number, kind: MouthSoundKind) => void;

// Used only as a fallback when a server snapshot reports no active time.
const MOUTH_DEFAULT_ACTIVE_MS = 22500;

function pointSegmentDistance(px: number, py: number, x1: number, y1: number, x2: number, y2: number): number {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const len2 = dx * dx + dy * dy;
  let t = len2 > 1e-9 ? ((px - x1) * dx + (py - y1) * dy) / len2 : 0;
  t = Math.max(0, Math.min(1, t));
  return Math.hypot(px - (x1 + dx * t), py - (y1 + dy * t));
}

async function loadImage(src: string): Promise<HTMLImageElement> {
  const img = new Image();
  img.src = src;
  await img.decode();
  return img;
}

function imagePixels(img: HTMLImageElement): Uint8ClampedArray | null {
  const canvas = document.createElement('canvas');
  canvas.width = img.naturalWidth;
  canvas.height = img.naturalHeight;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  if (!ctx) return null;
  ctx.drawImage(img, 0, 0);
  return ctx.getImageData(0, 0, canvas.width, canvas.height).data;
}

/** Loads the JPEG + alpha-mask sheet and slices one atlas texture into frames. */
async function loadMouthFrames(): Promise<Texture[]> {
  let color: HTMLImageElement;
  let mask: HTMLImageElement;
  try {
    [color, mask] = await Promise.all([loadImage('/mouths/mouth-chew.jpg'), loadImage('/mouths/mouth-chew-alpha.png')]);
  } catch {
    return [];
  }
  const w = color.naturalWidth;
  const h = color.naturalHeight;
  if (mask.naturalWidth !== w || mask.naturalHeight !== h) return [];
  const colorPx = imagePixels(color);
  const maskPx = imagePixels(mask);
  if (!colorPx || !maskPx) return [];
  const atlas = packMouthAtlas(colorPx, maskPx, w, h);
  if (!atlas) return [];
  const canvas = document.createElement('canvas');
  canvas.width = atlas.width;
  canvas.height = atlas.height;
  const ctx = canvas.getContext('2d');
  if (!ctx) return [];
  ctx.putImageData(new ImageData(atlas.data, atlas.width, atlas.height), 0, 0);
  const source = Texture.from(canvas).source;
  return atlas.frames.map(
    (f) => new Texture({ source, frame: new Rectangle(f.x, f.y, f.width, f.height) }),
  );
}

export class MouthLayer {
  /** Ground layer inserted beneath food and snakes. */
  readonly container = new Container();
  /** Indicator layer above snakes for mouths completely covered by bodies. */
  readonly overlay = new Container();
  private readonly warningGfx = new Graphics();
  private readonly overlayGfx = new Graphics();
  private frames: Texture[] = [];
  private visuals = new Map<number, MouthVisual>();
  private generation = 0;
  private mouthRadius = 40;
  private warningDrawn = false;
  private overlayDrawn = false;
  private synced = false;
  private readonly onSound: MouthSoundListener | undefined;

  constructor(onSound?: MouthSoundListener) {
    this.onSound = onSound;
    this.container.addChild(this.warningGfx);
    this.overlay.addChild(this.overlayGfx);
  }

  /** Visual radius in world units (matches the server hitbox). */
  get radius(): number {
    return this.mouthRadius;
  }

  /**
   * Loads the chewing sprite sheet. The game does not wait for it (~330 KB):
   * until it arrives active mouths are simply not drawn, and the ones already
   * known get their sprite on the next frame.
   */
  async init(): Promise<void> {
    try {
      this.frames = await loadMouthFrames();
    } catch {
      // No sheet: warnings still show, active mouths stay invisible.
    }
  }

  setWelcome(welcome: Welcome): void {
    this.mouthRadius = snakeRadius(welcome.radiusBase, welcome.radiusScale, MOUTH_MASS) * MOUTH_SIZE_SCALE;
  }

  clear(): void {
    for (const v of this.visuals.values()) this.destroySprite(v);
    this.visuals.clear();
    this.warningGfx.clear();
    this.overlayGfx.clear();
    this.warningDrawn = false;
    this.overlayDrawn = false;
    this.synced = false;
  }

  private ensureSprite(v: MouthVisual): void {
    if (!v.sprite && this.frames.length > 0) {
      const sprite = new Sprite(this.frames[0]);
      sprite.anchor.set(0.5);
      sprite.position.set(v.x, v.y);
      this.container.addChild(sprite);
      v.sprite = sprite;
    }
    if (!v.overlaySprite && this.frames.length > 0) {
      const overlaySprite = new Sprite(this.frames[0]);
      overlaySprite.anchor.set(0.5);
      overlaySprite.position.set(v.x, v.y);
      overlaySprite.visible = false;
      this.overlay.addChild(overlaySprite);
      v.overlaySprite = overlaySprite;
    }
  }

  private destroySprite(v: MouthVisual): void {
    v.sprite?.destroy();
    v.sprite = null;
    v.overlaySprite?.destroy();
    v.overlaySprite = null;
  }

  /**
   * Applies the snapshot's expanded mouth table. The server sends only the
   * mouths near this player: `leftView` lists those that went out of view
   * (dropped without the disappear animation and sound), and a mouth flagged
   * `entered` came into view mid-phase (shown as is, without appearing).
   * Anything else missing from the table was really removed.
   */
  apply(mouths: MouthState[], now: number, leftView: readonly number[] = []): void {
    const initialSync = !this.synced;
    this.synced = true;
    const gen = ++this.generation;
    for (const id of leftView) {
      const v = this.visuals.get(id);
      if (!v) continue;
      this.destroySprite(v);
      this.visuals.delete(id);
    }
    for (const m of mouths) {
      let v = this.visuals.get(m.id);
      if (!v) {
        const elapsed = m.warning ? Math.max(0, Math.min(MOUTH_WARNING_SECONDS, MOUTH_WARNING_SECONDS - m.remaining)) : 0;
        const warnStartMs = now - elapsed * 1000;
        const activeRemainingMs = m.remaining > 0 ? m.remaining * 1000 : MOUTH_DEFAULT_ACTIVE_MS;
        v = {
          id: m.id,
          x: m.x,
          y: m.y,
          warning: m.warning,
          warnStartMs,
          // An active mouth that only came into view is already full size.
          appearStartMs: m.warning ? warnStartMs : m.entered ? now - MOUTH_APPEAR_MS : now,
          disappearing: false,
          disappearStartMs: 0,
          chewSeq: m.chewSeq,
          chewStartMs: 0,
          idleChewAtMs: m.warning ? 0 : now + mouthIdleChewDelay(activeRemainingMs, m.id),
          idleChewDone: false,
          phase: seed01(m.id, 73) * Math.PI * 2,
          sprite: null,
          overlaySprite: null,
          seenGen: gen,
        };
        this.visuals.set(m.id, v);
        if (!v.warning) {
          this.ensureSprite(v);
          if (!initialSync && !m.entered) this.onSound?.(v.x, v.y, 'appear');
        }
        continue;
      }
      v.seenGen = gen;
      if (v.disappearing) {
        v.disappearing = false;
        v.disappearStartMs = 0;
      }
      const moved = Math.abs(v.x - m.x) > 1e-3 || Math.abs(v.y - m.y) > 1e-3;
      const switched = v.warning !== m.warning;
      if (moved || switched) {
        const wasWarning = v.warning;
        v.x = m.x;
        v.y = m.y;
        v.warning = m.warning;
        if (m.warning) {
          this.destroySprite(v);
          const elapsed = Math.max(0, Math.min(MOUTH_WARNING_SECONDS, MOUTH_WARNING_SECONDS - m.remaining));
          v.warnStartMs = now - elapsed * 1000;
          v.appearStartMs = v.warnStartMs;
          v.chewStartMs = 0;
          v.idleChewAtMs = 0;
          v.idleChewDone = false;
        } else if (wasWarning || !v.sprite) {
          this.ensureSprite(v);
          if (wasWarning) {
            const activeRemainingMs = m.remaining > 0 ? m.remaining * 1000 : MOUTH_DEFAULT_ACTIVE_MS;
            v.appearStartMs = now;
            v.chewStartMs = 0;
            v.idleChewAtMs = now + mouthIdleChewDelay(activeRemainingMs, v.id);
            v.idleChewDone = false;
            this.onSound?.(v.x, v.y, 'appear');
          }
        }
      }
      if (m.chewSeq !== v.chewSeq) {
        v.chewSeq = m.chewSeq;
        if (!v.warning) {
          v.chewStartMs = now;
          this.onSound?.(v.x, v.y, 'kill');
        }
      }
    }
    // Keep missing mouths around briefly so the active sprite can collapse
    // smoothly into its center instead of vanishing on a snapshot boundary.
    for (const v of this.visuals.values()) {
      if (v.seenGen === gen || v.disappearing) continue;
      v.disappearing = true;
      v.disappearStartMs = now;
      if (!v.warning) this.onSound?.(v.x, v.y, 'disappear');
    }
  }

  /**
   * Locally plays the chewing animation on the mouth that swallowed the local
   * player. Dead players receive no more snapshots, so without this the victim
   * would never see the bite.
   */
  chewNearest(points: Point[], snakeRadius: number, now: number): boolean {
    if (points.length === 0) return false;
    const maxDist = this.mouthRadius + snakeRadius + 140;
    const distanceTo = (v: MouthVisual): number => {
      let best = Number.POSITIVE_INFINITY;
      if (points.length === 1) {
        best = Math.hypot(v.x - points[0].x, v.y - points[0].y);
      } else {
        for (let i = 1; i < points.length; i++) {
          const d = pointSegmentDistance(v.x, v.y, points[i - 1].x, points[i - 1].y, points[i].x, points[i].y);
          if (d < best) best = d;
        }
      }
      return best;
    };
    let active: { v: MouthVisual; d: number } | null = null;
    let anyVisual: { v: MouthVisual; d: number } | null = null;
    for (const v of this.visuals.values()) {
      if (v.disappearing) continue;
      const d = distanceTo(v);
      if (!anyVisual || d < anyVisual.d) anyVisual = { v, d };
      if (!v.warning && (!active || d < active.d)) active = { v, d };
    }
    const target = active && active.d <= maxDist ? active.v : anyVisual && anyVisual.d <= maxDist ? anyVisual.v : null;
    if (!target) return false;
    if (target.warning) {
      // The killing activation can arrive between snapshots; promote the
      // warning visual locally so the bite still has a mouth to animate.
      target.warning = false;
      this.ensureSprite(target);
      target.appearStartMs = now - 1000;
    }
    target.chewStartMs = now;
    target.idleChewDone = true;
    return true;
  }

  /**
   * Advances warning ripples, idle sway and chewing animations. Mouths
   * outside `view` (the camera rect with its culling margin) keep their
   * timers and sounds but are not drawn. When a mouth is completely covered
   * by snake bodies, it gets a pulsing marker and a translucent overlay copy
   * above the snake layer so the player can still see where it is.
   */
  animate(now: number, view?: ViewRect, bodies: readonly MouthCoverBody[] = []): void {
    let drewWarning = false;
    let drewOverlay = false;
    const pad = this.mouthRadius * 2;
    for (const [id, v] of this.visuals) {
      if (v.disappearing && mouthDisappearFinished(now, v.disappearStartMs)) {
        this.destroySprite(v);
        this.visuals.delete(id);
        continue;
      }
      const disappearFactor = v.disappearing ? mouthDisappearFactor(now, v.disappearStartMs) : 1;
      const lifeScale = mouthAppearScale(now, v.appearStartMs) * disappearFactor;
      const onScreen =
        !view ||
        (v.x >= view.minX - pad && v.x <= view.maxX + pad && v.y >= view.minY - pad && v.y <= view.maxY + pad);
      const covered =
        !v.disappearing &&
        lifeScale > 0.001 &&
        onScreen &&
        mouthCoveredByBodies(v.x, v.y, this.mouthRadius * lifeScale, bodies);
      const overlayAlpha = covered ? occludedMouthAlpha(now, v.phase) : 0;
      if (v.warning) {
        if (!onScreen) continue;
        if (!drewWarning) {
          this.warningGfx.clear();
          drewWarning = true;
        }
        this.drawWarning(v, now, lifeScale);
        if (covered && overlayAlpha > 0.005) {
          if (!drewOverlay) {
            this.overlayGfx.clear();
            drewOverlay = true;
          }
          this.drawOccludedMarker(v, lifeScale, overlayAlpha);
        }
        continue;
      }
      // Mouths that turned active before the sprite sheet loaded.
      if (!v.sprite && !v.disappearing) this.ensureSprite(v);
      const sprite = v.sprite;
      if (!sprite || this.frames.length === 0) continue;
      if (!v.disappearing && !v.idleChewDone && v.idleChewAtMs > 0 && now >= v.idleChewAtMs) {
        const sinceChew = v.chewStartMs > 0 ? now - v.chewStartMs : Number.POSITIVE_INFINITY;
        if (sinceChew >= MOUTH_CHEW_MS) {
          v.idleChewDone = true;
          v.chewStartMs = now;
          this.onSound?.(v.x, v.y, 'idle');
        } else {
          // Let an actual feeding chew finish first, then play the idle one.
          v.idleChewAtMs = v.chewStartMs + MOUTH_CHEW_MS;
        }
      }
      if (!onScreen) {
        sprite.visible = false;
        if (v.overlaySprite) v.overlaySprite.visible = false;
        continue;
      }
      const baseScale = this.mouthRadius / MOUTH_TEXTURE_RADIUS;
      const t = now * 0.001;
      let frame = 0;
      let sx = 1;
      let sy = 1;
      let rotation = Math.sin(t * 1.55 + v.phase) * MOUTH_SWAY_RADIANS;
      const sinceChew = v.chewStartMs > 0 ? now - v.chewStartMs : -1;
      if (sinceChew >= 0 && sinceChew < MOUTH_CHEW_MS) {
        frame = Math.min(
          MOUTH_FRAME_COUNT - 1,
          Math.floor((sinceChew / MOUTH_CHEW_MS) * MOUTH_FRAME_COUNT),
        );
        rotation += Math.sin(sinceChew * 0.045) * 0.025;
        const pulse = 1 + 0.04 * Math.sin((sinceChew / MOUTH_CHEW_MS) * Math.PI * 4);
        sx *= pulse;
        sy *= pulse;
      } else {
        if (v.chewStartMs > 0) v.chewStartMs = 0;
        const breath = 1 + 0.018 * Math.sin(t * 1.1 + v.phase * 1.7);
        sx *= breath;
        sy *= breath;
      }
      const scale = Math.max(0, lifeScale);
      const visible = scale > 0.001;
      sprite.visible = visible;
      sprite.texture = this.frames[frame];
      sprite.position.set(v.x, v.y);
      sprite.rotation = rotation;
      sprite.scale.set(baseScale * sx * scale, baseScale * sy * scale);
      if (v.overlaySprite) {
        if (covered && visible && overlayAlpha > 0.005) {
          v.overlaySprite.visible = true;
          v.overlaySprite.alpha = overlayAlpha;
          v.overlaySprite.texture = this.frames[frame];
          v.overlaySprite.position.set(v.x, v.y);
          v.overlaySprite.rotation = rotation;
          v.overlaySprite.scale.set(baseScale * sx * scale, baseScale * sy * scale);
        } else {
          v.overlaySprite.visible = false;
        }
      }
      if (covered && overlayAlpha > 0.005) {
        if (!drewOverlay) {
          this.overlayGfx.clear();
          drewOverlay = true;
        }
        this.drawOccludedMarker(v, lifeScale, overlayAlpha);
      }
    }
    if (!drewWarning && this.warningDrawn) {
      this.warningGfx.clear();
      this.warningDrawn = false;
    } else if (drewWarning) {
      this.warningDrawn = true;
    }
    if (!drewOverlay && this.overlayDrawn) {
      this.overlayGfx.clear();
      this.overlayDrawn = false;
    } else if (drewOverlay) {
      this.overlayDrawn = true;
    }
  }

  /** Faint flickering marker for a mouth hidden completely under bodies. */
  private drawOccludedMarker(v: MouthVisual, lifeScale: number, alpha: number): void {
    if (lifeScale <= 0.001 || alpha <= 0.005) return;
    const g = this.overlayGfx;
    const radius = this.mouthRadius * lifeScale;
    g.circle(v.x, v.y, radius * 1.08).stroke({
      width: Math.max(0.8, 3.2 * lifeScale),
      color: 0xff4a60,
      alpha,
    });
    g.circle(v.x, v.y, radius * 0.94).stroke({
      width: Math.max(0.5, 1.5 * lifeScale),
      color: 0xffd166,
      alpha: alpha * 0.45,
    });
  }

  private drawWarning(v: MouthVisual, now: number, lifeScale: number): void {
    if (lifeScale <= 0.001) return;
    const g = this.warningGfx;
    const radius = this.mouthRadius * lifeScale;
    const duration = MOUTH_WARNING_SECONDS * 1000;
    const progress = Math.max(0, Math.min(1, (now - v.warnStartMs) / duration));
    const pulse = 0.5 + 0.5 * Math.sin(now * 0.009 + v.phase);

    // A stable footprint ring shows the exact danger spot while the waves
    // expand around it.
    g.circle(v.x, v.y, radius * 0.92).stroke({
      width: Math.max(0.4, 3 * lifeScale),
      color: 0xff3b55,
      alpha: (0.22 + 0.18 * pulse) * lifeScale,
    });
    g.circle(v.x, v.y, radius * 0.28).fill({
      color: 0xff3b55,
      alpha: (0.08 + 0.12 * pulse) * lifeScale,
    });

    const waves = 4;
    const waveLife = 0.34;
    for (let i = 0; i < waves; i++) {
      const spawn = (i / waves) * 0.78;
      const age = progress - spawn;
      if (age <= 0 || age >= waveLife) continue;
      const u = age / waveLife;
      const ease = 1 - (1 - u) * (1 - u);
      const rr = radius * (0.18 + 1.55 * ease);
      const alpha = (1 - u) * (0.75 - 0.1 * i) * lifeScale;
      g.circle(v.x, v.y, rr).stroke({
        width: Math.max(0.4, (5 * (1 - u) + 1.5) * lifeScale),
        color: 0xff4a60,
        alpha,
      });
      if (i % 2 === 0) {
        g.circle(v.x, v.y, rr * 0.72).stroke({
          width: Math.max(0.3, 2 * lifeScale),
          color: 0xff8a98,
          alpha: alpha * 0.55,
        });
      }
    }
  }
}
