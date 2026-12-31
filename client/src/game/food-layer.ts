import { Container, Sprite, Texture } from 'pixi.js';
import { EAT_MOUTH_FACTOR, ORB_MAGNET_RADIUS, foodRadiusForValue } from '../net/constants.ts';
import type { Snapshot } from '../net/protocol';
import { FOOD_COLORS, foodDisplayColor } from './config';
import type { PredictedSnake } from './predicted';
import { EYE_FORWARD_FACTOR } from './ribbon';
import { createFoodGlintTexture, createFoodTexture, FOOD_GLINT_TEXTURE_SIZE, FOOD_TEXTURE_SIZE } from './textures';
import { pointInView, seed01, type ViewRect } from './util';

// Food pellets: snapshot diff, per-pellet idle animation, the optimistic eat
// scan around the local head and the suction/fade-out effects.

const MAGNET_RADIUS = ORB_MAGNET_RADIUS;
const MAGNET_RADIUS_SQ = MAGNET_RADIUS * MAGNET_RADIUS;
// Removed/expired pellets fade their opacity to zero before disposal.
const FOOD_FADE_MS = 420;
// Visual suction starts this far (world units) beyond normal eat reach so the
// pellet visibly flies into the mouth instead of vanishing under the head.
const FOOD_MAGNET_MARGIN = 46;
// Tolerance for matching a removed pellet to the magnet that consumed it
// (server consumption uses the authoritative head; the local head is predicted).
const MAGNET_VISUAL_MARGIN = 60;
const NO_MAGNET_SOURCE = -2;
const LOCAL_MAGNET_SOURCE = -1;
// Detached sprite + glint pairs kept for reuse (a food reset can drop and
// re-add ~1000 pellets at once).
const FOOD_POOL_MAX = 2048;

// Visual diameter is linear in the reward (raw value * 10 = displayed score
// units): 1 point -> 5.9 px, 5 points -> 9.5 px, 50 points -> 50 px. No
// jitter or per-kind multipliers so equal rewards always look equal.
function foodVisualDiameter(value: number): number {
  return Math.min(50, 5 + 9 * Math.max(0.1, value));
}

interface FoodVisual {
  id: number;
  sprite: Sprite;
  glint: Sprite;
  /** Reward value (fixed for the pellet's lifetime). */
  value: number;
  /** Local time of the last eat request for this pellet; 0 = none pending. */
  eatRequestedAt: number;
  /** Skipped by the last animate() pass because it was off-screen. */
  culled: boolean;
  glintBaseScale: number;
  glintSpeed: number;
  glintPhase: number;
  glintSpin: number;
  glintSpinPhase: number;
  baseX: number;
  baseY: number;
  baseScale: number;
  tintR: number;
  tintG: number;
  tintB: number;
  orbitRadius: number;
  orbitSpeed: number;
  orbitPhase: number;
  wobbleSpeed: number;
  wobblePhase: number;
  twinkleSpeed: number;
  twinklePhase: number;
  spinSpeed: number;
  spinPhase: number;
  collecting: boolean;
  /** Server already removed it; disposed once the suction finishes. */
  removed: boolean;
  /** null = pulled to the local snake, otherwise the remote collector's id. */
  collectTargetId: number | null;
  collectStart: number;
  collectDuration: number;
  collectFromX: number;
  collectFromY: number;
  /** Fallback destination if the collecting snake is no longer available. */
  collectToX: number;
  collectToY: number;
  collectScale: number;
  fadeStart: number;
  fadeDuration: number;
  fadeGlintAlpha: number;
}

interface PooledPair {
  sprite: Sprite;
  glint: Sprite;
}

