// Pixi's eval-free polyfill (the export name is historical: it replaces
// generated sync functions with non-eval equivalents so a strict CSP works).
import 'pixi.js/unsafe-eval';
import { Application, Container, Sprite, Text, Texture } from 'pixi.js';
import { quantizeInputAngle, type LeaderboardEntry, type OrbReverse, type Point, type Snapshot, type SnakeState, type Welcome } from '../net/protocol';
import { ArenaBackdrop } from './arena-backdrop';
import { skinAt } from './config';
import { ControlInversion } from './control-inversion';
import { FoodLayer } from './food-layer';
import { FxLayer } from './fx-layer';
import { INVIS_ALPHA, stepInvisibilityAlpha } from './invisibility';
import { Minimap } from './minimap';
import { MouthLayer, type MouthSoundKind } from './mouth-layer';
import { FrameGuard } from './frame-guard';
import { emptyCoverBody, setCoverBody, type MouthCoverBody } from './mouth-cover';
import { OrbLayer } from './orb-layer';
import { RadiusSmoother } from './radius-smoother';
import { CAMERA_ZOOM_RATE, MAX_SNAKE_RADIUS, OrbType, VIEW_HALF_DIAG } from '../net/constants.ts';
import { PredictedSnake, predictionConfig, type PredictionConfig } from './predicted';
import { isRemoteListed, RemoteSnake, shouldForgetRemote, SnapshotClock } from './remote';
import { createEyeTexture, EYE_FORWARD_FACTOR, SnakeRibbon } from './ribbon';
import { steerTargetForInput } from './steering';
import { interpolateTicks, TickPredictor, type TickEnv, type TickState } from './tick-predictor';
import { loadEmoteTextures, ORB_TEXTURE_SIZE } from './textures';
import { screenSoundCloseness, type ViewRect } from './util';

export type BonusTimerKind = 'speed' | 'slow' | 'invis' | 'zoom' | 'antizoom' | 'invert' | 'magnet';
const BONUS_TIMER_KINDS: readonly BonusTimerKind[] = ['speed', 'slow', 'invis', 'zoom', 'antizoom', 'invert', 'magnet'];

export interface GameCallbacks {
  onScore(score: number): void;
  onRank(rank: number, total: number): void;
  onEat(): void;
  /** Every frame has been failing for about a second. */
  onRenderStuck(): void;
  onEatRequest(foodId: number): void;
  onStopState(stopRemaining: number, cooldownRemaining: number): void;
  onBonusTimer(kind: BonusTimerKind, remainingSeconds: number): void;
  onMouthSound(kind: MouthSoundKind): void;
  /** A rival died in the visible area; closeness is 1 at center, 0 at a corner. */
  onOpponentDeath(closeness: number): void;
  /**
   * Control inversion started (true) or ended (false) for the live snake.
   * The server mirrors steering itself (pi - input) and re-anchors its stored
   * input at both boundaries; the input owner must mirror its pointer angle
   * the same way so the snake keeps its course.
   */
  onControlInvert(active: boolean): void;
  /**
   * Sends the steering input the prediction applied at server tick `tick`
   * (angleQ quantized, see quantizeInputAngle); false when the socket is
   * not open.
   */
  sendInput(tick: number, angleQ: number, boost: boolean): boolean;
}

interface EmoteView {
  sprite: Sprite;
  id: number; // -1 = hidden
  startedAt: number;
  hideAt: number;
}

interface RemoteEntry {
  entity: RemoteSnake;
  view: SnakeRibbon;
  name: Text;
  emote: EmoteView;
  invertIcon: Sprite;
  protected: boolean;
  invisible: boolean;
  /** Smoothed invisibility alpha (1 -> 0.02 on activation, back on expiry). */
  invisAlpha: number;
  inverted: boolean;
  /** World-space point between the eyes, updated by the render loop. */
  mouthX: number;
  mouthY: number;
  reverseAnim: ReverseAnim | null;
  /** Snapshot generation that last listed this snake. */
  seenGen: number;
}

// Slightly under one snapshot interval (100 ms at 10 Hz). Render time still
// falls between the two newest frames; near the end of an interval the remote
// path is extrapolated forward by up to 20 ms, which cuts the visible lag at
// the remote's head without visible stepping.
const INTERP_DELAY_MS = 90;
// Own snake prediction (protocol v23, see tick-predictor.ts): the snake is
// stepped once per server tick with the server's own integrator, ahead of
// the server by one round trip plus this margin, so that the input tagged
// with a tick reaches the server before it simulates that tick. The margin
// covers the server's tick processing, jitter and one render frame.
const INPUT_LEAD_MARGIN_MS = 30;
// Round trip assumed until the first pong: the first snapshot usually comes
// before it, and too short a lead makes the first inputs late. Too long a
// lead only queues them a little longer on the server.
const INITIAL_RTT_GUESS_MS = 100;
// How long the own snake keeps moving without a connection: the server keeps
// a dropped snake for 5 seconds (DisconnectGrace), after that it is gone.
const OFFLINE_COAST_MS = 5000;
// The predicted tick clock follows its target by running slightly faster or
// slower (at most this fraction), and jumps only when far behind.
const SIM_WARP_GAIN = 0.15;
const SIM_WARP_MAX = 0.1;
const SIM_RESYNC_TICKS = 10;
const SIM_MAX_COMMITS = 64;
// Input is sent when the quantized angle moves at least this much (1/65536
// turns, ~0.13°) or boost changes, and repeated at least this often.
const INPUT_ANGLE_EPSILON = 24;
const INPUT_HEARTBEAT_MS = 1000;
// Reconciliation ignores differences within the wire precision of the
// snapshot state: position within the u16 coordinate quantization (one step
// is about 0.6 units at the largest arena; a rounded point is off by up to
// ~0.71 of a step, and after a correction the predicted head carries one
// such rounding too, so two of them: ~1.42 steps), the u16 heading and the
// self record's turn velocity and speed units.
const RECONCILE_DEADBAND_STEPS = 1.5;
const RECONCILE_ANGLE_DEADBAND = 1e-3;
const RECONCILE_TURN_DEADBAND = 0.02;
const RECONCILE_SPEED_DEADBAND = 0.5;
// A correction larger than this is not drift: start the snake over.
const RECONCILE_RESET_DISTANCE = 400;

/** Point at fractional arc length t (0..1) along a head -> tail polyline. */
function pointAlongPath(path: Point[], t: number): Point {
  if (path.length === 0) return { x: 0, y: 0 };
  if (path.length === 1 || t <= 0) return path[0];
  let total = 0;
  for (let i = 1; i < path.length; i++) {
    total += Math.hypot(path[i].x - path[i - 1].x, path[i].y - path[i - 1].y);
  }
  if (total <= 1e-6 || t >= 1) return path[path.length - 1];
  const target = total * t;
  let acc = 0;
  for (let i = 1; i < path.length; i++) {
    const a = path[i - 1];
    const b = path[i];
    const seg = Math.hypot(b.x - a.x, b.y - a.y);
    if (seg <= 1e-9) continue;
    if (acc + seg >= target) {
      const u = (target - acc) / seg;
      return { x: a.x + (b.x - a.x) * u, y: a.y + (b.y - a.y) * u };
    }
    acc += seg;
  }
  return path[path.length - 1];
}

/** Interpolates two angles along the shortest arc. */
function lerpAngleShortest(from: number, to: number, t: number): number {
  let d = ((to - from + Math.PI) % (Math.PI * 2)) - Math.PI;
  if (d < -Math.PI) d += Math.PI * 2;
  return from + d * t;
}

