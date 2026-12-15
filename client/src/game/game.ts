// Pixi's eval-free polyfill (the export name is historical: it replaces
// generated sync functions with non-eval equivalents so a strict CSP works).
import 'pixi.js/unsafe-eval';
import { Application, Container, Graphics, Sprite, Text, Texture } from 'pixi.js';
import type { FoodState, LeaderboardEntry, Point, Snapshot, Welcome } from '../net/protocol';
import { FOOD_COLORS, SKIN_COLORS } from './config';
import { PredictedSnake, predictionConfig, type PredictionConfig } from './predicted';
import { RemoteSnake } from './remote';

export interface GameCallbacks {
  onScore(score: number, mass: number): void;
  onEat(): void;
  onEatRequest(foodId: number): void;
  onStopState(stopRemaining: number, cooldownRemaining: number): void;
}

interface RemoteEntry {
  entity: RemoteSnake;
  gfx: Graphics;
  name: Text;
}

interface PopEffect {
  path: Point[];
  center: Point;
  radius: number;
  color: number;
  start: number;
}

// Slightly under one snapshot interval (100 ms at 10 Hz). Render time still
// falls between the two newest frames; near the end of an interval the remote
// path is extrapolated forward by up to EXTRAPOLATION_MS, which cuts the
// visible lag at the remote's head without visible stepping.
const INTERP_DELAY_MS = 90;
const POP_DURATION_MS = 650;