export class FoodLayer {
  readonly container = new Container();
  // Additive glints live on their own layer so all normal-blended pellets stay
  // in one batch and all additive sparkles in another (no per-food batch
  // switches).
  readonly glintContainer = new Container();
  private readonly onEatRequest: (foodId: number) => void;
  private readonly textures = new Map<number, Texture>();
  private glintTexture: Texture | null = null;
  /**
   * Pellets by id. Entries flagged `removed` are already gone on the server
   * and only finish their suction animation; they are skipped by the eat scan
   * and by food updates.
   */
  private readonly foods = new Map<number, FoodVisual>();
  /** Pellets fading out after removal (no longer in `foods`). */
  private readonly fading = new Set<FoodVisual>();
  private readonly pool: PooledPair[] = [];
  private readonly pullTargetScratch = { x: 0, y: 0 };
  private lastEatScan = 0;
  /** `now` of the latest animate() pass; culled pellets were last posed then. */
  private animatedAt = 0;

  constructor(onEatRequest: (foodId: number) => void) {
    this.onEatRequest = onEatRequest;
  }

  /** Bakes the pellet textures; call once the renderer is up. */
  init(): void {
    for (const color of FOOD_COLORS) {
      this.textures.set(color, createFoodTexture(color));
    }
    this.glintTexture = createFoodGlintTexture();
  }

  /** Pellets currently tracked (including ones finishing their suction). */
  get size(): number {
    return this.foods.size;
  }

  /** Drops every pellet and restarts the eat-scan throttle. */
  reset(): void {
    this.clear();
    this.lastEatScan = 0;
  }

  /** Applies one snapshot's food diff (reset, adds, removes, value updates). */
  applySnapshot(snapshot: Snapshot, now: number, snake: PredictedSnake | null, magnetActive: boolean): void {
    // After a lost snapshot the server restarts the food diff from scratch.
    if (snapshot.foodReset) this.clear();
    for (const food of snapshot.foodAdds) {
      if (this.foods.has(food.id)) continue;
      const baseColor = foodDisplayColor(food);
      let foodTexture = this.textures.get(baseColor);
      if (!foodTexture) {
        foodTexture = createFoodTexture(baseColor);
        this.textures.set(baseColor, foodTexture);
      }
      const { sprite, glint } = this.acquire(foodTexture);
      sprite.tint = 0xffffff;
      const baseSize = foodVisualDiameter(food.value);
      const baseScale = baseSize / FOOD_TEXTURE_SIZE;
      const kindBrightness = food.kind === 1 ? 0.88 : 1;
      const gr = Math.round(((baseColor >> 16) & 0xff) * 0.42 + 255 * 0.58);
      const gg = Math.round(((baseColor >> 8) & 0xff) * 0.42 + 255 * 0.58);
      const gb = Math.round((baseColor & 0xff) * 0.42 + 255 * 0.58);
      glint.tint = (gr << 16) | (gg << 8) | gb;
      const visual: FoodVisual = {
        id: food.id,
        sprite,
        glint,
        value: food.value,
        eatRequestedAt: 0,
        culled: false,
        // Peak pulse stays inside the colored interior (0.78x pellet diameter)
        // so the additive glow never spills past the dark blue outline.
        glintBaseScale: baseScale * (FOOD_TEXTURE_SIZE / FOOD_GLINT_TEXTURE_SIZE) * 0.61,
        glintSpeed: 1.4 + seed01(food.id, 12) * 1.8,
        glintPhase: seed01(food.id, 13) * Math.PI * 2,
        glintSpin: (0.5 + seed01(food.id, 14) * 1.2) * (seed01(food.id, 15) < 0.5 ? -1 : 1),
        glintSpinPhase: seed01(food.id, 16) * Math.PI * 2,
        baseX: food.x,
        baseY: food.y,
        baseScale,
        // Baked textures carry the pellet color and outline; brightness
        // animation applies a neutral gray multiplier.
        tintR: 255 * kindBrightness,
        tintG: 255 * kindBrightness,
        tintB: 255 * kindBrightness,
        orbitRadius: 0.4 + baseSize * (0.055 + seed01(food.id, 2) * 0.05),
        orbitSpeed: 0.9 + seed01(food.id, 3) * 1.1,
        orbitPhase: seed01(food.id, 4) * Math.PI * 2,
        wobbleSpeed: 1.8 + seed01(food.id, 5) * 1.8,
        wobblePhase: seed01(food.id, 6) * Math.PI * 2,
        twinkleSpeed: 1.5 + seed01(food.id, 7) * 2.1,
        twinklePhase: seed01(food.id, 8) * Math.PI * 2,
        spinSpeed: (0.18 + seed01(food.id, 9) * 0.42) * (seed01(food.id, 10) < 0.5 ? -1 : 1),
        spinPhase: seed01(food.id, 11) * Math.PI * 2,
        collecting: false,
        removed: false,
        collectTargetId: null,
        collectStart: 0,
        collectDuration: 0,
        collectFromX: food.x,
        collectFromY: food.y,
        collectToX: food.x,
        collectToY: food.y,
        collectScale: baseScale,
        fadeStart: 0,
        fadeDuration: 0,
        fadeGlintAlpha: 0,
      };
      sprite.position.set(food.x, food.y);
      sprite.scale.set(baseScale);
      // Normal alpha blending keeps the solid center fully opaque; only the
      // texture's outer rim fades to transparent.
      sprite.alpha = 1;
      sprite.blendMode = 'normal';
      sprite.rotation = visual.spinPhase;
      glint.position.set(food.x, food.y);
      glint.scale.set(visual.glintBaseScale);
      glint.alpha = 0;
      glint.rotation = visual.glintSpinPhase;
      this.foods.set(food.id, visual);
      this.container.addChild(sprite);
      this.glintContainer.addChild(glint);
      this.animateFoodVisual(visual, now, null);
    }
    for (const id of snapshot.foodRemoves) {
      const visual = this.foods.get(id);
      if (!visual) continue;
      const live = !visual.removed;
      visual.eatRequestedAt = 0;
      if (!visual.collecting && live) {
        const source = this.nearestMagnetSource(visual, snapshot, snake, magnetActive);
        if (source === LOCAL_MAGNET_SOURCE) {
          // Server magnet consumed this pellet within our radius: animate it
          // flying into the mouth instead of fading out in place.
          this.startFoodPull(visual, now, null, snake);
        } else if (source !== NO_MAGNET_SOURCE) {
          // An opponent's magnet consumed this pellet: pull it visibly toward
          // that opponent's mouth before removing it.
          let targetX = visual.baseX;
          let targetY = visual.baseY;
          for (const s of snapshot.snakes) {
            if (s.id === source) {
              targetX = s.head.x;
              targetY = s.head.y;
              break;
            }
          }
          this.startFoodPull(visual, now, source, null, targetX, targetY);
        }
      }
      if (visual.collecting) {
        // Keep the magnet animation running; it cleans up when it finishes.
        visual.removed = true;
      } else {
        // Drop it from gameplay immediately, then fade the sprite out.
        this.foods.delete(id);
        this.uncull(visual);
        visual.fadeStart = now;
        visual.fadeDuration = FOOD_FADE_MS;
        visual.fadeGlintAlpha = visual.glint.alpha;
        this.fading.add(visual);
      }
    }
  }