interface ReverseAnim {
  startMs: number;
  endMs: number;
  x: number;
  y: number;
  angle: number;
}

// On-screen size of the active-inversion icon above the head (the emoji glyph
// occupies roughly half of the orb texture canvas).
const INVERT_ICON_SCREEN_PX = 52;
// Fade the whole arena/food/snakes layer in after Welcome/respawn so the
// first snapshots and textures have time to arrive smoothly.
const SCENE_FADE_IN_MS = 850;
const EMOTE_SIZE_PX = 34;
const EMOTE_FADE_MS = 160;
// Off-screen culling margin around the camera view: a fraction of the view
// size plus the widest snake body, plus room (in screen pixels) for the name,
// emote and inversion icon drawn above a head.
const CULL_VIEW_MARGIN = 0.25;
const CULL_LABEL_PAD_PX = 160;
// Mass-based zoom anchors past the spawn size: [HUD length (mass * 10), zoom
// factor]. The spawn anchor itself depends on Welcome.startMass.
const ZOOM_START_FACTOR = 1.5;
const ZOOM_ANCHORS: readonly (readonly [number, number])[] = [
  [5000, 1.0],
  [10000, 0.9],
  [50000, 0.5],
];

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

function serverTickState(self: SnakeState): TickState {
  return {
    x: self.head.x,
    y: self.head.y,
    angle: self.angle,
    turnVel: self.turnVel,
    speed: self.speed,
    mass: self.mass,
  };
}

export class Game {
  private app: Application;
  private callbacks: GameCallbacks;
  private minimap: Minimap;
  private root: HTMLElement;
  private initialized = false;

  private world = new Container();
  private backdrop = new ArenaBackdrop();
  private mouths = new MouthLayer((x, y, kind) => this.handleMouthSound(x, y, kind));
  private food = new FoodLayer((foodId) => this.callbacks.onEatRequest(foodId));
  private orbs = new OrbLayer();
  private snakeLayer = new Container();
  private fx = new FxLayer();
  private nameLayer = new Container();
  private emoteLayer = new Container();

  private welcome: Welcome | null = null;
  private cfg: PredictionConfig | null = null;
  private playerId = 0;
  private playRadius = 8000;
  private playRadiusTarget = 8000;
  private radiusSmoother = new RadiusSmoother(8000);
  private dead = false;

  // RMB slow ability (server-driven): slow remaining, cooldown remaining,
  // last snapshot values for local countdown between snapshots (10 Hz).
  private stopRemaining = 0;
  private stopCooldownRemaining = 0;
  private stopSnapshotRemaining = 0;
  private stopSnapshotCooldown = 0;
  private stopSnapshotAt = 0;
  private stopGateUntil = 0;
  /** Last reported stop state: 0 ready, +n stopped, -n cooldown (n = tenths + 1). */
  private lastStopState = NaN;
  private bonusKind: 'speed' | 'slow' | null = null;
  private bonusUntil = 0;
  // Last reported value of each bonus timer in tenths of a second (what the
  // HUD shows), indexed like BONUS_TIMER_KINDS; -1 = not reported since the
  // last clear.
  private lastBonusTenths: number[] = BONUS_TIMER_KINDS.map(() => -1);
  private reverseStopUntil = 0;
  private reverseAnim: ReverseAnim | null = null;
  private spawnProtected = false;
  private invisUntil = 0;
  private ownInvisAlpha = 1;
  private zoomBonusUntil = 0;
  private antiZoomUntil = 0;
  private readonly inversion = new ControlInversion();
  private magnetUntil = 0;

  private predicted: PredictedSnake | null = null;
  private ownView!: SnakeRibbon;
  private ownName = makeName('');
  private ownEmote: EmoteView | null = null;
  private ownInvertIcon!: Sprite;
  private emoteTextures: Texture[] = [];
  private eyeTexture: Texture | null = null;
  private tickMs = 1000 / 30;
  private readonly clock = new SnapshotClock();
  private sim: TickPredictor | null = null;
  /** Fractional predicted server tick; sim.tick is its integer part. */
  private simTickF = 0;
  // Last input sent (angleQ -1: none since the snake spawned).
  private sentAngleQ = -1;
  private sentBoost = false;
  private sentAtMs = 0;
  // Server tick deadlines (exclusive) of the RMB slow and the speed bonus,
  // from the latest snapshot's timers: the replay applies them per tick.
  private slowUntilTick = 0;
  private bonusUntilTick = 0;
  private bonusFactor = 1;
  private readonly simEnv: TickEnv = {
    slowed: (tick) => tick < this.slowUntilTick,
    speedFactor: (tick) => (tick < this.bonusUntilTick ? this.bonusFactor : 1),
  };
  private readonly previewState: TickState = { x: 0, y: 0, angle: 0, turnVel: 0, speed: 0, mass: 0 };
  private readonly simPoseOut = { x: 0, y: 0, angle: 0 };
  // Scratch buffer for the own body path, rewritten every frame.
  private readonly ownBody: Point[] = [];
  // Bodies that can hide a mouth this frame; the objects are pooled.
  private readonly mouthCoverBodies: MouthCoverBody[] = [];
  private readonly mouthCoverPool: MouthCoverBody[] = [];
  private readonly frameGuard: FrameGuard;
  /** performance.now() when the connection dropped, 0 while connected. */
  private connectionLostAt = 0;
  private roundTripMs = 0;
  private remotes = new Map<number, RemoteEntry>();
  /** Incremented per snapshot; entries not stamped with it were not listed. */
  private snapshotGen = 0;
  private readonly magnetTargetScratch: Point = { x: 0, y: 0 };

  private readonly resolveRemoteMouthTarget = (snakeId: number): Point | null => {
    const entry = this.remotes.get(snakeId);
    if (!entry) return null;
    this.magnetTargetScratch.x = entry.mouthX;
    this.magnetTargetScratch.y = entry.mouthY;
    return this.magnetTargetScratch;
  };

  private leaderboard: LeaderboardEntry[] = [];
  private controlAngle = 0;
  private controlBoost = false;
  private zoom = 1;
  private sceneFadeStart = 0;
  private cameraX = 0;
  private cameraY = 0;
  private cameraInitialized = false;
  private lastScore = -1;
  private lastRank = -1;
  private lastTotal = -1;
  private highlightId = 0;
  private highlightUntil = 0;
  // Camera view plus margin in world units, recomputed every frame.
  private readonly viewRect: ViewRect = { minX: 0, minY: 0, maxX: 0, maxY: 0 };

  constructor(root: HTMLElement, minimap: HTMLCanvasElement, callbacks: GameCallbacks) {
    this.root = root;
    this.minimap = new Minimap(minimap);
    this.callbacks = callbacks;
    this.frameGuard = new FrameGuard(() => callbacks.onRenderStuck());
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
      this.backdrop.background,
      this.backdrop.decor,
      this.backdrop.hazard,
      this.food.container,
      this.food.glintContainer,
      // Ground mouths sit above food but under every snake body; the overlay
      // marks mouths completely hidden under snake bodies.
      this.mouths.container,
      this.snakeLayer,
      this.mouths.overlay,
      this.fx.container,
      this.backdrop.border,
      this.nameLayer,
      this.emoteLayer,
      this.orbs.glowContainer,
      this.orbs.container,
    );
    this.app.stage.addChild(this.world);
    this.ownView = new SnakeRibbon(this.eyeTexture);
    this.snakeLayer.addChild(this.ownView);
    this.nameLayer.addChild(this.ownName);
    this.ownView.hide();
    this.ownName.visible = false;
    this.world.visible = false;

