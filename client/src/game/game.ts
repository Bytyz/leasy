// Pixi's eval-free polyfill (the export name is historical: it replaces
// generated sync functions with non-eval equivalents so a strict CSP works).
import 'pixi.js/unsafe-eval';
import { Application, Container, Graphics, Sprite, Text, Texture } from 'pixi.js';
import type { FoodState, LeaderboardEntry, Point, Snapshot, Welcome } from '../net/protocol';
import { FOOD_COLORS, skinAt } from './config';
import { PredictedSnake, predictionConfig, type PredictionConfig } from './predicted';
import { RemoteSnake, SnapshotClock } from './remote';
import { createEyeTexture, EYE_FORWARD_FACTOR, SnakeRibbon } from './ribbon';

export interface GameCallbacks {
  onScore(score: number, mass: number): void;
  onEat(): void;
  onEatRequest(foodId: number): void;
  onStopState(stopRemaining: number, cooldownRemaining: number): void;
}

interface RemoteEntry {
  entity: RemoteSnake;
  view: SnakeRibbon;
  name: Text;
}

interface PopEffect {
  path: Point[];
  center: Point;
  radius: number;
  color: number;
  start: number;
}

interface FoodVisual {
  id: number;
  sprite: Sprite;
  glint: Sprite;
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
  removed: boolean;
  collectStart: number;
  collectDuration: number;
  collectFromX: number;
  collectFromY: number;
  collectScale: number;
}

// Slightly under one snapshot interval (100 ms at 10 Hz). Render time still
// falls between the two newest frames; near the end of an interval the remote
// path is extrapolated forward by up to 20 ms, which cuts the visible lag at
// the remote's head without visible stepping.
const INTERP_DELAY_MS = 90;
const POP_DURATION_MS = 650;
// Local prediction runs on a fixed 240 Hz step accumulated from real frame
// time, so slow frames do not slow the snake down and 60/120/144/240 Hz
// displays all advance smoothly.
const FIXED_STEP = 1 / 240;
const MAX_FIXED_STEPS = 60;
// Rotating radar sweep: visible in the arena and mirrored on the minimap.
const RADAR_SWEEP_SPEED = (Math.PI * 2) / 20000; // radians per millisecond (20 s per turn)
const RADAR_SWEEP_TRAIL = 0.62; // trailing wedge width in radians

// Must match the server: the bright solid core of a food pellet.
function foodCoreRadius(value: number): number {
  return Math.min(8, 2.5 + Math.sqrt(Math.max(0.2, value)) * 1.2);
}

const FOOD_TEXTURE_SIZE = 128;
const FOOD_GLINT_TEXTURE_SIZE = 64;

function seed01(id: number, salt: number): number {
  let h = (Math.imul(id, 0x9e3779b1) ^ Math.imul(salt + 1, 0x85ebca6b)) >>> 0;
  h ^= h >>> 16;
  h = Math.imul(h, 0x7feb352d) >>> 0;
  h ^= h >>> 15;
  h = Math.imul(h, 0x846ca68b) >>> 0;
  h ^= h >>> 16;
  return (h >>> 0) / 4294967296;
}

// Visual diameter grows clearly with the pellet's point value so bigger food
// reads as more valuable; a small deterministic jitter keeps equal values
// from looking stamped out.
function foodVisualDiameter(food: FoodState): number {
  const value = Math.max(0.2, food.value);
  const base = 8 + 11 * value;
  const jitter = 0.94 + seed01(food.id, 1) * 0.12;
  let size = Math.min(60, base * jitter);
  if (food.kind === 1) size *= 0.68;
  else if (food.kind === 2) size *= 1.08;
  return Math.max(9, Math.min(64, size));
}
const NAME_STYLE = {
  fontFamily: 'Segoe UI, system-ui, sans-serif',
  fontSize: 14,
  fontWeight: '600',
  fill: 0xffffff,
  stroke: { color: 0x050810, width: 4 },
  align: 'center',
} as const;

function makeName(text: string): Text {
  const label = new Text({ text, style: NAME_STYLE });
  label.anchor.set(0.5, 1);
  return label;
}

export class Game {
  private app: Application;
  private callbacks: GameCallbacks;
  private minimap: HTMLCanvasElement;
  private root: HTMLElement;
  private initialized = false;

  private world = new Container();
  private arenaLayer = new Graphics();
  private arenaDecor = new Container();
  private arenaRadar = new Graphics();
  private arenaSweep = new Graphics();
  private arenaRadarMask = new Graphics();
  private radarRadius = 0;
  private foodLayer = new Container();
  // Additive glints live on their own layer so all normal-blended pellets stay
  // in one batch and all additive sparkles in another (no per-food batch
  // switches).
  private foodGlintLayer = new Container();
  private snakeLayer = new Container();
  private fxLayer = new Container();
  private fxGfx = new Graphics();
  private borderLayer = new Graphics();
  private nameLayer = new Container();

  private welcome: Welcome | null = null;
  private cfg: PredictionConfig | null = null;
  private playerId = 0;
  private playRadius = 8000;
  private drawnArenaRadius = 8000;
  private dead = false;