  /**
   * Id of the snake whose active magnet is consuming a removed pellet:
   * LOCAL_MAGNET_SOURCE for the player, a remote id for an opponent, or
   * NO_MAGNET_SOURCE when no active magnet is close enough (plain fade-out).
   */
  private nearestMagnetSource(
    visual: FoodVisual,
    snapshot: Snapshot,
    snake: PredictedSnake | null,
    magnetActive: boolean,
  ): number {
    const limit = MAGNET_RADIUS + MAGNET_VISUAL_MARGIN;
    const limitSq = limit * limit;
    let nearest = NO_MAGNET_SOURCE;
    let bestD2 = Infinity;
    if (magnetActive && snake) {
      const dx = visual.baseX - snake.renderX;
      const dy = visual.baseY - snake.renderY;
      const d2 = dx * dx + dy * dy;
      if (d2 <= limitSq) {
        nearest = LOCAL_MAGNET_SOURCE;
        bestD2 = d2;
      }
    }
    for (const s of snapshot.snakes) {
      if (s.self || !s.magnet) continue;
      const dx = visual.baseX - s.head.x;
      const dy = visual.baseY - s.head.y;
      const d2 = dx * dx + dy * dy;
      if (d2 <= limitSq && d2 < bestD2) {
        nearest = s.id;
        bestD2 = d2;
      }
    }
    return nearest;
  }