    this.food.init();
    this.orbs.init();
    // Not awaited: the ~1 MB mouth sheet must not hold back the menu.
    void this.mouths.init();
    this.emoteTextures = await loadEmoteTextures();
    this.ownEmote = this.createEmoteView();
    this.ownInvertIcon = this.createInvertIcon();
    // Pixi's own render callback is replaced: an exception in it would stop
    // the ticker just like one in frame().
    const step = (): void => this.frame(Math.min(this.app.ticker.deltaMS / 1000, 0.25));
    const render = (): void => this.app.render();
    this.app.ticker.remove(this.app.render, this.app);
    this.app.ticker.add(() => this.frameGuard.run(step, render));
    this.initialized = true;
  }

  private createEmoteView(): EmoteView {
    const sprite = new Sprite(this.emoteTextures[0]);
    sprite.anchor.set(0.5, 1);
    sprite.visible = false;
    sprite.alpha = 0;
    this.emoteLayer.addChild(sprite);
    return { sprite, id: -1, startedAt: 0, hideAt: 0 };
  }

  private createInvertIcon(): Sprite {
    const texture = this.orbs.texture(OrbType.invert);
    const sprite = new Sprite(texture);
    sprite.anchor.set(0.5, 0.5);
    sprite.visible = false;
    sprite.alpha = 0;
    this.emoteLayer.addChild(sprite);
    return sprite;
  }

  private updateInvertIcon(
    icon: Sprite,
    head: Point,
    radius: number,
    active: boolean,
    now: number,
    opacity = 1,
    hasEmote = false,
  ): void {
    if (!active) {
      icon.visible = false;
      icon.alpha = 0;
      return;
    }
    const texWidth = icon.texture.width || ORB_TEXTURE_SIZE;
    const pulse = 1 + Math.sin(now * 0.006 + 1.3) * 0.06;
    const scale = (INVERT_ICON_SCREEN_PX / texWidth) / this.zoom * pulse;
    icon.visible = true;
    icon.scale.set(scale);
    const bob = Math.sin(now * 0.005 + 1.3) * 2 / this.zoom;
    const lift = (hasEmote ? 86 : 52) / this.zoom;
    icon.position.set(head.x, head.y - radius - lift + bob);
    icon.alpha = opacity;
  }

  private applyEmote(view: EmoteView, id: number | null, now: number): void {
    if (id !== null && id >= 0 && id < this.emoteTextures.length) {
      if (view.id !== id) {
        view.id = id;
        view.startedAt = now;
        view.hideAt = 0;
        view.sprite.texture = this.emoteTextures[id];
        view.sprite.visible = true;
        view.sprite.alpha = 1;
      } else if (view.hideAt > 0) {
        view.hideAt = 0;
        view.startedAt = now;
      }
    } else if (view.id !== -1 && view.hideAt === 0) {
      view.hideAt = now;
    }
  }

  private updateEmote(view: EmoteView, head: Point, radius: number, now: number, opacity = 1): void {
    if (view.id === -1) return;
    let alpha = 1;
    if (view.hideAt > 0) {
      const fade = (now - view.hideAt) / EMOTE_FADE_MS;
      if (fade >= 1) {
        view.id = -1;
        view.hideAt = 0;
        view.sprite.visible = false;
        view.sprite.alpha = 0;
        return;
      }
      alpha = 1 - fade;
    }
    const age = Math.max(0, now - view.startedAt);
    let pop: number;
    if (age < 180) {
      const t = age / 180;
      const c1 = 1.70158;
      const c3 = c1 + 1;
      pop = 0.35 + 0.65 * (1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2));
    } else {
      pop = 1 + Math.sin(age * 0.006) * 0.03;
    }
    const texWidth = view.sprite.texture.width || 72;
    const scale = (EMOTE_SIZE_PX / texWidth) / this.zoom * pop;
    view.sprite.visible = true;
    view.sprite.scale.set(scale);
    const bob = Math.sin(now * 0.005 + view.id * 1.7) * 2 / this.zoom;
    view.sprite.position.set(head.x, head.y - radius - 34 / this.zoom + bob);
    view.sprite.alpha = alpha * opacity;
  }

  private hideEmote(view: EmoteView | null): void {
    if (!view) return;
    view.id = -1;
    view.hideAt = 0;
    view.sprite.visible = false;
    view.sprite.alpha = 0;
  }

  reset(welcome: Welcome): void {
    this.welcome = welcome;
    this.cfg = predictionConfig(welcome);
    this.sim = new TickPredictor(this.cfg, 1 / Math.max(1, welcome.tickRate));
    this.playerId = welcome.playerId;
    this.connectionLostAt = 0;
    this.playRadius = welcome.playRadius;
    this.playRadiusTarget = welcome.playRadius;
    this.radiusSmoother.reset(welcome.playRadius);
    this.dead = false;
    this.stopRemaining = 0;
    this.stopCooldownRemaining = 0;
    this.stopSnapshotRemaining = 0;
    this.stopSnapshotCooldown = 0;
    this.stopSnapshotAt = performance.now();
    this.stopGateUntil = 0;
    this.lastStopState = NaN;
    this.slowUntilTick = 0;
    this.bonusUntilTick = 0;
    this.bonusFactor = 1;
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.lastBonusTenths.fill(-1);
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.ownInvisAlpha = 1;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.inversion.resetForWelcome();
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    this.clearBonusTimers();
    this.predicted = null;
    this.tickMs = 1000 / Math.max(1, welcome.tickRate);
    this.clock.reset();
    this.cameraInitialized = false;
    this.fx.clear();
    this.highlightId = 0;
    this.highlightUntil = 0;
    this.leaderboard = [];
    this.lastScore = -1;
    this.lastRank = -1;
    this.lastTotal = -1;
    this.food.reset();
    this.orbs.clear();
    this.mouths.clear();
    this.mouths.setWelcome(welcome);
    this.clearRemotes();
    this.hideEmote(this.ownEmote);
    if (this.ownInvertIcon) this.ownInvertIcon.visible = false;
    this.ownView.hide();
    this.ownName.visible = false;
    this.backdrop.draw(welcome.playRadius, welcome.arenaRadius);
    this.world.visible = true;
    this.world.alpha = 0;
    this.sceneFadeStart = performance.now();
    this.zoom = this.targetZoomForMass(welcome.startMass);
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
    const now = performance.now();
    this.setPlayRadius(snapshot.playRadius, now);
    const serverMs = snapshot.tick * this.tickMs;
    this.clock.observe(serverMs, now);
    this.stopSnapshotRemaining = snapshot.stopRemaining;
    this.stopSnapshotCooldown = snapshot.stopCooldown;
    this.stopSnapshotAt = now;
    this.mouths.apply(snapshot.mouths, now, snapshot.mouthsLeftView);
    const gen = ++this.snapshotGen;
    const selfSnap = snapshot.snakes.find((s) => s.self || s.id === this.playerId) ?? null;

    for (const snake of snapshot.snakes) {
      if (snake.self || snake.id === this.playerId) continue;
      let entry = this.remotes.get(snake.id);
      if (!entry) {
        const entity = new RemoteSnake(this.cfg, snake, now, serverMs);
        const view = new SnakeRibbon(this.eyeTexture!);
        const name = makeName(snake.name);
        const emote = this.createEmoteView();
        const invertIcon = this.createInvertIcon();
        const entry: RemoteEntry = {
          entity,
          view,
          name,
          emote,
          invertIcon,
          protected: snake.protected,
          invisible: snake.invisible,
          invisAlpha: snake.invisible ? INVIS_ALPHA : 1,
          inverted: snake.inverted,
          mouthX: snake.head.x,
          mouthY: snake.head.y,
          reverseAnim: null,
          seenGen: gen,
        };
        this.remotes.set(snake.id, entry);
        this.snakeLayer.addChild(view);
        this.nameLayer.addChild(name);
        this.applyEmote(emote, snake.emote, now);
      } else {
        entry.entity.push(snake, now, serverMs);
        entry.seenGen = gen;
        entry.protected = snake.protected;
        entry.invisible = snake.invisible;
        entry.inverted = snake.inverted;
        if (entry.name.text !== snake.name) entry.name.text = snake.name;
        this.applyEmote(entry.emote, snake.emote, now);
      }
    }

    for (const [id, entry] of this.remotes) {
      if (!isRemoteListed(entry.seenGen, gen)) {
        // A snake missing from the snapshot may have turned invisible beyond
        // the server's reveal radius: hide it immediately instead of drawing
        // its last pose for the 500 ms retention window.
        this.hideRemoteVisuals(entry);
      }
      if (shouldForgetRemote(entry.seenGen, gen, now, entry.entity.lastSeen)) {
        this.disposeRemote(entry);
        this.remotes.delete(id);
      }
    }

    this.food.applySnapshot(snapshot, now, this.predicted, now < this.magnetUntil);
    this.orbs.apply(snapshot.orbs, now, this.roundTripMs);

    if (selfSnap) {
      this.spawnProtected = selfSnap.protected;
      this.invisUntil = selfSnap.invisible
        ? now + Math.max(0, snapshot.invisRemaining) * 1000
        : 0;
      this.zoomBonusUntil =
        snapshot.zoomRemaining > 0 ? now + snapshot.zoomRemaining * 1000 : 0;
      this.antiZoomUntil =
        snapshot.antiZoomRemaining > 0 ? now + snapshot.antiZoomRemaining * 1000 : 0;
      // The server ends the inversion at its own tick: this snapshot is about
      // half a round trip old, and so will be the pointer re-anchor sent at
      // the local end.
      this.inversion.syncFromSnapshot(now, snapshot.invertRemaining, this.roundTripMs);
      this.magnetUntil =
        snapshot.magnetRemaining > 0 ? now + snapshot.magnetRemaining * 1000 : 0;
      // Tick deadlines for the replay: the timers count ticks left from the
      // snapshot's tick, and each effect lasts while tick < its deadline.
      const ticksLeft = (seconds: number): number => Math.round((Math.max(0, seconds) * 1000) / this.tickMs);
      this.slowUntilTick = snapshot.tick + ticksLeft(snapshot.stopRemaining);
      this.bonusFactor = selfSnap.speedUp ? 1.2 : selfSnap.speedDown ? 0.8 : 1;
      this.bonusUntilTick = this.bonusFactor !== 1 ? snapshot.tick + ticksLeft(snapshot.bonusRemaining) : 0;
      const bonusKind: 'speed' | 'slow' | null = selfSnap.speedUp ? 'speed' : selfSnap.speedDown ? 'slow' : null;
      if (bonusKind !== this.bonusKind) {
        this.bonusKind = bonusKind;
        this.bonusUntil = 0;
      }
      if (bonusKind) {
        // Authoritative remaining time: collecting the same bonus again
        // restarts the countdown from the full 10 seconds.
        this.bonusUntil = now + Math.max(0, snapshot.bonusRemaining) * 1000;
      }
      if (this.ownEmote) this.applyEmote(this.ownEmote, selfSnap.emote, now);
      const score = selfSnap.score;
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
        this.startPrediction(snapshot.tick, selfSnap, now);
      } else {
        if (selfSnap.mass > previousMass + 0.15) this.callbacks.onEat();
        this.predicted.mass = selfSnap.mass;
        this.predicted.name = selfSnap.name;
        this.predicted.skin = selfSnap.skin;
        if (this.ownName.text !== selfSnap.name) this.ownName.text = selfSnap.name;
        // While the reverse animation runs the server still holds the old
        // pose; skip positional reconciliation until the flip completes.
        if (!this.reverseAnim) this.reconcileOwn(snapshot.tick, selfSnap, now);
      }
      if (this.lastScore !== score) {
        this.lastScore = score;
        this.callbacks.onScore(score);
      }
      if (this.lastRank !== snapshot.rank || this.lastTotal !== snapshot.total) {
        this.lastRank = snapshot.rank;
        this.lastTotal = snapshot.total;
        this.callbacks.onRank(snapshot.rank, snapshot.total);
      }
    } else if (this.ownEmote) {
      this.applyEmote(this.ownEmote, null, now);
    }

    this.updateMinimap(now, false);
  }

  applyOrbReverse(reverse: OrbReverse): void {
    const now = performance.now();
    // Account for the one-way delivery delay of the event so the animation
    // finishes when the server completes the swap.
    const durationMs = Math.max(0, reverse.freeze - this.roundTripMs / 2000) * 1000;
    if (reverse.snakeId === this.playerId) {
      if (this.predicted && !this.dead) {
        this.reverseAnim = {
          startMs: now,
          endMs: now + durationMs,
          x: reverse.x,
          y: reverse.y,
          angle: reverse.angle,
        };
        this.controlAngle = this.steerForInput(reverse.angle);
        this.reverseStopUntil = now + durationMs;
      }
      return;
    }
    const entry = this.remotes.get(reverse.snakeId);
    if (entry) {
      entry.reverseAnim = {
        startMs: now,
        endMs: now + durationMs,
        x: reverse.x,
        y: reverse.y,
        angle: reverse.angle,
      };
    }
  }

  private clearBonusTimers(): void {
    this.lastBonusTenths.fill(-1);
    for (const kind of BONUS_TIMER_KINDS) this.callbacks.onBonusTimer(kind, 0);
  }

  private bonusRemaining(kind: BonusTimerKind, now: number): number {
    switch (kind) {
      case 'speed':
        return this.bonusKind === 'speed' ? Math.max(0, (this.bonusUntil - now) / 1000) : 0;
      case 'slow':
        return this.bonusKind === 'slow' ? Math.max(0, (this.bonusUntil - now) / 1000) : 0;
      case 'invis':
        return Math.max(0, (this.invisUntil - now) / 1000);
      case 'zoom':
        return Math.max(0, (this.zoomBonusUntil - now) / 1000);
      case 'antizoom':
        return Math.max(0, (this.antiZoomUntil - now) / 1000);
      case 'invert':
        return this.inversion.remaining(now);
      case 'magnet':
        return Math.max(0, (this.magnetUntil - now) / 1000);
    }
  }

  // The HUD shows tenths of a second, so a timer is only reported when its
  // rounded value (or visibility) changes; nothing is allocated per frame.
  private reportBonusTimers(now: number): void {
    for (let i = 0; i < BONUS_TIMER_KINDS.length; i++) {
      const kind = BONUS_TIMER_KINDS[i];
      const remaining = this.bonusRemaining(kind, now);
      const shown = remaining > 0.05 ? remaining : 0;
      const tenths = shown > 0 ? Math.round(shown * 10) : 0;
      if (tenths === this.lastBonusTenths[i]) continue;
      this.lastBonusTenths[i] = tenths;
      this.callbacks.onBonusTimer(kind, shown);
    }
  }

  private finishSelfReverse(): void {
    const anim = this.reverseAnim;
    if (!anim) return;
    this.reverseAnim = null;
    this.reverseStopUntil = 0;
    if (this.predicted && !this.dead) {
      // Reverse the locally predicted pose at its own tail. Using the server's
      // older tail coordinates here (one latency behind the prediction) puts
      // the new head off the local trail and folds the body into a kink.
      const body = this.predicted.sampleBody(this.ownBody);
      let tail = body.length > 0 ? body[body.length - 1] : { x: anim.x, y: anim.y };
      let tailAngle = anim.angle;
      for (let i = body.length - 2; i >= 0; i -= 1) {
        const dx = tail.x - body[i].x;
        const dy = tail.y - body[i].y;
        if (dx * dx + dy * dy > 1e-6) {
          tailAngle = Math.atan2(dy, dx);
          break;
        }
      }
      this.predicted.reverse(tail.x, tail.y, tailAngle);
      // Follow the authoritative heading as the steering target; the tiny
      // local/server tangent difference is smoothed by normal prediction.
      this.controlAngle = this.steerForInput(anim.angle);
      // The server restarts from the reversed pose at base speed with no
      // turn velocity; restart the tick history the same way.
      if (this.sim?.ready) {
        this.sim.reset(this.sim.tick, {
          x: tail.x,
          y: tail.y,
          angle: tailAngle,
          turnVel: 0,
          speed: 0,
          mass: this.sim.state.mass,
        });
        this.simTickF = Math.min(this.simTickF, this.sim.tick + 0.999);
      }
    }
  }

  setLeaderboard(entries: LeaderboardEntry[]): void {
    this.leaderboard = entries;
    this.updateMinimap(performance.now(), true);
  }

  /** The socket dropped; the scene stays up while the client reconnects. */
  markConnectionLost(): void {
    if (this.connectionLostAt === 0) this.connectionLostAt = performance.now();
  }

  markDead(): void {
    this.dead = true;
    this.connectionLostAt = 0;
    this.predicted = null;
    this.sim?.clear();
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.ownInvisAlpha = 1;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.endControlInversion();
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    if (this.lastBonusTenths[0] !== -1) {
      this.clearBonusTimers();
    }
    this.food.cancelEatRequests();
    this.hideEmote(this.ownEmote);
    if (this.ownInvertIcon) this.ownInvertIcon.visible = false;
    this.ownView.hide();
    this.ownName.visible = false;
  }

  markRespawning(): void {
    this.dead = false;
    this.lastRank = -1;
    this.lastTotal = -1;
    this.predicted = null;
    this.sim?.clear();
    this.cameraInitialized = false;
    // A fresh snake has its slow ability ready.
    this.stopRemaining = 0;
    this.stopCooldownRemaining = 0;
    this.stopSnapshotRemaining = 0;
    this.stopSnapshotCooldown = 0;
    this.stopSnapshotAt = performance.now();
    this.stopGateUntil = 0;
    this.lastStopState = NaN;
    this.slowUntilTick = 0;
    this.bonusUntilTick = 0;
    this.bonusFactor = 1;
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.ownInvisAlpha = 1;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.endControlInversion();
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    this.clearBonusTimers();
    this.fx.clear();
    this.zoom = this.targetZoomForMass(this.welcome?.startMass ?? 30);
    this.hideEmote(this.ownEmote);
    if (this.ownInvertIcon) this.ownInvertIcon.visible = false;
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
    // Integer tenths instead of a toFixed string per frame (R24).
    const tenths = Math.round(this.stopCooldownRemaining * 10) + 1;
    const key = this.stopRemaining > 0.05 ? tenths : this.stopCooldownRemaining > 0.05 ? -tenths : 0;
    if (key === this.lastStopState) return;
    this.lastStopState = key;
    this.callbacks.onStopState(this.stopRemaining, this.stopCooldownRemaining);
  }

  /** Shows a short collision burst and outlines the snake that got us. */
  playDeathImpact(killerId: number): void {
    const x = this.predicted?.renderX ?? this.cameraX;
    const y = this.predicted?.renderY ?? this.cameraY;
    this.fx.setImpact(x, y, this.predicted?.radius ?? 20, performance.now());
    this.highlightId = killerId;
    this.highlightUntil = performance.now() + 900;
  }

  /** Forces the mouth that caught us to chew while the death screen waits. */
  playMouthDeathChew(): void {
    const now = performance.now();
    const points = this.predicted ? this.predicted.sampleBody(this.ownBody) : [{ x: this.cameraX, y: this.cameraY }];
    this.mouths.chewNearest(points, this.predicted?.radius ?? 20, now);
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
      this.fx.addPop(path, sample.radius, skinAt(sample.skin).color, now);
      if (!this.dead) {
        const zoom = Math.max(this.zoom, 0.01);
        const closeness = screenSoundCloseness(
          sample.head.x,
          sample.head.y,
          this.cameraX,
          this.cameraY,
          this.app.screen.width / (2 * zoom),
          this.app.screen.height / (2 * zoom),
        );
        if (closeness !== null) this.callbacks.onOpponentDeath(closeness);
      }
    }
    this.disposeRemote(entry);
    this.remotes.delete(id);
  }

  get ownMass(): number {
    return this.predicted?.mass ?? 0;
  }

  get ownAngle(): number | null {
    return this.predicted?.angle ?? null;
  }

  /** True while the control-inversion bonus swaps left and right controls. */
  get controlInverted(): boolean {
    return this.inversion.active(performance.now());
  }

  /**
   * Steering target for an input angle (and, as the mirror is its own
   * inverse, the input angle for a heading): pi - angle while inverted, the
   * same mirror the server applies.
   */
  steerForInput(angle: number): number {
    return steerTargetForInput(angle, this.controlInverted);
  }

  /**
   * The inversion orb was just collected: start mirroring now rather than at
   * the next snapshot, so the pointer re-anchor reaches the server sooner.
   */
  noteOrbPickup(orbType: number): void {
    if (orbType !== OrbType.invert) return;
    this.inversion.pickup(performance.now(), this.roundTripMs);
  }

  /** Reports inversion boundaries of the live snake (see onControlInvert). */
  private updateControlInversion(now: number): void {
    const active = this.inversion.poll(now, this.predicted !== null && !this.dead);
    if (active !== null) this.callbacks.onControlInvert(active);
  }

  /**
   * Death/menu/respawn ends inversion immediately. Mirror the pointer back
   * even though the snake is gone, so the next snake (or reconnect) starts
   * from the raw pointer angle instead of a stale mirrored one.
   */
  private endControlInversion(): void {
    if (this.inversion.end()) this.callbacks.onControlInvert(false);
  }

  setRoundTripMs(rttMs: number): void {
    if (!Number.isFinite(rttMs) || rttMs <= 0) return;
    const clamped = Math.min(800, rttMs);
    this.roundTripMs = this.roundTripMs <= 0 ? clamped : this.roundTripMs + (clamped - this.roundTripMs) * 0.25;
  }

  /** Predicted tick the snake should be at now (see INPUT_LEAD_MARGIN_MS). */
  private simTargetTick(now: number): number {
    const rtt = this.roundTripMs > 0 ? this.roundTripMs : INITIAL_RTT_GUESS_MS;
    return (this.clock.serverTimeAt(now) + rtt + INPUT_LEAD_MARGIN_MS) / this.tickMs;
  }

  /**
   * The input applied at the next tick: the last one sent unless the control
   * moved enough to be sent again. With send, the input is sent (tagged with
   * tick) when it changed or the heartbeat is due.
   */
  private tickInput(tick: number, send: boolean): { angle: number; boost: boolean } {
    const q = quantizeInputAngle(this.controlAngle);
    let diff = Math.abs(q - this.sentAngleQ);
    diff = Math.min(diff, 65536 - diff);
    const changed = this.sentAngleQ < 0 || diff >= INPUT_ANGLE_EPSILON || this.controlBoost !== this.sentBoost;
    let angleQ = changed ? q : this.sentAngleQ;
    let boost = changed ? this.controlBoost : this.sentBoost;
    if (send) {
      const now = performance.now();
      if (changed || now - this.sentAtMs >= INPUT_HEARTBEAT_MS) {
        if (this.callbacks.sendInput(tick, angleQ, boost)) {
          this.sentAngleQ = angleQ;
          this.sentBoost = boost;
          this.sentAtMs = now;
        } else if (this.sentAngleQ >= 0) {
          // Not sent: the server keeps applying the previous input.
          angleQ = this.sentAngleQ;
          boost = this.sentBoost;
        }
      }
    }
    return { angle: (angleQ / 65536) * Math.PI * 2, boost };
  }

  private commitTick(frozen: boolean): void {
    const sim = this.sim;
    if (!sim) return;
    const input = this.tickInput(sim.tick + 1, true);
    const steer = this.steerForInput(input.angle);
    if (frozen) sim.commitFrozen(steer, input.boost);
    else sim.commit(steer, input.boost, this.simEnv);
  }

  /** Head pose at the current fractional tick, between two tick states. */
  private simPose(): { x: number; y: number; angle: number } {
    const sim = this.sim!;
    const input = this.tickInput(sim.tick + 1, false);
    sim.preview(this.steerForInput(input.angle), input.boost, this.simEnv, this.previewState);
    const f = Math.min(1, Math.max(0, this.simTickF - sim.tick));
    interpolateTicks(sim.state, this.previewState, f, this.tickMs / 1000, this.simPoseOut);
    return this.simPoseOut;
  }

  /** Commits ticks up to the predicted tick clock (frozen: hold the pose). */
  private advanceSim(now: number, dt: number, frozen: boolean): void {
    const sim = this.sim;
    if (!sim || !sim.ready) return;
    const target = this.simTargetTick(now);
    const behind = target - this.simTickF;
    if (behind > SIM_RESYNC_TICKS) {
      this.simTickF = target;
    } else {
      const rate = 1 + Math.max(-SIM_WARP_MAX, Math.min(SIM_WARP_MAX, behind * SIM_WARP_GAIN));
      this.simTickF += ((dt * 1000) / this.tickMs) * rate;
    }
    let commits = 0;
    while (Math.floor(this.simTickF) > sim.tick && commits < SIM_MAX_COMMITS) {
      this.commitTick(frozen);
      commits++;
    }
    if (Math.floor(this.simTickF) > sim.tick) this.simTickF = sim.tick + 0.999;
  }

  /** Starts predicting from the server's state of a (re)spawned snake. */
  private startPrediction(tick: number, self: SnakeState, now: number): void {
    const sim = this.sim;
    if (!sim || !this.predicted) return;
    this.resetSim(tick, self, now, true);
    const pose = this.simPose();
    this.predicted.reset(pose.x, pose.y, pose.angle, self.mass, self.skin, self.name);
  }

  /**
   * Restarts the tick history at the server state and catches up to now.
   * Input sent now reaches the server only for the target tick, so the
   * ticks before it are stepped with the input the server already has: for
   * a new snake its spawn heading without boost (handleJoin/handleRespawn),
   * otherwise the last input sent.
   */
  private resetSim(tick: number, self: SnakeState, now: number, spawn: boolean): void {
    const sim = this.sim!;
    sim.reset(tick, serverTickState(self));
    if (spawn) this.sentAngleQ = -1;
    const heldSteer = spawn || this.sentAngleQ < 0 ? self.angle : this.steerForInput((this.sentAngleQ / 65536) * Math.PI * 2);
    const heldBoost = !spawn && this.sentAngleQ >= 0 && this.sentBoost;
    this.simTickF = Math.max(tick, this.simTargetTick(now));
    const last = Math.floor(this.simTickF);
    let commits = 0;
    while (last > sim.tick && commits < SIM_MAX_COMMITS) {
      if (sim.tick + 1 < last) sim.commit(heldSteer, heldBoost, this.simEnv);
      else this.commitTick(false);
      commits++;
    }
    this.simTickF = Math.min(this.simTickF, sim.tick + 0.999);
  }

  /**
   * Replays the ticks after the snapshot from the server's state. When the
   * result differs from the prediction the snake moves to it, behind a
   * decaying render offset (bent along the neck only, see applyCorrection).
   */
  private reconcileOwn(tick: number, self: SnakeState, now: number): void {
    const sim = this.sim;
    const predicted = this.predicted;
    if (!sim || !predicted || !this.welcome) return;
    const before = { x: predicted.x, y: predicted.y, angle: predicted.angle };
    const result = sim.reconcile(
      tick,
      serverTickState(self),
      this.simEnv,
      {
        position: ((2 * this.welcome.arenaRadius) / 65535) * RECONCILE_DEADBAND_STEPS,
        angle: RECONCILE_ANGLE_DEADBAND,
        turnVel: RECONCILE_TURN_DEADBAND,
        speed: RECONCILE_SPEED_DEADBAND,
      },
    );
    if (result === 'ok' || result === 'stale') return;
    if (result === 'reset') this.resetSim(tick, self, now, false);
    const after = this.simPose();
    const dx = after.x - before.x;
    const dy = after.y - before.y;
    if (Math.hypot(dx, dy) > RECONCILE_RESET_DISTANCE) {
      predicted.reset(after.x, after.y, after.angle, self.mass, self.skin, self.name);
      return;
    }
    const ds = predicted.applyCorrection(dx, dy);
    predicted.addVisualOffset(-dx, -dy, ds);
    let da = (after.angle - before.angle) % (Math.PI * 2);
    if (da > Math.PI) da -= Math.PI * 2;
    else if (da < -Math.PI) da += Math.PI * 2;
    predicted.angle = before.angle + da;
    predicted.addAngleOffset(-da);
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
      food: this.food.size,
      remotes,
    };
  }

  private remoteRenderServerMs(now: number): number {
    return this.clock.serverTimeAt(now) - INTERP_DELAY_MS;
  }

  private protectedBlinkAlpha(now: number): number {
    // Semi-transparent -> opaque blink while spawn protection is active.
    const wave = 0.5 + 0.5 * Math.sin((now / 280) * Math.PI * 2);
    return 0.35 + 0.65 * wave;
  }

  private frame(dt: number): void {
    if (!this.cfg || !this.welcome) return;
    const now = performance.now();
    this.mouthCoverBodies.length = 0;
    if (this.sceneFadeStart > 0) {
      const u = Math.min(1, Math.max(0, (now - this.sceneFadeStart) / SCENE_FADE_IN_MS));
      if (u >= 1) {
        this.world.alpha = 1;
        this.sceneFadeStart = 0;
      } else {
        this.world.alpha = u * u * (3 - 2 * u);
      }
    }
    if (this.reverseAnim && now >= this.reverseAnim.endMs) this.finishSelfReverse();
    this.backdrop.updateSweep(now);
    this.updatePlayRadius(dt, now);
    this.clock.advance(dt * 1000);
    const stopElapsed = Math.max(0, (now - this.stopSnapshotAt) / 1000);
    this.stopRemaining = Math.max(0, this.stopSnapshotRemaining - stopElapsed);
    this.stopCooldownRemaining = Math.max(0, this.stopSnapshotCooldown - stopElapsed);
    this.emitStopState();
    this.reportBonusTimers(now);
    const reverseFrozen = now < this.reverseStopUntil;
    this.updateControlInversion(now);
    // Without a connection the snake coasts only as long as the server keeps it.
    const offline = this.connectionLostAt > 0 && now - this.connectionLostAt > OFFLINE_COAST_MS;
    if (this.predicted && !this.dead && this.sim?.ready && !offline) {
      this.advanceSim(now, dt, reverseFrozen);
      if (!reverseFrozen) {
        const pose = this.simPose();
        this.predicted.followHead(pose.x, pose.y, pose.angle, this.sim.state.speed, dt);
      }
      this.food.scan(now, this.predicted, now < this.magnetUntil);
    }

    // Own snake body/head. During the reverse animation the head (eyes) slides
    // along the stationary body from head to tail without rotating.
    let ownBody: Point[] | null = null;
    let ownEye: Point | null = null;
    let ownEyeAngle = 0;
    if (this.predicted && !this.dead) {
      ownBody = this.predicted.sampleBody(this.ownBody);
      ownEye = ownBody[0];
      ownEyeAngle = this.predicted.renderAngle;
      if (this.reverseAnim) {
        const anim = this.reverseAnim;
        const span = Math.max(1, anim.endMs - anim.startMs);
        const p = Math.min(1, Math.max(0, (now - anim.startMs) / span));
        ownEye = pointAlongPath(ownBody, p);
        ownEyeAngle = lerpAngleShortest(this.predicted.angle, anim.angle, p);
      }
    }

    const screenW = this.app.screen.width;
    const screenH = this.app.screen.height;
    const mass = this.predicted?.mass ?? 20;
    const targetZoom = this.targetZoomForMass(
      mass,
      now < this.zoomBonusUntil,
      now < this.antiZoomUntil,
    );
    this.zoom += (targetZoom - this.zoom) * (1 - Math.exp(-dt * CAMERA_ZOOM_RATE));

    if (this.predicted && !this.dead) {
      const follow = 1 - Math.exp(-dt * 9);
      const camX = this.reverseAnim && ownEye ? ownEye.x : this.predicted.renderX;
      const camY = this.reverseAnim && ownEye ? ownEye.y : this.predicted.renderY;
      if (!this.cameraInitialized) {
        this.cameraX = camX;
        this.cameraY = camY;
        this.cameraInitialized = true;
      } else {
        this.cameraX += (camX - this.cameraX) * follow;
        this.cameraY += (camY - this.cameraY) * follow;
      }
    }

    this.world.scale.set(this.zoom);
    this.world.position.set(screenW / 2 - this.cameraX * this.zoom, screenH / 2 - this.cameraY * this.zoom);
    this.updateViewRect(screenW, screenH);

    const edgeScale = 1 / Math.max(this.zoom, 0.01);
    if (this.predicted && !this.dead && ownBody && ownEye) {
      const radius = this.predicted.radius;
      const invisible = now < this.invisUntil;
      this.ownInvisAlpha = stepInvisibilityAlpha(this.ownInvisAlpha, invisible, dt);
      const invisAlpha = this.ownInvisAlpha;
      this.ownView.render(
        ownBody,
        radius,
        skinAt(this.predicted.skin),
        this.controlBoost && (this.sim?.ready ? this.sim.state.mass : this.predicted.mass) > this.cfg.minBoostMass,
        false,
        ownEyeAngle,
        edgeScale,
        ownEye,
      );
      const ownAlpha = (this.spawnProtected ? this.protectedBlinkAlpha(now) : 1) * invisAlpha;
      this.ownView.alpha = ownAlpha;
      if (ownAlpha > 0.5) this.addMouthCover(ownBody, radius);
      if (this.ownName.text !== this.predicted.name) this.ownName.text = this.predicted.name;
      this.positionName(this.ownName, ownEye, radius);
      this.ownName.alpha = invisAlpha;
      this.ownName.visible = true;
      if (this.ownEmote) this.updateEmote(this.ownEmote, ownEye, radius, now, invisAlpha);
      this.updateInvertIcon(
        this.ownInvertIcon,
        ownEye,
        radius,
        this.inversion.active(now),
        now,
        invisAlpha,
        this.ownEmote?.sprite.visible ?? false,
      );
    } else {
      this.ownView.hide();
      this.ownName.visible = false;
      if (this.ownEmote) this.ownEmote.sprite.visible = false;
      this.ownInvertIcon.visible = false;
    }

    const renderServerMs = this.remoteRenderServerMs(now);
    for (const entry of this.remotes.values()) {
      if (entry.reverseAnim && now >= entry.reverseAnim.endMs) {
        const anim = entry.reverseAnim;
        entry.reverseAnim = null;
        entry.entity.reverse(anim.x, anim.y, anim.angle);
      }
      const highlighted = entry.entity.id === this.highlightId && now < this.highlightUntil;
      // During the death beat, snap the killer to its latest authoritative
      // pose so the contact that caused the death is visible.
      const sample = highlighted
        ? entry.entity.sample(entry.entity.latestServerMs())
        : entry.entity.render(renderServerMs, dt * 1000);
      if (sample) {
        const forward = sample.radius * EYE_FORWARD_FACTOR;
        entry.mouthX = sample.head.x + Math.cos(sample.angle) * forward;
        entry.mouthY = sample.head.y + Math.sin(sample.angle) * forward;
      }
      // render() above runs for off-screen snakes too: it advances the
      // smoothing filter, so a snake entering the view looks exactly as if
      // it had been drawn all along. Only the ribbon rebuild/upload and the
      // label updates are skipped while it is outside the view or absent from
      // the latest snapshot (invisible snakes are omitted beyond the reveal
      // radius, so unseen must never keep a stale full-opacity ghost visible).
      if (
        !isRemoteListed(entry.seenGen, this.snapshotGen) ||
        !sample ||
        !this.pathInView(sample.path, sample.radius)
      ) {
        this.hideRemoteVisuals(entry);
        continue;
      }
      let eyePoint = sample.head;
      let eyeAngle = sample.angle;
      if (entry.reverseAnim) {
        const anim = entry.reverseAnim;
        const span = Math.max(1, anim.endMs - anim.startMs);
        const p = Math.min(1, Math.max(0, (now - anim.startMs) / span));
        eyePoint = pointAlongPath(sample.path, p);
        eyeAngle = lerpAngleShortest(sample.angle, anim.angle, p);
      }
      entry.view.render(
        sample.path,
        sample.radius,
        skinAt(sample.skin),
        sample.boost,
        highlighted,
        eyeAngle,
        edgeScale,
        eyePoint,
      );
      // Remote snakes inherit normal alpha, and blink while spawn-protected;
      // the invisibility bonus fades the whole snake (and label/emote) to 2%
      // over one second and back over one second on expiry.
      entry.invisAlpha = stepInvisibilityAlpha(entry.invisAlpha, entry.invisible, dt);
      const invisAlpha = entry.invisAlpha;
      const viewAlpha = (entry.protected ? this.protectedBlinkAlpha(now) : 1) * invisAlpha;
      entry.view.alpha = viewAlpha;
      if (viewAlpha > 0.5) this.addMouthCover(sample.path, sample.radius);
      if (entry.name.text !== sample.name) entry.name.text = sample.name;
      entry.name.alpha = invisAlpha;
      entry.name.visible = true;
      this.positionName(entry.name, eyePoint, sample.radius);
      this.updateEmote(entry.emote, eyePoint, sample.radius, now, invisAlpha);
      this.updateInvertIcon(
        entry.invertIcon,
        eyePoint,
        sample.radius,
        entry.inverted,
        now,
        invisAlpha,
        entry.emote.sprite.visible,
      );
    }

    this.food.animate(now, this.viewRect, this.predicted, this.resolveRemoteMouthTarget);
    this.orbs.animate(now, dt, this.playRadiusTarget, this.roundTripMs);
    this.mouths.animate(now, this.viewRect, this.mouthCoverBodies);
    this.fx.draw(now);
    this.updateMinimap(now, false);
  }

  private addMouthCover(path: readonly Point[], radius: number): void {
    const i = this.mouthCoverBodies.length;
    const body = (this.mouthCoverPool[i] ??= emptyCoverBody());
    this.mouthCoverBodies.push(setCoverBody(body, path, radius));
  }

  /** Camera view in world units, grown by the culling margin. */
  private updateViewRect(screenW: number, screenH: number): void {
    const zoom = Math.max(this.zoom, 0.01);
    const viewW = screenW / zoom;
    const viewH = screenH / zoom;
    const pad = MAX_SNAKE_RADIUS + CULL_LABEL_PAD_PX / zoom;
    const halfW = viewW / 2 + viewW * CULL_VIEW_MARGIN + pad;
    const halfH = viewH / 2 + viewH * CULL_VIEW_MARGIN + pad;
    const v = this.viewRect;
    v.minX = this.cameraX - halfW;
    v.maxX = this.cameraX + halfW;
    v.minY = this.cameraY - halfH;
    v.maxY = this.cameraY + halfH;
  }

  /** True when the bounding box of a body path (plus radius) meets the view. */
  private pathInView(path: Point[], radius: number): boolean {
    let minX = Infinity;
    let minY = Infinity;
    let maxX = -Infinity;
    let maxY = -Infinity;
    for (let i = 0; i < path.length; i++) {
      const p = path[i];
      if (p.x < minX) minX = p.x;
      if (p.x > maxX) maxX = p.x;
      if (p.y < minY) minY = p.y;
      if (p.y > maxY) maxY = p.y;
    }
    const v = this.viewRect;
    return maxX + radius >= v.minX && minX - radius <= v.maxX && maxY + radius >= v.minY && minY - radius <= v.maxY;
  }

  playOrbBlast(x: number, y: number, radius: number): void {
    this.fx.addBlast(x, y, radius, performance.now());
  }

  /**
   * Automatic zoom only (no user zoom controls), non-linear by snake size (mass * 10)
   * (mass * 10). Zoom-out percentage = (1 - zoomFactor) * 100:
   *   spawn -> -50% (close-up), 5,000 -> 0%, 10,000 -> +10%,
   *   50,000 -> +50% (max far, factor 0.5).
   * The zoom bonus always pulls the camera away (zoom out): it adds +50
   * percentage points of zoom-out distance, capped at +50% (factor floor
   * 0.5): e.g. -40% -> +10%, -10% -> +40%, +40% -> +50%.
   * Anti-zoom is the exact opposite: it narrows visibility by -50pp of
   * zoom-out distance, capped at -50% (factor ceiling 1.5): e.g. +40% ->
   * -10%, +10% -> -40%, -40% -> -50%. The server clears the opposite
   * timer on a pickup, so zoom and anti-zoom are never active together.
   */
  private targetZoomForMass(mass: number, zoomBonus = false, antiZoom = false): number {
    const screenW = this.app.screen.width;
    const targetWorldWidth = Math.min(1600, Math.max(650, screenW * 0.9));
    const baseZoom = screenW / targetWorldWidth;
    const startSize = (this.welcome?.startMass ?? 30) * 10;
    const size = Math.max(0, mass * 10);
    // Anchors: [startSize, ZOOM_START_FACTOR] followed by ZOOM_ANCHORS.
    let zoomFactor = ZOOM_ANCHORS[ZOOM_ANCHORS.length - 1][1];
    if (size <= startSize) {
      zoomFactor = ZOOM_START_FACTOR;
    } else {
      let prevSize = startSize;
      let prevFactor = ZOOM_START_FACTOR;
      for (let i = 0; i < ZOOM_ANCHORS.length; i++) {
        const [endSize, endFactor] = ZOOM_ANCHORS[i];
        if (size <= endSize) {
          const t = (size - prevSize) / Math.max(1, endSize - prevSize);
          zoomFactor = prevFactor + (endFactor - prevFactor) * t;
          break;
        }
        prevSize = endSize;
        prevFactor = endFactor;
      }
    }
    const factorDelta = (antiZoom ? 0.5 : 0) - (zoomBonus ? 0.5 : 0);
    if (factorDelta !== 0) {
      zoomFactor = Math.min(1.5, Math.max(0.5, zoomFactor + factorDelta));
    }
    // The server sends what lies within VIEW_HALF_DIAG / zoomFactor (+ a
    // margin) of the head. Very tall windows zoom in a little so the screen
    // corners never fall outside it (a 4:3 or wider window is unaffected).
    const screenH = this.app.screen.height;
    const minZoom = (0.5 * Math.hypot(screenW, screenH) * zoomFactor) / VIEW_HALF_DIAG;
    return Math.max(baseZoom * zoomFactor, minZoom);
  }

  private positionName(label: Text, head: Point, radius: number): void {
    label.position.set(head.x, head.y - radius - 12 / this.zoom);
    label.scale.set(1 / this.zoom);
  }

  // The server updates the playable circle smoothly as players join and
  // leave; the rendered backdrop follows it with velocity feed-forward and a
  // critically damped correction so 10 Hz snapshots never make the border or
  // the red hazard tint pulse between updates.
  private setPlayRadius(radius: number, now: number): void {
    if (!Number.isFinite(radius) || radius <= 0) return;
    this.playRadiusTarget = radius;
    this.radiusSmoother.setTarget(radius, now);
  }

  private updatePlayRadius(dt: number, now: number): void {
    const next = this.radiusSmoother.step(dt, now);
    if (next === this.playRadius) return;
    this.playRadius = next;
    this.backdrop.resize(next, this.welcome?.arenaRadius);
  }

  /** True when at least part of the mouth's sprite is inside the camera view. */
  private mouthOnScreen(x: number, y: number): boolean {
    const zoom = Math.max(this.zoom, 0.01);
    const halfW = this.app.screen.width / (2 * zoom);
    const halfH = this.app.screen.height / (2 * zoom);
    const r = this.mouths.radius;
    return (
      x + r >= this.cameraX - halfW &&
      x - r <= this.cameraX + halfW &&
      y + r >= this.cameraY - halfH &&
      y - r <= this.cameraY + halfH
    );
  }

  private handleMouthSound(x: number, y: number, kind: MouthSoundKind): void {
    if (this.dead) return;
    if (!this.mouthOnScreen(x, y)) return;
    this.callbacks.onMouthSound(kind);
  }

  /** Hides a remote's visuals without dropping its interpolation buffer. */
  private hideRemoteVisuals(entry: RemoteEntry): void {
    entry.view.hide();
    entry.name.visible = false;
    entry.emote.sprite.visible = false;
    entry.invertIcon.visible = false;
  }

  /** Destroys every display object owned by a remote snake entry. */
  private disposeRemote(entry: RemoteEntry): void {
    entry.view.dispose();
    entry.name.destroy();
    entry.emote.sprite.destroy();
    entry.invertIcon.destroy();
  }

  private clearRemotes(): void {
    for (const entry of this.remotes.values()) this.disposeRemote(entry);
    this.remotes.clear();
  }

  private updateMinimap(now: number, force: boolean): void {
    this.minimap.update(now, force, this.playRadius, this.leaderboard, this.playerId, this.predicted);
  }
}