  // RMB slow ability (server-driven): slow remaining, cooldown remaining,
  // last snapshot values for local countdown between snapshots (10 Hz).
  private stopRemaining = 0;
  private stopCooldownRemaining = 0;
  private stopSnapshotRemaining = 0;
  private stopSnapshotCooldown = 0;
  private stopSnapshotAt = 0;
  private stopGateUntil = 0;
  private lastStopState = '';

  private predicted: PredictedSnake | null = null;
  private ownView!: SnakeRibbon;
  private ownName = makeName('');
  private eyeTexture: Texture | null = null;
  private fixedAccumulator = 0;
  private tickMs = 1000 / 30;
  private readonly clock = new SnapshotClock();
  private headHistory: { t: number; x: number; y: number }[] = [];
  private roundTripMs = 0;
  private foodTexture: Texture | null = null;
  private foodGlintTexture: Texture | null = null;
  private foodSprites = new Map<number, Sprite>();
  private foodVisuals = new Map<number, FoodVisual>();
  private foodInfo = new Map<number, FoodState>();
  private eatRequestedAt = new Map<number, number>();
  private lastEatScan = 0;
  private remotes = new Map<number, RemoteEntry>();

  private leaderboard: LeaderboardEntry[] = [];
  private controlAngle = 0;
  private controlBoost = false;
  private zoom = 1;
  private cameraX = 0;
  private cameraY = 0;
  private cameraInitialized = false;
  private lastMinimap = 0;
  private lastScore = -1;
  private impact: { x: number; y: number; start: number; radius: number } | null = null;
  private pops: PopEffect[] = [];
  private highlightId = 0;
  private highlightUntil = 0;

  constructor(root: HTMLElement, minimap: HTMLCanvasElement, callbacks: GameCallbacks) {
    this.root = root;
    this.minimap = minimap;
    this.callbacks = callbacks;
    this.app = new Application();
  }

  async init(): Promise<void> {
    if (this.initialized) return;
    await this.app.init({
      resizeTo: window,
      antialias: true,
      autoDensity: true,
      resolution: Math.min(window.devicePixelRatio || 1, 2),
      background: 0x060a13,
      backgroundAlpha: 0,
      // The snake ribbon uses a custom WebGL shader.
      preference: 'webgl',
    });
    this.app.canvas.style.display = 'block';
    this.root.appendChild(this.app.canvas);
    this.eyeTexture = createEyeTexture();

    this.world.addChild(
      this.arenaLayer,
      this.arenaDecor,
      this.foodLayer,
      this.foodGlintLayer,
      this.snakeLayer,
      this.fxLayer,
      this.borderLayer,
      this.nameLayer,
    );
    this.fxLayer.addChild(this.fxGfx);
    this.arenaDecor.addChild(this.arenaRadar, this.arenaSweep, this.arenaRadarMask);
    this.arenaDecor.mask = this.arenaRadarMask;
    this.app.stage.addChild(this.world);
    this.ownView = new SnakeRibbon(this.eyeTexture);
    this.snakeLayer.addChild(this.ownView);
    this.nameLayer.addChild(this.ownName);
    this.ownView.hide();
    this.ownName.visible = false;
    this.world.visible = false;

    this.foodTexture = this.createFoodTexture();
    this.foodGlintTexture = this.createFoodGlintTexture();
    this.app.ticker.add(() => this.frame(Math.min(this.app.ticker.deltaMS / 1000, 0.25)));
    this.initialized = true;
  }