  /** Death: pellets with a pending eat request pop back in place. */
  cancelEatRequests(): void {
    for (const visual of this.foods.values()) {
      if (visual.eatRequestedAt === 0) continue;
      visual.eatRequestedAt = 0;
      visual.sprite.visible = true;
      visual.collecting = false;
    }
  }

  /**
   * Poses every pellet for this frame. Pellets outside `view` are hidden and
   * skipped: their idle animation is a pure function of `now`, so they look
   * identical when they come back into view. Suction and fade-out effects
   * always run because they drive disposal.
   */
  animate(
    now: number,
    view: ViewRect,
    snake: PredictedSnake | null,
    remoteMouthTarget?: (snakeId: number) => { x: number; y: number } | null,
  ): void {
    this.animatedAt = now;
    const localTarget = this.pullTarget(snake);
    for (const visual of this.foods.values()) {
      if (!visual.collecting && !pointInView(view, visual.baseX, visual.baseY)) {
        visual.culled = true;
        visual.sprite.visible = false;
        visual.glint.visible = false;
        continue;
      }
      if (visual.culled) {
        visual.culled = false;
        visual.sprite.visible = true;
        visual.glint.visible = true;
      }
      const target =
        visual.collecting && visual.collectTargetId !== null
          ? (remoteMouthTarget?.(visual.collectTargetId) ?? null)
          : localTarget;
      this.animateFoodVisual(visual, now, target);
    }
    for (const visual of this.fading) {
      this.animateFadingFood(visual, now);
    }
  }

  /** Ask the server to eat pellets that touch the visible predicted head. */
  scan(now: number, snake: PredictedSnake, magnetActive: boolean): void {
    if (now - this.lastEatScan < 60) return;
    this.lastEatScan = now;
    const r = snake.radius;
    const sizeBonus = r * EAT_MOUTH_FACTOR;
    const headingX = Math.cos(snake.angle);
    const headingY = Math.sin(snake.angle);
    let sent = 0;
    let started = 0;
    for (const visual of this.foods.values()) {
      // Optimistic hide: food vanishes under the head immediately. If the
      // server rejects the request (huge lag), it reappears and can be retried.
      if (visual.eatRequestedAt !== 0 && now - visual.eatRequestedAt >= 500) {
        visual.eatRequestedAt = 0;
        visual.sprite.visible = true;
        visual.collecting = false;
      }
      if (visual.removed) continue;
      const reach = r + foodRadiusForValue(visual.value) + sizeBonus;
      const dx = visual.baseX - snake.x;
      const dy = visual.baseY - snake.y;
      const d2 = dx * dx + dy * dy;
      // Forward distance along the heading and lateral offset from the path.
      const fwd = dx * headingX + dy * headingY;
      const lateral = Math.abs(dx * headingY - dy * headingX);
      // Only pull pellets the head will actually pass through (inside the eat
      // corridor); side pellets must not fly in and then reappear uneaten.
      const onPath = fwd > 0 && lateral <= reach;
      const keepPath = fwd > -reach && lateral <= reach + 8;
      const magnetR = reach + FOOD_MAGNET_MARGIN;
      if (visual.collecting && visual.eatRequestedAt === 0) {
        // Cancel a speculative suction if the snake turned away or the pellet
        // fell out of the corridor before being eaten. Magnet pulls are valid
        // in every direction while the bonus is active.
        if (!magnetActive && (!keepPath || d2 > (magnetR * 1.35) * (magnetR * 1.35))) {
          visual.collecting = false;
        }
      }
      if (magnetActive) {
        if (!visual.collecting && d2 <= MAGNET_RADIUS_SQ) {
          this.startFoodPull(visual, now, null, snake);
        }
      } else if (!visual.collecting && onPath && d2 <= magnetR * magnetR) {
        if (started < 4) {
          this.startFoodPull(visual, now, null, snake);
          started++;
        }
      }
      if (d2 > reach * reach) continue;
      const last = visual.eatRequestedAt;
      if (now - last < 450 || sent >= 3) continue;
      visual.eatRequestedAt = now;
      this.startFoodPull(visual, now, null, snake);
      this.onEatRequest(visual.id);
      sent++;
    }
  }