// Must match the server: the bright solid core of a food pellet.
function foodCoreRadius(value: number): number {
  return Math.min(8, 2.5 + Math.sqrt(Math.max(0.2, value)) * 1.2);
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
  private foodLayer = new Container();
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

  // RMB stop ability (server-driven): freeze remaining, cooldown remaining,
  // last snapshot values for local countdown between snapshots (10 Hz).
  private stopRemaining = 0;
  private stopCooldownRemaining = 0;
  private stopSnapshotRemaining = 0;
  private stopSnapshotCooldown = 0;
  private stopSnapshotAt = 0;
  private stopGateUntil = 0;
  private lastStopState = '';

  private predicted: PredictedSnake | null = null;
  private ownGfx = new Graphics();
  private ownName = makeName('');

  private foodTexture: Texture | null = null;
  private foodSprites = new Map<number, Sprite>();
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
    });
    this.app.canvas.style.display = 'block';
    this.root.appendChild(this.app.canvas);

    this.world.addChild(this.arenaLayer, this.foodLayer, this.snakeLayer, this.fxLayer, this.borderLayer, this.nameLayer);
    this.fxLayer.addChild(this.fxGfx);
    this.app.stage.addChild(this.world);
    this.snakeLayer.addChild(this.ownGfx);
    this.nameLayer.addChild(this.ownName);
    this.ownGfx.visible = false;
    this.ownName.visible = false;
    this.world.visible = false;

    this.foodTexture = this.createFoodTexture();
    this.app.ticker.add(() => this.frame(Math.min(this.app.ticker.deltaMS / 1000, 0.05)));
    this.initialized = true;
  }

  private createFoodTexture(): Texture {
    const size = 64;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const g = ctx.createRadialGradient(size / 2, size / 2, 0, size / 2, size / 2, size / 2);
      g.addColorStop(0, 'rgba(255,255,255,1)');
      g.addColorStop(0.16, 'rgba(255,255,255,0.95)');
      g.addColorStop(0.35, 'rgba(255,255,255,0.35)');
      g.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = g;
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
    this.ownGfx.clear();
    this.ownGfx.visible = false;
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
        const entity = new RemoteSnake(this.cfg, snake, now);
        const gfx = new Graphics();
        const name = makeName(snake.name);
        this.remotes.set(snake.id, { entity, gfx, name });
        this.snakeLayer.addChild(gfx);
        this.nameLayer.addChild(name);
      } else {
        entry.entity.push(snake, now);
        if (entry.name.text !== snake.name) entry.name.text = snake.name;
      }
    }

    for (const [id, entry] of this.remotes) {
      if (!seen.has(id) && now - entry.entity.lastSeen > 500) {
        entry.gfx.destroy();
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
      sprite.position.set(food.x, food.y);
      sprite.tint = FOOD_COLORS[food.color % FOOD_COLORS.length];
      sprite.blendMode = 'add';
      const kindScale = food.kind === 1 ? 0.72 : 1;
      const scale =
        (18 + Math.min(30, Math.sqrt(Math.max(0.2, food.value)) * 6.5) + (food.id % 3)) * kindScale;
      sprite.width = scale;
      sprite.height = scale;
      sprite.alpha = food.kind === 1 ? 0.8 : 0.9;
      this.foodSprites.set(food.id, sprite);
      this.foodInfo.set(food.id, food);
      this.foodLayer.addChild(sprite);
    }
    for (const id of snapshot.foodRemoves) {
      const sprite = this.foodSprites.get(id);
      if (sprite) {
        sprite.destroy();
        this.foodSprites.delete(id);
      }
      this.foodInfo.delete(id);
      this.eatRequestedAt.delete(id);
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
      } else {
        if (selfSnap.mass > previousMass + 0.15) this.callbacks.onEat();
        this.predicted.mass = selfSnap.mass;
        this.predicted.name = selfSnap.name;
        this.predicted.skin = selfSnap.skin;
        if (this.predicted.name !== selfSnap.name) this.ownName.text = selfSnap.name;
        const dx = selfSnap.head.x - this.predicted.x;
        const dy = selfSnap.head.y - this.predicted.y;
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
        } else if (err > 90) {
          this.predicted.applyCorrection(dx * 0.2, dy * 0.2);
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
    for (const id of this.eatRequestedAt.keys()) {
      const sprite = this.foodSprites.get(id);
      if (sprite) sprite.visible = true;
    }
    this.eatRequestedAt.clear();
    this.ownGfx.clear();
    this.ownGfx.visible = false;
    this.ownName.visible = false;
  }

  markRespawning(): void {
    this.dead = false;
    this.predicted = null;
    this.cameraInitialized = false;
    this.impact = null;
    // A fresh snake has its stop ability ready.
    this.stopRemaining = 0;
    this.stopCooldownRemaining = 0;
    this.stopSnapshotRemaining = 0;
    this.stopSnapshotCooldown = 0;
    this.stopSnapshotAt = performance.now();
    this.stopGateUntil = 0;
    this.lastStopState = '';
    this.pops = [];
    this.fxGfx.clear();
    this.ownGfx.clear();
    this.ownGfx.visible = false;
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
    const x = this.predicted?.x ?? this.cameraX;
    const y = this.predicted?.y ?? this.cameraY;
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
    const sample = entry.entity.sample(now);
    if (sample && sample.path.length > 0) {
      const step = sample.path.length > 36 ? 2 : 1;
      const path: Point[] = [];
      for (let i = 0; i < sample.path.length; i += step) path.push(sample.path[i]);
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
        color: SKIN_COLORS[Math.abs(sample.skin) % SKIN_COLORS.length],
        start: now,
      });
      if (this.pops.length > 24) this.pops.splice(0, this.pops.length - 24);
    }
    entry.gfx.destroy();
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
    const renderTime = performance.now() - INTERP_DELAY_MS;
    const remotes: { id: number; x: number; y: number; mass: number }[] = [];
    for (const entry of this.remotes.values()) {
      const sample = entry.entity.sample(renderTime);
      if (sample) {
        remotes.push({ id: entry.entity.id, x: sample.head.x, y: sample.head.y, mass: sample.mass });
      }
    }
    return {
      dead: this.dead,
      x: this.predicted?.x ?? 0,
      y: this.predicted?.y ?? 0,
      mass: this.predicted?.mass ?? 0,
      food: this.foodSprites.size,
      remotes,
    };
  }

  private frame(dt: number): void {
    if (!this.cfg || !this.welcome) return;
    const now = performance.now();
    const stopElapsed = Math.max(0, (now - this.stopSnapshotAt) / 1000);
    this.stopRemaining = Math.max(0, this.stopSnapshotRemaining - stopElapsed);
    this.stopCooldownRemaining = Math.max(0, this.stopSnapshotCooldown - stopElapsed);
    this.emitStopState();
    const stopped = this.stopRemaining > 0;
    if (this.predicted && !this.dead) {
      this.predicted.update(dt, this.controlAngle, this.controlBoost, stopped);
      this.scanFood(now);
    }

    const screenW = this.app.screen.width;
    const screenH = this.app.screen.height;
    const mass = this.predicted?.mass ?? 20;
    const targetWorldWidth = Math.min(1600, Math.max(650, screenW * 0.9));
    const massFactor = 1 / (1 + Math.max(0, mass - 20) / 1800);
    const targetZoom = Math.min(1.8, Math.max(0.5, (screenW / targetWorldWidth) * massFactor));
    this.zoom += (targetZoom - this.zoom) * Math.min(1, dt * 3);

    if (this.predicted && !this.dead) {
      const follow = Math.min(1, dt * 9);
      if (!this.cameraInitialized) {
        this.cameraX = this.predicted.x;
        this.cameraY = this.predicted.y;
        this.cameraInitialized = true;
      } else {
        this.cameraX += (this.predicted.x - this.cameraX) * follow;
        this.cameraY += (this.predicted.y - this.cameraY) * follow;
      }
    }

    this.world.scale.set(this.zoom);
    this.world.position.set(screenW / 2 - this.cameraX * this.zoom, screenH / 2 - this.cameraY * this.zoom);

    if (this.predicted && !this.dead) {
      const body = this.predicted.sampleBody();
      const radius = this.predicted.radius;
      this.drawSnake(
        this.ownGfx,
        body,
        radius,
        SKIN_COLORS[Math.abs(this.predicted.skin) % SKIN_COLORS.length],
        !stopped && this.controlBoost && this.predicted.mass > this.cfg.minBoostMass,
        this.predicted.angle,
      );
      this.ownGfx.visible = true;
      if (this.ownName.text !== this.predicted.name) this.ownName.text = this.predicted.name;
      this.positionName(this.ownName, body[0], radius);
      this.ownName.visible = true;
    }

    const renderTime = now - INTERP_DELAY_MS;
    for (const entry of this.remotes.values()) {
      const highlighted = entry.entity.id === this.highlightId && now < this.highlightUntil;
      // During the death beat, snap the killer to its latest authoritative
      // pose so the contact that caused the death is visible.
      const sample = entry.entity.sample(highlighted ? now : renderTime);
      if (!sample) continue;
      this.drawSnake(
        entry.gfx,
        sample.path,
        sample.radius,
        SKIN_COLORS[Math.abs(sample.skin) % SKIN_COLORS.length],
        sample.boost,
        sample.angle,
        highlighted,
      );
      if (entry.name.text !== sample.name) entry.name.text = sample.name;
      this.positionName(entry.name, sample.head, sample.radius);
    }

    this.drawFx(now);
    this.updateMinimap(now, false);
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
      const sprite = this.foodSprites.get(food.id);
      if (sprite) sprite.visible = false;
      this.callbacks.onEatRequest(food.id);
      if (++sent >= 3) break;
    }
  }

  private positionName(label: Text, head: Point, radius: number): void {
    label.position.set(head.x, head.y - radius - 12 / this.zoom);
    label.scale.set(1 / this.zoom);
  }

  private drawSnake(
    gfx: Graphics,
    path: Point[],
    radius: number,
    color: number,
    boost: boolean,
    angle: number,
    highlighted = false,
  ): void {
    gfx.clear();
    if (path.length === 0) return;
    const r = Math.max(radius, 2.5);
    if (highlighted) {
      this.strokePath(gfx, path, { width: r * 2 + 22, color: 0xff5f7c, alpha: 0.45 });
      this.strokePath(gfx, path, { width: r * 2 + 10, color: 0xffffff, alpha: 0.65 });
    }
    if (boost) {
      this.strokePath(gfx, path, { width: r * 2 + 18, color: 0xffffff, alpha: 0.09 });
      this.strokePath(gfx, path, { width: r * 2 + 8, color, alpha: 0.22 });
    }
    this.strokePath(gfx, path, { width: r * 2 + 5, color: 0x050810, alpha: 0.9 });
    // A thin bright rim makes the actual collision boundary obvious.
    this.strokePath(gfx, path, { width: r * 2 + 2, color: 0xffffff, alpha: 0.22 });
    this.strokePath(gfx, path, { width: r * 2, color, alpha: 1 });
    this.strokePath(gfx, path, { width: Math.max(2, r * 0.55), color: 0xffffff, alpha: 0.12 });

    const head = path[0];
    gfx.circle(head.x, head.y, r).fill({ color, alpha: 1 });
    gfx.circle(head.x, head.y, r).stroke({ width: 3, color: 0x050810, alpha: 0.9 });
    gfx.circle(head.x, head.y, r + 2).stroke({ width: 1.2, color: 0xffffff, alpha: 0.2 });

    const dirX = Math.cos(angle);
    const dirY = Math.sin(angle);
    const perpX = -dirY;
    const perpY = dirX;
    const forward = r * 0.32;
    const side = r * 0.42;
    const eyeR = Math.max(1.8, r * 0.3);
    const pupilR = Math.max(1, r * 0.14);
    for (const sign of [-1, 1]) {
      const ex = head.x + dirX * forward + perpX * side * sign;
      const ey = head.y + dirY * forward + perpY * side * sign;
      gfx.circle(ex, ey, eyeR).fill(0xffffff);
      gfx.circle(ex + dirX * eyeR * 0.25, ey + dirY * eyeR * 0.25, pupilR).fill(0x080b12);
    }
  }

  private strokePath(
    gfx: Graphics,
    path: Point[],
    style: { width: number; color: number; alpha: number },
  ): void {
    if (path.length === 1) {
      gfx.circle(path[0].x, path[0].y, Math.max(1, style.width / 2)).fill({
        color: style.color,
        alpha: style.alpha,
      });
      return;
    }
    // Catmull-Rom -> cubic Bezier. This removes the visible corners between
    // sampled spine points while still passing through the actual body.
    gfx.moveTo(path[0].x, path[0].y);
    for (let i = 0; i < path.length - 1; i++) {
      const p0 = path[i - 1] ?? path[i];
      const p1 = path[i];
      const p2 = path[i + 1];
      const p3 = path[i + 2] ?? p2;
      const cp1x = p1.x + (p2.x - p0.x) / 6;
      const cp1y = p1.y + (p2.y - p0.y) / 6;
      const cp2x = p2.x - (p3.x - p1.x) / 6;
      const cp2y = p2.y - (p3.y - p1.y) / 6;
      gfx.bezierCurveTo(cp1x, cp1y, cp2x, cp2y, p2.x, p2.y);
    }
    gfx.stroke({
      width: style.width,
      color: style.color,
      alpha: style.alpha,
      cap: 'round',
      join: 'round',
    });
  }

  private drawArena(radius: number): void {
    this.drawArenaBackground(radius);
    this.drawBorder(radius);
    this.drawnArenaRadius = radius;
  }

  private drawArenaBackground(radius: number): void {
    this.arenaLayer.clear();
    this.arenaLayer.circle(0, 0, radius).fill({ color: 0x0a1324, alpha: 0.58 });
    const step = Math.max(300, radius / 28);
    for (let x = -radius; x <= radius; x += step) {
      for (let y = -radius; y <= radius; y += step) {
        if (x * x + y * y > (radius - step * 0.4) * (radius - step * 0.4)) continue;
        this.arenaLayer.circle(x, y, Math.max(1.2, step * 0.013)).fill({ color: 0x7f9bc7, alpha: 0.13 });
      }
    }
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
    for (const sprite of this.foodSprites.values()) sprite.destroy();
    this.foodSprites.clear();
    this.foodInfo.clear();
    this.eatRequestedAt.clear();
  }

  private clearRemotes(): void {
    for (const entry of this.remotes.values()) {
      entry.gfx.destroy();
      entry.name.destroy();
    }
    this.remotes.clear();
  }

  private updateMinimap(now: number, force: boolean): void {
    if (!force && now - this.lastMinimap < 200) return;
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
      ctx.arc(cx + this.predicted.x * scale, cy + this.predicted.y * scale, 3.4, 0, Math.PI * 2);
      ctx.fillStyle = '#ffffff';
      ctx.fill();
    }
  }
}