  private createFoodTexture(): Texture {
    const size = FOOD_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const half = size / 2;
      // Opaque, unblurred core; the outer rim keeps a wide soft blurred
      // transition plus a visible glow halo that fades to transparent.
      const halo = ctx.createRadialGradient(half, half, 0, half, half, half);
      halo.addColorStop(0, 'rgba(255,255,255,1)');
      halo.addColorStop(0.56, 'rgba(255,255,255,1)');
      halo.addColorStop(0.63, 'rgba(255,255,255,0.97)');
      halo.addColorStop(0.71, 'rgba(255,255,255,0.86)');
      halo.addColorStop(0.79, 'rgba(255,255,255,0.65)');
      halo.addColorStop(0.86, 'rgba(255,255,255,0.42)');
      halo.addColorStop(0.92, 'rgba(255,255,255,0.22)');
      halo.addColorStop(0.96, 'rgba(255,255,255,0.09)');
      halo.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = halo;
      ctx.fillRect(0, 0, size, size);

      // Small off-centre glints give the slow spin a readable shimmer inside
      // the crisp core.
      const gx = half - size * 0.08;
      const gy = half - size * 0.1;
      const glint = ctx.createRadialGradient(gx, gy, 0, gx, gy, size * 0.16);
      glint.addColorStop(0, 'rgba(255,255,255,0.34)');
      glint.addColorStop(0.55, 'rgba(255,255,255,0.1)');
      glint.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = glint;
      ctx.fillRect(0, 0, size, size);

      const gx2 = half + size * 0.1;
      const gy2 = half + size * 0.11;
      const glint2 = ctx.createRadialGradient(gx2, gy2, 0, gx2, gy2, size * 0.1);
      glint2.addColorStop(0, 'rgba(255,255,255,0.16)');
      glint2.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = glint2;
      ctx.fillRect(0, 0, size, size);
    }
    return Texture.from(canvas);
  }

  /** Additive sparkle (four-point glint + soft halo) drawn over each pellet. */
  private createFoodGlintTexture(): Texture {
    const size = FOOD_GLINT_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const half = size / 2;
      const halo = ctx.createRadialGradient(half, half, 0, half, half, half);
      halo.addColorStop(0, 'rgba(255,255,255,0.5)');
      halo.addColorStop(0.35, 'rgba(255,255,255,0.2)');
      halo.addColorStop(0.7, 'rgba(255,255,255,0.06)');
      halo.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = halo;
      ctx.fillRect(0, 0, size, size);

      ctx.save();
      ctx.translate(half, half);
      ctx.globalCompositeOperation = 'lighter';
      const star = (long: number, short: number) => {
        ctx.beginPath();
        for (let i = 0; i < 8; i++) {
          const a = (i / 8) * Math.PI * 2;
          const rr = i % 2 === 0 ? long : short;
          const x = Math.cos(a) * rr;
          const y = Math.sin(a) * rr;
          if (i === 0) ctx.moveTo(x, y);
          else ctx.lineTo(x, y);
        }
        ctx.closePath();
        const g = ctx.createRadialGradient(0, 0, 0, 0, 0, long);
        g.addColorStop(0, 'rgba(255,255,255,0.98)');
        g.addColorStop(0.45, 'rgba(255,255,255,0.55)');
        g.addColorStop(1, 'rgba(255,255,255,0)');
        ctx.fillStyle = g;
        ctx.fill();
      };
      star(30, 4.5);
      ctx.rotate(Math.PI / 4);
      star(18, 3.5);
      ctx.restore();

      const core = ctx.createRadialGradient(half, half, 0, half, half, size * 0.16);
      core.addColorStop(0, 'rgba(255,255,255,0.95)');
      core.addColorStop(0.5, 'rgba(255,255,255,0.35)');
      core.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = core;
      ctx.fillRect(0, 0, size, size);
    }
    return Texture.from(canvas);
  }

  reset(welcome: Welcome): void {
    this.welcome = welcome;
    this.cfg = predictionConfig(welcome);
    this.playerId = welcome.playerId;
    this.playRadius = welcome.playRadius;
    this.dead = false;
    this.stopRemaining = 0;
    this.stopCooldownRemaining = 0;
    this.stopSnapshotRemaining = 0;
    this.stopSnapshotCooldown = 0;
    this.stopSnapshotAt = performance.now();
    this.stopGateUntil = 0;
    this.lastStopState = '';
    this.predicted = null;
    this.fixedAccumulator = 0;
    this.headHistory = [];
    this.tickMs = 1000 / Math.max(1, welcome.tickRate);
    this.clock.reset();
    this.cameraInitialized = false;
    this.impact = null;
    this.pops = [];
    this.highlightId = 0;
    this.highlightUntil = 0;
    this.fxGfx.clear();
    this.foodInfo.clear();
    this.eatRequestedAt.clear();
    this.lastEatScan = 0;
    this.leaderboard = [];
    this.lastScore = -1;
    this.clearFood();
    this.clearRemotes();
    this.ownView.hide();
    this.ownName.visible = false;
    this.arenaLayer.clear();
    this.borderLayer.clear();
    this.drawArena(welcome.playRadius);
    this.world.visible = true;
    this.zoom = 1;
    this.cameraX = 0;
    this.cameraY = 0;
    this.updateMinimap(performance.now(), true);
  }

  setControl(angle: number, boost: boolean): void {
    this.controlAngle = angle;
    this.controlBoost = boost;
  }

  applySnapshot(snapshot: Snapshot): void {
    if (!this.cfg) return;
    this.setPlayRadius(snapshot.playRadius);
    const now = performance.now();
    const serverMs = snapshot.tick * this.tickMs;
    this.clock.observe(serverMs, now);
    this.stopSnapshotRemaining = snapshot.stopRemaining;
    this.stopSnapshotCooldown = snapshot.stopCooldown;
    this.stopSnapshotAt = now;
    const seen = new Set<number>();
    const selfSnap = snapshot.snakes.find((s) => s.self || s.id === this.playerId) ?? null;

    for (const snake of snapshot.snakes) {
      if (snake.self || snake.id === this.playerId) continue;
      seen.add(snake.id);
      let entry = this.remotes.get(snake.id);
      if (!entry) {
        const entity = new RemoteSnake(this.cfg, snake, now, serverMs);
        const view = new SnakeRibbon(this.eyeTexture!);
        const name = makeName(snake.name);
        this.remotes.set(snake.id, { entity, view, name });
        this.snakeLayer.addChild(view);
        this.nameLayer.addChild(name);
      } else {
        entry.entity.push(snake, now, serverMs);
        if (entry.name.text !== snake.name) entry.name.text = snake.name;
      }
    }

    for (const [id, entry] of this.remotes) {
      if (!seen.has(id) && now - entry.entity.lastSeen > 500) {
        entry.view.dispose();
        entry.name.destroy();
        this.remotes.delete(id);
      }
    }

    // After a lost snapshot the server restarts the food diff from scratch.
    if (snapshot.foodReset) this.clearFood();
    for (const food of snapshot.foodAdds) {
      if (this.foodSprites.has(food.id)) continue;
      const sprite = new Sprite(this.foodTexture!);
      sprite.anchor.set(0.5);
      const glint = new Sprite(this.foodGlintTexture!);
      glint.anchor.set(0.5);
      glint.blendMode = 'add';
      const baseColor = FOOD_COLORS[food.color % FOOD_COLORS.length];
      sprite.tint = baseColor;
      const baseSize = foodVisualDiameter(food);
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
        glintBaseScale: baseScale * (FOOD_TEXTURE_SIZE / FOOD_GLINT_TEXTURE_SIZE) * 1.4,
        glintSpeed: 1.4 + seed01(food.id, 12) * 1.8,
        glintPhase: seed01(food.id, 13) * Math.PI * 2,
        glintSpin: (0.5 + seed01(food.id, 14) * 1.2) * (seed01(food.id, 15) < 0.5 ? -1 : 1),
        glintSpinPhase: seed01(food.id, 16) * Math.PI * 2,
        baseX: food.x,
        baseY: food.y,
        baseScale,
        tintR: ((baseColor >> 16) & 0xff) * kindBrightness,
        tintG: ((baseColor >> 8) & 0xff) * kindBrightness,
        tintB: (baseColor & 0xff) * kindBrightness,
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
        collectStart: 0,
        collectDuration: 0,
        collectFromX: food.x,
        collectFromY: food.y,
        collectScale: baseScale,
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
      this.foodSprites.set(food.id, sprite);
      this.foodInfo.set(food.id, food);
      this.foodVisuals.set(food.id, visual);
      this.foodLayer.addChild(sprite);
      this.foodGlintLayer.addChild(glint);
      this.animateFoodVisual(visual, now);
    }
    for (const id of snapshot.foodRemoves) {
      const sprite = this.foodSprites.get(id);
      const visual = this.foodVisuals.get(id);
      this.foodInfo.delete(id);
      this.eatRequestedAt.delete(id);
      if (sprite && visual && visual.collecting) {
        // Keep the magnet animation running; it cleans up when it finishes.
        visual.removed = true;
      } else {
        if (sprite) {
          sprite.destroy();
          this.foodSprites.delete(id);
        }
        if (visual) {
          visual.glint.destroy();
          this.foodVisuals.delete(id);
        }
      }
    }

    if (selfSnap) {
      const score = Math.round(selfSnap.mass * 10);
      const previousMass = this.predicted?.mass ?? 0;
      if (!this.predicted || this.predicted.skin !== selfSnap.skin || this.dead) {
        this.predicted = new PredictedSnake(
          this.cfg,
          selfSnap.head.x,
          selfSnap.head.y,
          selfSnap.angle,
          selfSnap.mass,
          selfSnap.skin,
          selfSnap.name,
        );
        this.dead = false;
        if (!this.cameraInitialized) {
          this.cameraX = selfSnap.head.x;
          this.cameraY = selfSnap.head.y;
          this.cameraInitialized = true;
        }
        this.ownName.text = selfSnap.name;
        this.headHistory = [{ t: now, x: selfSnap.head.x, y: selfSnap.head.y }];
      } else {
        if (selfSnap.mass > previousMass + 0.15) this.callbacks.onEat();
        this.predicted.mass = selfSnap.mass;
        this.predicted.name = selfSnap.name;
        this.predicted.skin = selfSnap.skin;
        if (this.ownName.text !== selfSnap.name) this.ownName.text = selfSnap.name;
        // Reconcile against the predicted head from one RTT ago: the snapshot
        // was generated before its network transit, so comparing with the
        // current (latency-ahead) head shifts the whole body every snapshot.
        const ref = this.sampleHeadAt(now - this.roundTripMs) ?? this.predicted;
        const dx = selfSnap.head.x - ref.x;
        const dy = selfSnap.head.y - ref.y;
        const err = Math.hypot(dx, dy);
        if (err > 400) {
          this.predicted.reset(
            selfSnap.head.x,
            selfSnap.head.y,
            selfSnap.angle,
            selfSnap.mass,
            selfSnap.skin,
            selfSnap.name,
          );
          this.headHistory = [{ t: now, x: selfSnap.head.x, y: selfSnap.head.y }];
        } else if (err > 0.05) {
          // Snap the simulation to the authoritative pose, but hide the jump
          // behind an opposite render offset that decays smoothly each frame.
          this.predicted.applyCorrection(dx, dy);
          this.predicted.addVisualOffset(-dx, -dy);
          for (const h of this.headHistory) {
            h.x += dx;
            h.y += dy;
          }
        }
      }
      if (this.lastScore !== score) {
        this.lastScore = score;
        this.callbacks.onScore(score, selfSnap.mass);
      }
    }

    this.updateMinimap(now, false);
  }

  setLeaderboard(entries: LeaderboardEntry[]): void {
    this.leaderboard = entries;
    this.updateMinimap(performance.now(), true);
  }

  markDead(): void {
    this.dead = true;
    this.predicted = null;
    this.headHistory = [];
    for (const id of this.eatRequestedAt.keys()) {
      const sprite = this.foodSprites.get(id);
      if (sprite) sprite.visible = true;
      const visual = this.foodVisuals.get(id);
      if (visual) visual.collecting = false;
    }
    this.eatRequestedAt.clear();
    this.fixedAccumulator = 0;
    this.ownView.hide();
    this.ownName.visible = false;
  }

  markRespawning(): void {
    this.dead = false;
    this.predicted = null;
    this.headHistory = [];
    this.cameraInitialized = false;
    this.impact = null;
    // A fresh snake has its slow ability ready.
    this.stopRemaining = 0;
    this.stopCooldownRemaining = 0;
    this.stopSnapshotRemaining = 0;
    this.stopSnapshotCooldown = 0;
    this.stopSnapshotAt = performance.now();
    this.stopGateUntil = 0;
    this.lastStopState = '';
    this.pops = [];
    this.fxGfx.clear();
    this.fixedAccumulator = 0;
    this.ownView.hide();
    this.ownName.visible = false;
  }

  /** Local gate for RMB: true when the ability can be requested now. */
  requestStop(): boolean {
    const now = performance.now();
    if (this.dead || now < this.stopGateUntil) return false;
    if (this.stopRemaining > 0.05 || this.stopCooldownRemaining > 0.05) return false;
    // Avoid duplicate requests while the first one waits for a snapshot.
    this.stopGateUntil = now + 250;
    return true;
  }

  private emitStopState(): void {
    const key =
      this.stopRemaining > 0.05
        ? `s${this.stopRemaining.toFixed(1)}`
        : this.stopCooldownRemaining > 0.05
          ? `c${this.stopCooldownRemaining.toFixed(1)}`
          : 'ready';
    if (key === this.lastStopState) return;
    this.lastStopState = key;
    this.callbacks.onStopState(this.stopRemaining, this.stopCooldownRemaining);
  }

  /** Shows a short collision burst and outlines the snake that got us. */
  playDeathImpact(killerId: number): void {
    const x = this.predicted?.renderX ?? this.cameraX;
    const y = this.predicted?.renderY ?? this.cameraY;
    this.impact = {
      x,
      y,
      start: performance.now(),
      radius: this.predicted?.radius ?? 20,
    };
    this.highlightId = killerId;
    this.highlightUntil = performance.now() + 900;
  }

  /** Bursts a remote snake into flying bubbles along its last visible body. */
  playRemoteDeath(id: number): void {
    const entry = this.remotes.get(id);
    if (!entry) return;
    const now = performance.now();
    const sample = entry.entity.sample(this.remoteRenderServerMs(now));
    if (sample && sample.path.length > 0) {
      const step = sample.path.length > 36 ? 2 : 1;
      const path: Point[] = [];
      for (let i = 0; i < sample.path.length; i += step) {
        // sample.path is reused by RemoteSnake; copy points for the pop.
        path.push({ x: sample.path[i].x, y: sample.path[i].y });
      }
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
        radius: sample.radius,
        color: skinAt(sample.skin).color,
        start: now,
      });
      if (this.pops.length > 24) this.pops.splice(0, this.pops.length - 24);
    }
    entry.view.dispose();
    entry.name.destroy();
    this.remotes.delete(id);
  }

  private drawFx(now: number): void {
    this.fxGfx.clear();
    this.drawImpact(now);
    this.drawPops(now);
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
      this.fxGfx.circle(pop.center.x, pop.center.y, ring).stroke({
        width: Math.max(1.2, r * 0.4 * fade),
        color: 0xffffff,
        alpha: fade * 0.45,
      });
      this.fxGfx.circle(pop.center.x, pop.center.y, ring * 0.72).stroke({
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
        this.fxGfx.circle(x, y, chunk).fill({ color: pop.color, alpha: fade * 0.85 });
        this.fxGfx.circle(x, y, chunk * 0.42).fill({ color: 0xffffff, alpha: fade * 0.6 });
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
      this.fxGfx.circle(this.impact.x, this.impact.y, radius).stroke({
        width: 3 - i * 0.6,
        color: i === 0 ? 0xffffff : 0xff5f7c,
        alpha: (1 - t) * (0.8 - i * 0.2),
      });
    }
    this.fxGfx.circle(this.impact.x, this.impact.y, r * (1 + t * 2)).fill({
      color: 0xff5f7c,
      alpha: (1 - t) * 0.16,
    });
    const sparks = 16;
    for (let i = 0; i < sparks; i++) {
      const angle = (i / sparks) * Math.PI * 2 + 0.35;
      const dist = r * (1.2 + ease * (2.2 + (i % 4) * 0.5));
      const px = this.impact.x + Math.cos(angle) * dist;
      const py = this.impact.y + Math.sin(angle) * dist;
      this.fxGfx.circle(px, py, Math.max(1, r * 0.18 * (1 - t))).fill({
        color: i % 3 === 0 ? 0xffd166 : 0xffffff,
        alpha: 1 - t,
      });
    }
  }

  get ownMass(): number {
    return this.predicted?.mass ?? 0;
  }

  get ownAngle(): number | null {
    return this.predicted?.angle ?? null;
  }

  setRoundTripMs(rttMs: number): void {
    if (!Number.isFinite(rttMs) || rttMs <= 0) return;
    const clamped = Math.min(800, rttMs);
    this.roundTripMs = this.roundTripMs <= 0 ? clamped : this.roundTripMs + (clamped - this.roundTripMs) * 0.25;
  }

  private recordHead(now: number): void {
    if (!this.predicted) return;
    const h = this.headHistory;
    h.push({ t: now, x: this.predicted.x, y: this.predicted.y });
    const cutoff = now - 2000;
    while (h.length > 1 && (h[0].t < cutoff || h.length > 600)) h.shift();
  }

  private sampleHeadAt(time: number): { x: number; y: number } | null {
    const h = this.headHistory;
    if (h.length === 0) return null;
    if (time >= h[h.length - 1].t) return h[h.length - 1];
    if (time <= h[0].t) return h[0];
    let i = h.length - 1;
    while (i > 0 && h[i - 1].t > time) i--;
    const a = h[i - 1];
    const b = h[i];
    const span = b.t - a.t;
    const u = span > 1e-6 ? (time - a.t) / span : 1;
    return { x: a.x + (b.x - a.x) * u, y: a.y + (b.y - a.y) * u };
  }

  get isDead(): boolean {
    return this.dead;
  }

  /** Development/E2E helper: a read-only snapshot of client-side state. */
  debugState(): {
    dead: boolean;
    x: number;
    y: number;
    mass: number;
    food: number;
    remotes: { id: number; x: number; y: number; mass: number }[];
  } {
    const renderServerMs = this.remoteRenderServerMs(performance.now());
    const remotes: { id: number; x: number; y: number; mass: number }[] = [];
    for (const entry of this.remotes.values()) {
      const sample = entry.entity.sample(renderServerMs);
      if (sample) {
        remotes.push({ id: entry.entity.id, x: sample.head.x, y: sample.head.y, mass: sample.mass });
      }
    }
    return {
      dead: this.dead,
      x: this.predicted?.renderX ?? 0,
      y: this.predicted?.renderY ?? 0,
      mass: this.predicted?.mass ?? 0,
      food: this.foodSprites.size,
      remotes,
    };
  }

  private remoteRenderServerMs(now: number): number {
    return this.clock.serverTimeAt(now) - INTERP_DELAY_MS;
  }

  private frame(dt: number): void {
    if (!this.cfg || !this.welcome) return;
    const now = performance.now();
    this.arenaSweep.rotation = this.radarSweepAngle(now);
    this.clock.advance(dt * 1000);
    const stopElapsed = Math.max(0, (now - this.stopSnapshotAt) / 1000);
    this.stopRemaining = Math.max(0, this.stopSnapshotRemaining - stopElapsed);
    this.stopCooldownRemaining = Math.max(0, this.stopSnapshotCooldown - stopElapsed);
    this.emitStopState();
    const slowed = this.stopRemaining > 0;
    if (this.predicted && !this.dead) {
      this.fixedAccumulator += dt;
      let steps = 0;
      while (this.fixedAccumulator >= FIXED_STEP && steps < MAX_FIXED_STEPS) {
        this.predicted.update(FIXED_STEP, this.controlAngle, this.controlBoost, slowed);
        this.fixedAccumulator -= FIXED_STEP;
        steps++;
      }
      if (steps >= MAX_FIXED_STEPS) this.fixedAccumulator = 0;
      this.recordHead(now);
      this.scanFood(now);
    } else {
      this.fixedAccumulator = 0;
    }

    const screenW = this.app.screen.width;
    const screenH = this.app.screen.height;
    const mass = this.predicted?.mass ?? 20;
    const targetWorldWidth = Math.min(1600, Math.max(650, screenW * 0.9));
    const massFactor = 1 / (1 + Math.max(0, mass - 20) / 1800);
    const targetZoom = Math.min(1.8, Math.max(0.5, (screenW / targetWorldWidth) * massFactor));
    this.zoom += (targetZoom - this.zoom) * (1 - Math.exp(-dt * 3));

    if (this.predicted && !this.dead) {
      const follow = 1 - Math.exp(-dt * 9);
      if (!this.cameraInitialized) {
        this.cameraX = this.predicted.renderX;
        this.cameraY = this.predicted.renderY;
        this.cameraInitialized = true;
      } else {
        this.cameraX += (this.predicted.renderX - this.cameraX) * follow;
        this.cameraY += (this.predicted.renderY - this.cameraY) * follow;
      }
    }

    this.world.scale.set(this.zoom);
    this.world.position.set(screenW / 2 - this.cameraX * this.zoom, screenH / 2 - this.cameraY * this.zoom);

    if (this.predicted && !this.dead) {
      const body = this.predicted.sampleBody();
      const radius = this.predicted.radius;
      this.ownView.render(
        body,
        radius,
        skinAt(this.predicted.skin),
        this.controlBoost && this.predicted.mass > this.cfg.minBoostMass,
        false,
        this.predicted.angle,
      );
      if (this.ownName.text !== this.predicted.name) this.ownName.text = this.predicted.name;
      this.positionName(this.ownName, body[0], radius);
      this.ownName.visible = true;
    } else {
      this.ownView.hide();
      this.ownName.visible = false;
    }

    const renderServerMs = this.remoteRenderServerMs(now);
    for (const entry of this.remotes.values()) {
      const highlighted = entry.entity.id === this.highlightId && now < this.highlightUntil;
      // During the death beat, snap the killer to its latest authoritative
      // pose so the contact that caused the death is visible.
      const sample = entry.entity.sample(highlighted ? entry.entity.latestServerMs() : renderServerMs);
      if (!sample) {
        entry.view.hide();
        entry.name.visible = false;
        continue;
      }
      entry.view.render(
        sample.path,
        sample.radius,
        skinAt(sample.skin),
        sample.boost,
        highlighted,
        sample.angle,
      );
      if (entry.name.text !== sample.name) entry.name.text = sample.name;
      entry.name.visible = true;
      this.positionName(entry.name, sample.head, sample.radius);
    }

    this.animateFood(now);
    this.drawFx(now);
    this.updateMinimap(now, false);
  }

  private animateFood(now: number): void {
    for (const visual of this.foodVisuals.values()) {
      this.animateFoodVisual(visual, now);
    }
  }

  /** Point midway between the snake's eyes, where eaten food is pulled. */
  private foodPullTarget(): { x: number; y: number } | null {
    const snake = this.predicted;
    if (!snake) return null;
    const forward = snake.radius * EYE_FORWARD_FACTOR;
    return {
      x: snake.renderX + Math.cos(snake.angle) * forward,
      y: snake.renderY + Math.sin(snake.angle) * forward,
    };
  }

  private startFoodPull(visual: FoodVisual, now: number): void {
    if (visual.collecting) return;
    const sprite = visual.sprite;
    const target = this.foodPullTarget();
    const headX = target?.x ?? visual.baseX;
    const headY = target?.y ?? visual.baseY;
    const dist = Math.hypot(sprite.x - headX, sprite.y - headY);
    visual.collecting = true;
    visual.removed = false;
    visual.collectStart = now;
    visual.collectDuration = Math.min(260, 170 + dist * 0.9);
    visual.collectFromX = sprite.x;
    visual.collectFromY = sprite.y;
    visual.collectScale = sprite.scale.x || visual.baseScale;
    sprite.visible = true;
  }

  private disposeFoodVisual(visual: FoodVisual): void {
    visual.sprite.destroy();
    visual.glint.destroy();
    this.foodSprites.delete(visual.id);
    this.foodVisuals.delete(visual.id);
    this.foodInfo.delete(visual.id);
    this.eatRequestedAt.delete(visual.id);
  }

  private animateFoodVisual(visual: FoodVisual, now: number): void {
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
      const target = this.foodPullTarget();
      const targetX = target?.x ?? visual.collectFromX;
      const targetY = target?.y ?? visual.collectFromY;
      const pull = u * u;
      const shrink = 1 - 0.8 * u;
      sprite.x = visual.collectFromX + (targetX - visual.collectFromX) * pull;
      sprite.y = visual.collectFromY + (targetY - visual.collectFromY) * pull;
      sprite.scale.set(visual.collectScale * shrink);
      const twinkle = 0.5 + 0.5 * Math.sin(t * visual.twinkleSpeed + visual.twinklePhase);
      const brightness = Math.min(1, 0.82 + 0.18 * twinkle + 0.14 * u);
      sprite.tint =
        (Math.round(visual.tintR * brightness) << 16) |
        (Math.round(visual.tintG * brightness) << 8) |
        Math.round(visual.tintB * brightness);
      sprite.alpha = u < 0.72 ? 1 : Math.max(0, 1 - (u - 0.72) / 0.28);
      sprite.rotation = visual.spinPhase + t * visual.spinSpeed * (1 + u * 2);
      glint.x = sprite.x;
      glint.y = sprite.y;
      glint.scale.set(visual.glintBaseScale * shrink * (0.85 + 0.65 * flash));
      glint.alpha = (0.35 + 0.65 * flash) * (1 - u * u);
      glint.rotation = visual.glintSpinPhase + t * visual.glintSpin * (1 + u * 2);
      if (u >= 1) {
        visual.collecting = false;
        sprite.visible = false;
        glint.alpha = 0;
        if (visual.removed) this.disposeFoodVisual(visual);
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

  /** Ask the server to eat pellets that touch the visible predicted head. */
  private scanFood(now: number): void {
    if (!this.predicted || this.dead) return;
    if (now - this.lastEatScan < 60) return;
    this.lastEatScan = now;
    // Optimistic hide: food vanishes under the head immediately. If the
    // server rejects the request (huge lag), it reappears and can be retried.
    for (const [id, at] of this.eatRequestedAt) {
      if (now - at < 500) continue;
      this.eatRequestedAt.delete(id);
      const sprite = this.foodSprites.get(id);
      if (sprite) sprite.visible = true;
      const visual = this.foodVisuals.get(id);
      if (visual) visual.collecting = false;
    }
    const r = this.predicted.radius;
    const sizeBonus = r * 0.08;
    let sent = 0;
    for (const food of this.foodInfo.values()) {
      const reach = r + foodCoreRadius(food.value) + sizeBonus;
      const dx = food.x - this.predicted.x;
      const dy = food.y - this.predicted.y;
      if (dx * dx + dy * dy > reach * reach) continue;
      const last = this.eatRequestedAt.get(food.id) ?? 0;
      if (now - last < 450) continue;
      this.eatRequestedAt.set(food.id, now);
      const visual = this.foodVisuals.get(food.id);
      if (visual) {
        this.startFoodPull(visual, now);
      } else {
        const sprite = this.foodSprites.get(food.id);
        if (sprite) sprite.visible = false;
      }
      this.callbacks.onEatRequest(food.id);
      if (++sent >= 3) break;
    }
  }

  private positionName(label: Text, head: Point, radius: number): void {
    label.position.set(head.x, head.y - radius - 12 / this.zoom);
    label.scale.set(1 / this.zoom);
  }

  private drawArena(radius: number): void {
    this.drawArenaBackground(radius);
    this.drawBorder(radius);
    this.drawnArenaRadius = radius;
  }

  private drawArenaBackground(radius: number): void {
    this.arenaLayer.clear();
    if (this.radarRadius !== this.welcome?.arenaRadius) {
      this.radarRadius = this.welcome?.arenaRadius ?? radius;
      this.buildArenaRadar(this.radarRadius);
    }
    // Base depth bands are cheap to redraw; the radar linework itself is
    // static for the full arena radius and only its circular mask/resize
    // ticks follow the dynamic playable circle.
    const g = this.arenaLayer;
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

    this.arenaRadarMask.clear().circle(0, 0, radius).fill(0xffffff);
  }

  private radarSweepAngle(now: number): number {
    return (now * RADAR_SWEEP_SPEED) % (Math.PI * 2);
  }

  private buildArenaSweep(radius: number): void {
    const g = this.arenaSweep;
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
    g.rotation = this.radarSweepAngle(performance.now());
  }

  private buildArenaRadar(radius: number): void {
    const g = this.arenaRadar;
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
    this.buildArenaSweep(radius);
  }

  private drawBorder(radius: number): void {
    this.borderLayer.clear();
    this.borderLayer.circle(0, 0, radius).stroke({ width: 18, color: 0xff4f6d, alpha: 0.1 });
    this.borderLayer.circle(0, 0, radius).stroke({ width: 5, color: 0xff5f7c, alpha: 0.65 });
    this.borderLayer.circle(0, 0, radius).stroke({ width: 1.5, color: 0xffc2cc, alpha: 0.55 });
  }

  // The server updates the playable circle as players join and leave. The
  // border follows every snapshot; the filled background/grid is rebuilt only
  // once the change is visible to avoid needless Graphics rebuilds.
  private setPlayRadius(radius: number): void {
    if (!Number.isFinite(radius) || radius <= 0) return;
    if (Math.abs(radius - this.playRadius) < 0.01) return;
    this.playRadius = radius;
    const redrawThreshold = Math.max(16, radius * 0.0025);
    if (Math.abs(radius - this.drawnArenaRadius) >= redrawThreshold) {
      this.drawArenaBackground(radius);
      this.drawnArenaRadius = radius;
    }
    this.drawBorder(radius);
  }

  private clearFood(): void {
    for (const visual of this.foodVisuals.values()) visual.glint.destroy();
    for (const sprite of this.foodSprites.values()) sprite.destroy();
    this.foodSprites.clear();
    this.foodVisuals.clear();
    this.foodInfo.clear();
    this.eatRequestedAt.clear();
  }

  private clearRemotes(): void {
    for (const entry of this.remotes.values()) {
      entry.view.dispose();
      entry.name.destroy();
    }
    this.remotes.clear();
  }

  private updateMinimap(now: number, force: boolean): void {
    if (!force && now - this.lastMinimap < 80) return;
    this.lastMinimap = now;
    const canvas = this.minimap;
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
    const sweep = this.radarSweepAngle(now);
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

    const scale = r / this.playRadius;
    for (const entry of this.leaderboard) {
      ctx.beginPath();
      ctx.arc(cx + entry.x * scale, cy + entry.y * scale, 2.4, 0, Math.PI * 2);
      ctx.fillStyle = 'rgba(255, 209, 102, 0.9)';
      ctx.fill();
    }
    if (this.predicted) {
      ctx.beginPath();
      ctx.arc(cx + this.predicted.renderX * scale, cy + this.predicted.renderY * scale, 3.4, 0, Math.PI * 2);
      ctx.fillStyle = '#ffffff';
      ctx.fill();
    }
  }
}