  private clear(): void {
    // Every child of both containers is a pellet sprite owned by this layer.
    this.container.removeChildren();
    this.glintContainer.removeChildren();
    for (const visual of this.foods.values()) this.recycle(visual);
    for (const visual of this.fading) this.recycle(visual);
    this.fading.clear();
    this.foods.clear();
  }

  /** Takes a sprite + glint pair from the pool (or makes one), reset to defaults. */
  private acquire(texture: Texture): PooledPair {
    const pooled = this.pool.pop();
    if (pooled) {
      pooled.sprite.texture = texture;
      pooled.sprite.visible = true;
      pooled.glint.visible = true;
      return pooled;
    }
    const sprite = new Sprite(texture);
    sprite.anchor.set(0.5);
    const glint = new Sprite(this.glintTexture!);
    glint.anchor.set(0.5);
    glint.blendMode = 'add';
    return { sprite, glint };
  }

  /** Detaches a pellet's sprites and returns them to the pool. */
  private release(visual: FoodVisual): void {
    visual.sprite.removeFromParent();
    visual.glint.removeFromParent();
    this.recycle(visual);
  }

  private recycle(visual: FoodVisual): void {
    if (this.pool.length < FOOD_POOL_MAX) {
      this.pool.push({ sprite: visual.sprite, glint: visual.glint });
    } else {
      visual.sprite.destroy();
      visual.glint.destroy();
    }
  }

  /**
   * Brings a culled pellet's sprites back to the pose they would have had at
   * the last animate() pass, before code that reads that pose (suction start,
   * fade-out) takes over.
   */
  private uncull(visual: FoodVisual): void {
    if (!visual.culled) return;
    visual.culled = false;
    visual.sprite.visible = true;
    visual.glint.visible = true;
    this.animateFoodVisual(visual, this.animatedAt, null);
  }

  /** Point midway between the snake's eyes, where eaten food is pulled. */
  private pullTarget(snake: PredictedSnake | null): { x: number; y: number } | null {
    if (!snake) return null;
    const forward = snake.radius * EYE_FORWARD_FACTOR;
    const target = this.pullTargetScratch;
    target.x = snake.renderX + Math.cos(snake.angle) * forward;
    target.y = snake.renderY + Math.sin(snake.angle) * forward;
    return target;
  }

  private startFoodPull(
    visual: FoodVisual,
    now: number,
    targetId: number | null,
    snake: PredictedSnake | null,
    fallbackX = visual.baseX,
    fallbackY = visual.baseY,
  ): void {
    if (visual.collecting) return;
    this.uncull(visual);
    const sprite = visual.sprite;
    let targetX = fallbackX;
    let targetY = fallbackY;
    if (targetId === null) {
      const target = this.pullTarget(snake);
      if (target) {
        targetX = target.x;
        targetY = target.y;
      }
    }
    const dist = Math.hypot(sprite.x - targetX, sprite.y - targetY);
    visual.collecting = true;
    visual.removed = false;
    visual.collectTargetId = targetId;
    visual.collectStart = now;
    visual.collectDuration = Math.min(360, 220 + dist * 2.2);
    visual.collectFromX = sprite.x;
    visual.collectFromY = sprite.y;
    visual.collectToX = targetX;
    visual.collectToY = targetY;
    visual.collectScale = sprite.scale.x || visual.baseScale;
    sprite.visible = true;
  }

  private disposeFoodVisual(visual: FoodVisual): void {
    this.release(visual);
    this.fading.delete(visual);
    this.foods.delete(visual.id);
  }

  private animateFadingFood(visual: FoodVisual, now: number): void {
    const u =
      visual.fadeDuration > 0
        ? Math.min(1, Math.max(0, (now - visual.fadeStart) / visual.fadeDuration))
        : 1;
    const eased = u * u * (3 - 2 * u);
    const alpha = 1 - eased;
    visual.sprite.alpha = alpha;
    visual.glint.alpha = visual.fadeGlintAlpha * alpha;
    if (u >= 1) {
      this.release(visual);
      this.fading.delete(visual);
    }
  }

  private animateFoodVisual(visual: FoodVisual, now: number, target: { x: number; y: number } | null): void {
    const sprite = visual.sprite;
    const glint = visual.glint;
    if (!sprite.visible) {
      glint.alpha = 0;
      return;
    }
    const t = now * 0.001;
    // Sparkle wave: a sharp periodic flash so pellets visibly twinkle/glint.
    const flashWave = 0.5 + 0.5 * Math.sin(t * visual.glintSpeed + visual.glintPhase);
    const flash = flashWave * flashWave * flashWave;

    if (visual.collecting) {
      const u = Math.min(1, Math.max(0, (now - visual.collectStart) / visual.collectDuration));
      const targetX = target?.x ?? visual.collectToX;
      const targetY = target?.y ?? visual.collectToY;
      const pull = u * u;
      // Sucked under the head: accelerate toward the point between the eyes
      // while shrinking all the way to zero before vanishing.
      const shrink = Math.max(0, 1 - Math.pow(u, 1.6));
      sprite.x = visual.collectFromX + (targetX - visual.collectFromX) * pull;
      sprite.y = visual.collectFromY + (targetY - visual.collectFromY) * pull;
      sprite.scale.set(visual.collectScale * shrink);
      const twinkle = 0.5 + 0.5 * Math.sin(t * visual.twinkleSpeed + visual.twinklePhase);
      const brightness = Math.min(1, 0.82 + 0.18 * twinkle + 0.14 * u);
      sprite.tint =
        (Math.round(visual.tintR * brightness) << 16) |
        (Math.round(visual.tintG * brightness) << 8) |
        Math.round(visual.tintB * brightness);
      sprite.alpha = u < 0.8 ? 1 : Math.max(0, 1 - (u - 0.8) / 0.2);
      sprite.rotation = visual.spinPhase + t * visual.spinSpeed * (1 + u * 2);
      glint.x = sprite.x;
      glint.y = sprite.y;
      glint.scale.set(visual.glintBaseScale * shrink * (0.72 + 0.55 * flash));
      glint.alpha = (0.35 + 0.65 * flash) * (1 - u * u);
      glint.rotation = visual.glintSpinPhase + t * visual.glintSpin * (1 + u * 2);
      if (u >= 1) {
        if (visual.removed) {
          visual.collecting = false;
          sprite.visible = false;
          glint.alpha = 0;
          this.disposeFoodVisual(visual);
        }
        // Still waiting for the server removal snapshot: hold the tiny pellet
        // at the mouth instead of snapping it back to its old spot.
      }
      return;
    }

    const orbit = t * visual.orbitSpeed + visual.orbitPhase;
    sprite.x = visual.baseX + Math.cos(orbit) * visual.orbitRadius;
    sprite.y = visual.baseY + Math.sin(orbit) * visual.orbitRadius * 0.9;
    const pulse = 1 + Math.sin(t * visual.wobbleSpeed + visual.wobblePhase) * 0.085;
    sprite.scale.set(visual.baseScale * pulse);
    // Flicker via brightness only: alpha stays 1 so the pellet center never
    // becomes translucent.
    const twinkle = 0.5 + 0.5 * Math.sin(t * visual.twinkleSpeed + visual.twinklePhase);
    const brightness = 0.8 + 0.2 * twinkle;
    const r = Math.round(visual.tintR * brightness);
    const g = Math.round(visual.tintG * brightness);
    const b = Math.round(visual.tintB * brightness);
    sprite.tint = (r << 16) | (g << 8) | b;
    sprite.alpha = 1;
    sprite.rotation = visual.spinPhase + t * visual.spinSpeed;
    glint.x = sprite.x;
    glint.y = sprite.y;
    glint.scale.set(visual.glintBaseScale * (0.72 + 0.55 * flash));
    glint.alpha = 0.08 + 0.92 * flash;
    glint.rotation = visual.glintSpinPhase + t * visual.glintSpin;
  }
}
