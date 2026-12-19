// Pixi's eval-free polyfill (the export name is historical: it replaces
// generated sync functions with non-eval equivalents so a strict CSP works).
import 'pixi.js/unsafe-eval';
import { Application, Container, Graphics, Sprite, Text, Texture } from 'pixi.js';
import type { FoodState, LeaderboardEntry, OrbReverse, OrbState, Point, Snapshot, Welcome } from '../net/protocol';
import { FOOD_COLORS, foodDisplayColor, skinAt } from './config';
import { PredictedSnake, predictionConfig, type PredictionConfig } from './predicted';
import { RemoteSnake, SnapshotClock } from './remote';
import { createEyeTexture, EYE_FORWARD_FACTOR, SnakeRibbon } from './ribbon';

export type BonusTimerKind = 'speed' | 'slow' | 'invis' | 'zoom' | 'antizoom' | 'invert' | 'magnet';
const BONUS_TIMER_KINDS: readonly BonusTimerKind[] = ['speed', 'slow', 'invis', 'zoom', 'antizoom', 'invert', 'magnet'];

export interface GameCallbacks {
  onScore(score: number, mass: number): void;
  onRank(rank: number, total: number): void;
  onEat(): void;
  onEatRequest(foodId: number): void;
  onStopState(stopRemaining: number, cooldownRemaining: number): void;
  onBonusTimer(kind: BonusTimerKind, remainingSeconds: number): void;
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
  inverted: boolean;
  reverseAnim: ReverseAnim | null;
}

interface PopEffect {
  path: Point[];
  center: Point;
  radius: number;
  color: number;
  start: number;
}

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
}

interface BlastEffect {
  x: number;
  y: number;
  radius: number;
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
  fadeStart: number;
  fadeDuration: number;
  fadeGlintAlpha: number;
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
// Keep in sync with the first-place leaderboard color.
const LEADER_FIRST_COLOR = '#ff4d5e';

// Rotating radar sweep: visible in the arena and mirrored on the minimap.
const RADAR_SWEEP_SPEED = (Math.PI * 2) / 20000; // radians per millisecond (20 s per turn)
const RADAR_SWEEP_TRAIL = 0.62; // trailing wedge width in radians

// Must match the server: the full visual radius of a food pellet
// (diameter = 5 + 9*value, capped at 50, so radius = 2.5 + 4.5*value).
function foodCoreRadius(value: number): number {
  return Math.min(25, 2.5 + 4.5 * Math.max(0.1, value));
}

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

const FOOD_TEXTURE_SIZE = 128;
const FOOD_GLINT_TEXTURE_SIZE = 64;
const ORB_RADIUS = 15; // must match server orbRadius (50% larger than 10)
// 192px canvas gives the emoji room for its soft glow; the scale keeps the
// emoji itself the same world size as before (96px glyph * 15/64).
const ORB_TEXTURE_SIZE = 192;
const ORB_EMOJI_FONT_PX = 96;
const ORB_SCALE = ORB_RADIUS / 64;
// Orbs rock +-15 degrees around their heading.
const ORB_WOBBLE_RADIANS = (15 * Math.PI) / 180;
// Reverse and magnet orbs also spin continuously around their own center.
const ORB_SPIN_SPEED = 1.8; // rad/s
const ORB_TYPE_REVERSE = 3;
const ORB_TYPE_MAGNET = 6;
const ORB_TYPE_INVERT = 10;
// On-screen size of the active-inversion icon above the head (the emoji glyph
// occupies roughly half of the orb texture canvas).
const INVERT_ICON_SCREEN_PX = 52;
// Orbs move up to 300 units/s while snapshots arrive at 10 Hz. Render them at
// the extrapolated current server position (using the velocity sent in the
// snapshot) so visual contact with the head matches the server's edge-to-edge
// orb collision instead of lagging behind by a whole snapshot interval.
const ORB_EXTRAPOLATION_MAX_MS = 220;
const ORB_CORRECTION_RATE = 30; // 1/s, decay of snapshot correction offsets
const BLAST_DURATION_MS = 520;
// Fade the whole arena/food/snakes layer in after Welcome/respawn so the
// first snapshots and textures have time to arrive smoothly.
const SCENE_FADE_IN_MS = 850;
// 98% transparency (fully transparent-looking ghost) while invisibility is active.
const INVIS_ALPHA = 0.02;
const ORB_STYLES = [
  {
    ball: ['rgba(255,243,205,0.96)', 'rgba(255,166,92,0.72)', 'rgba(126,40,30,0.7)', 'rgba(38,12,18,0.93)'],
    edge: 'rgba(255,190,110,0.9)',
    glow: 'rgba(255,205,120,0.85)',
    emoji: '💣',
  },
  {
    ball: ['rgba(236,255,214,0.96)', 'rgba(120,238,190,0.72)', 'rgba(20,104,92,0.7)', 'rgba(8,32,38,0.93)'],
    edge: 'rgba(145,255,220,0.9)',
    glow: 'rgba(160,255,225,0.85)',
    emoji: '⚡',
  },
  {
    ball: ['rgba(224,244,255,0.96)', 'rgba(122,176,255,0.72)', 'rgba(34,65,138,0.7)', 'rgba(12,20,48,0.93)'],
    edge: 'rgba(155,205,255,0.9)',
    glow: 'rgba(170,215,255,0.85)',
    emoji: '🐌',
  },
  {
    ball: ['rgba(255,230,250,0.96)', 'rgba(240,140,230,0.72)', 'rgba(104,32,112,0.7)', 'rgba(31,10,38,0.93)'],
    edge: 'rgba(255,170,240,0.9)',
    glow: 'rgba(255,150,230,0.85)',
    emoji: '↺',
  },
  {
    ball: ['rgba(235,242,255,0.96)', 'rgba(158,178,255,0.72)', 'rgba(58,72,152,0.7)', 'rgba(18,22,54,0.93)'],
    edge: 'rgba(190,205,255,0.9)',
    glow: 'rgba(180,198,255,0.85)',
    emoji: '👀',
  },
  {
    ball: ['rgba(240,255,250,0.96)', 'rgba(150,230,225,0.72)', 'rgba(45,110,125,0.7)', 'rgba(12,30,42,0.93)'],
    edge: 'rgba(175,235,240,0.9)',
    glow: 'rgba(160,235,245,0.85)',
    emoji: '🔍',
  },
  {
    ball: ['rgba(255,235,240,0.96)', 'rgba(255,140,170,0.72)', 'rgba(140,35,70,0.7)', 'rgba(42,12,26,0.93)'],
    edge: 'rgba(255,160,190,0.9)',
    glow: 'rgba(255,130,170,0.85)',
    emoji: '🧲',
  },
  {
    ball: ['rgba(255,240,245,0.96)', 'rgba(255,160,190,0.72)', 'rgba(150,45,85,0.7)', 'rgba(45,12,28,0.93)'],
    edge: 'rgba(255,180,205,0.9)',
    glow: 'rgba(255,150,190,0.85)',
    emoji: '🎂',
  },
  {
    ball: ['rgba(245,232,214,0.96)', 'rgba(190,140,90,0.72)', 'rgba(95,60,30,0.7)', 'rgba(30,18,8,0.93)'],
    edge: 'rgba(220,175,120,0.9)',
    glow: 'rgba(205,150,90,0.85)',
    emoji: '💩',
  },
  {
    ball: ['rgba(232,226,255,0.96)', 'rgba(150,125,245,0.72)', 'rgba(62,45,140,0.7)', 'rgba(18,12,42,0.93)'],
    edge: 'rgba(185,165,255,0.9)',
    glow: 'rgba(155,120,255,0.85)',
    emoji: '👁️‍🗨️',
  },
  {
    ball: ['rgba(255,245,220,0.96)', 'rgba(255,195,110,0.72)', 'rgba(150,95,35,0.7)', 'rgba(42,26,10,0.93)'],
    edge: 'rgba(255,215,140,0.9)',
    glow: 'rgba(255,200,110,0.85)',
    emoji: '💫',
  },
] as const;
// Magnet bonus radius: matches orbMagnetRadius in server/internal/game/orbs.go.
const MAGNET_RADIUS = 200;
const MAGNET_RADIUS_SQ = MAGNET_RADIUS * MAGNET_RADIUS;
// Removed/expired pellets fade their opacity to zero before disposal.
const FOOD_FADE_MS = 420;
// Visual suction starts this far (world units) beyond normal eat reach so the
// pellet visibly flies into the mouth instead of vanishing under the head.
const FOOD_MAGNET_MARGIN = 46;
// Reaction PNGs in client/public/emotes: id 0..9 corresponds to keys 1..9,0.
const EMOTE_TEXTURE_FILES = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '0'] as const;
const EMOTE_SIZE_PX = 34;
const EMOTE_FADE_MS = 160;

function seed01(id: number, salt: number): number {
  let h = (Math.imul(id, 0x9e3779b1) ^ Math.imul(salt + 1, 0x85ebca6b)) >>> 0;
  h ^= h >>> 16;
  h = Math.imul(h, 0x7feb352d) >>> 0;
  h ^= h >>> 15;
  h = Math.imul(h, 0x846ca68b) >>> 0;
  h ^= h >>> 16;
  return (h >>> 0) / 4294967296;
}

// Visual diameter is linear in the reward (raw value * 10 = displayed score
// units): 1 point -> 5.9 px, 5 points -> 9.5 px, 50 points -> 50 px. No
// jitter or per-kind multipliers so equal rewards always look equal.
function foodVisualDiameter(food: FoodState): number {
  const value = Math.max(0.1, food.value);
  return Math.min(50, 5 + 9 * value);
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
  private orbGlowLayer = new Container();
  private orbLayer = new Container();
  private snakeLayer = new Container();
  private fxLayer = new Container();
  private fxGfx = new Graphics();
  private borderLayer = new Graphics();
  private nameLayer = new Container();
  private emoteLayer = new Container();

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
  private speedBonusFactor = 1;
  private bonusKind: 'speed' | 'slow' | null = null;
  private bonusUntil = 0;
  private lastBonusShown = '';
  private reverseStopUntil = 0;
  private reverseAnim: ReverseAnim | null = null;
  private spawnProtected = false;
  private invisUntil = 0;
  private zoomBonusUntil = 0;
  private antiZoomUntil = 0;
  private invertUntil = 0;
  private magnetUntil = 0;

  private predicted: PredictedSnake | null = null;
  private ownView!: SnakeRibbon;
  private ownName = makeName('');
  private ownEmote: EmoteView | null = null;
  private ownInvertIcon!: Sprite;
  private emoteTextures: Texture[] = [];
  private eyeTexture: Texture | null = null;
  private fixedAccumulator = 0;
  private tickMs = 1000 / 30;
  private readonly clock = new SnapshotClock();
  private headHistory: { t: number; x: number; y: number }[] = [];
  private roundTripMs = 0;
  private foodTextures = new Map<number, Texture>();
  private foodGlintTexture: Texture | null = null;
  private orbTextures = new Map<number, Texture>();
  private orbGlowTextures = new Map<number, Texture>();
  private orbVisuals = new Map<number, OrbVisual>();
  private blasts: BlastEffect[] = [];
  private foodSprites = new Map<number, Sprite>();
  private foodVisuals = new Map<number, FoodVisual>();
  private fadingFoods = new Set<FoodVisual>();
  private foodInfo = new Map<number, FoodState>();
  private eatRequestedAt = new Map<number, number>();
  private lastEatScan = 0;
  private remotes = new Map<number, RemoteEntry>();

  private leaderboard: LeaderboardEntry[] = [];
  private controlAngle = 0;
  private controlBoost = false;
  private zoom = 1;
  private sceneFadeStart = 0;
  private cameraX = 0;
  private cameraY = 0;
  private cameraInitialized = false;
  private lastMinimap = 0;
  private lastScore = -1;
  private lastRank = -1;
  private lastTotal = -1;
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
      this.emoteLayer,
      this.orbGlowLayer,
      this.orbLayer,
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

    for (const color of FOOD_COLORS) {
      this.foodTextures.set(color, this.createFoodTexture(color));
    }
    this.foodGlintTexture = this.createFoodGlintTexture();
    for (let type = 0; type < ORB_STYLES.length; type++) {
      this.orbTextures.set(type, this.createOrbTexture(type));
      if (type !== 0) this.orbGlowTextures.set(type, this.createOrbGlowTexture(type));
    }
    await this.loadEmoteTextures();
    this.ownEmote = this.createEmoteView();
    this.ownInvertIcon = this.createInvertIcon();
    this.app.ticker.add(() => this.frame(Math.min(this.app.ticker.deltaMS / 1000, 0.25)));
    this.initialized = true;
  }

  private createFoodTexture(color: number): Texture {
    const size = FOOD_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    const cr = (color >> 16) & 0xff;
    const cg = (color >> 8) & 0xff;
    const cb = color & 0xff;
    const lighten = (amount: number) =>
      `rgb(${Math.round(cr + (255 - cr) * amount)},${Math.round(cg + (255 - cg) * amount)},${Math.round(cb + (255 - cb) * amount)})`;
    const darken = (amount: number) =>
      `rgb(${Math.round(cr * (1 - amount))},${Math.round(cg * (1 - amount))},${Math.round(cb * (1 - amount))})`;

    if (ctx) {
      const half = size / 2;
      const R = half;
      // Dark blue outline disc: defines the outer edge of every pellet and
      // keeps all inner color/glow strictly inside it.
      const outline = ctx.createRadialGradient(half, half, 0, half, half, R);
      outline.addColorStop(0, 'rgba(9,25,56,1)');
      outline.addColorStop(0.96, 'rgba(9,25,56,1)');
      outline.addColorStop(0.985, 'rgba(9,25,56,0.85)');
      outline.addColorStop(1, 'rgba(9,25,56,0)');
      ctx.fillStyle = outline;
      ctx.fillRect(0, 0, size, size);

      // Slither-style glossy bead: shaded sphere lit from the top-left with a
      // bright specular spot and a darker lower-right rim. The pellet's
      // opaque core stays unblurred past 50% of the radius; only the outer rim
      // feathers softly into the dark blue outline.
      const pellet = document.createElement('canvas');
      pellet.width = size;
      pellet.height = size;
      const pctx = pellet.getContext('2d');
      if (pctx) {
        const sphereR = R * 0.9;
        const sx = half - R * 0.2;
        const sy = half - R * 0.22;
        pctx.save();
        pctx.beginPath();
        pctx.arc(half, half, sphereR, 0, Math.PI * 2);
        pctx.clip();
        const sphere = pctx.createRadialGradient(sx, sy, R * 0.04, half + R * 0.04, half + R * 0.06, R * 1.08);
        sphere.addColorStop(0, lighten(0.72));
        sphere.addColorStop(0.3, lighten(0.26));
        sphere.addColorStop(0.6, `rgb(${cr},${cg},${cb})`);
        sphere.addColorStop(0.85, darken(0.28));
        sphere.addColorStop(1, darken(0.5));
        pctx.fillStyle = sphere;
        pctx.fillRect(0, 0, size, size);

        // Glossy top-left highlight + faint bounce light on the lower right.
        const gx = half - R * 0.32;
        const gy = half - R * 0.36;
        const spec = pctx.createRadialGradient(gx, gy, 0, gx, gy, R * 0.34);
        spec.addColorStop(0, 'rgba(255,255,255,0.8)');
        spec.addColorStop(0.35, 'rgba(255,255,255,0.3)');
        spec.addColorStop(1, 'rgba(255,255,255,0)');
        pctx.fillStyle = spec;
        pctx.fillRect(0, 0, size, size);

        const bx = half + R * 0.34;
        const by = half + R * 0.36;
        const bounce = pctx.createRadialGradient(bx, by, 0, bx, by, R * 0.32);
        bounce.addColorStop(0, 'rgba(255,255,255,0.12)');
        bounce.addColorStop(1, 'rgba(255,255,255,0)');
        pctx.fillStyle = bounce;
        pctx.fillRect(0, 0, size, size);
        pctx.restore();

        // Feather the outer colored rim into the outline (destination-in).
        pctx.globalCompositeOperation = 'destination-in';
        const mask = pctx.createRadialGradient(half, half, 0, half, half, sphereR);
        mask.addColorStop(0, 'rgba(0,0,0,1)');
        mask.addColorStop(0.78, 'rgba(0,0,0,1)');
        mask.addColorStop(0.9, 'rgba(0,0,0,0.72)');
        mask.addColorStop(0.97, 'rgba(0,0,0,0.28)');
        mask.addColorStop(1, 'rgba(0,0,0,0)');
        pctx.fillStyle = mask;
        pctx.fillRect(0, 0, size, size);
        ctx.drawImage(pellet, 0, 0);
      }
    }
    return Texture.from(canvas);
  }

  private async loadEmoteTextures(): Promise<void> {
    const load = async (key: string): Promise<Texture> => {
      try {
        const img = new Image();
        img.src = `/emotes/${key}.png`;
        await img.decode();
        return Texture.from(img);
      } catch {
        // Fallback if a PNG is missing so emotes still work as plain digits.
        const canvas = document.createElement('canvas');
        canvas.width = 72;
        canvas.height = 72;
        const ctx = canvas.getContext('2d');
        if (ctx) {
          ctx.fillStyle = '#ffffff';
          ctx.font = 'bold 52px sans-serif';
          ctx.textAlign = 'center';
          ctx.textBaseline = 'middle';
          ctx.fillText(key, 36, 38);
        }
        return Texture.from(canvas);
      }
    };
    this.emoteTextures = await Promise.all(EMOTE_TEXTURE_FILES.map((key) => load(key)));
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
    const texture = this.orbTextures.get(ORB_TYPE_INVERT) ?? this.orbTextures.get(0);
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

  /** Additive soft halo drawn over each pellet for the twinkle pulse. */
  private createFoodGlintTexture(): Texture {
    const size = FOOD_GLINT_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const half = size / 2;
      const halo = ctx.createRadialGradient(half, half, 0, half, half, half);
      halo.addColorStop(0, 'rgba(255,255,255,0.65)');
      halo.addColorStop(0.32, 'rgba(255,255,255,0.38)');
      halo.addColorStop(0.62, 'rgba(255,255,255,0.16)');
      halo.addColorStop(0.85, 'rgba(255,255,255,0.04)');
      halo.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = halo;
      ctx.fillRect(0, 0, size, size);
    }
    return Texture.from(canvas);
  }

  private createOrbTexture(type: number): Texture {
    const style = ORB_STYLES[type] ?? ORB_STYLES[0];
    const size = ORB_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const c = size / 2;
      ctx.save();
      ctx.clearRect(0, 0, size, size);
      // Only the picture flies — no coloured circle/ball behind it. Bomb keeps
      // its baked glow (exception); speed/slow use the pulsing glow sprite.
      ctx.globalAlpha = 1;
      ctx.fillStyle = '#ffffff';
      if (type === 0) {
        ctx.shadowColor = style.glow;
        ctx.shadowBlur = Math.round(ORB_EMOJI_FONT_PX * 0.21);
      }
      ctx.font = `${type === 2 ? Math.round(ORB_EMOJI_FONT_PX * 0.8) : ORB_EMOJI_FONT_PX}px "Segoe UI Emoji","Apple Color Emoji","Noto Color Emoji",sans-serif`;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(style.emoji, c, c + 4);
      ctx.restore();
    }
    return Texture.from(canvas);
  }

  private createOrbGlowTexture(type: number): Texture {
    const style = ORB_STYLES[type] ?? ORB_STYLES[0];
    const size = ORB_TEXTURE_SIZE;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx) {
      const c = size / 2;
      const glowColor = (alpha: number) => style.glow.replace(/[\d.]+\)$/, `${alpha})`);
      // Soft circular halo with no emoji silhouette: just a lamp-like glow
      // behind the picture (its brightness flickers in animateOrbs).
      const halo = ctx.createRadialGradient(c, c, 0, c, c, c);
      halo.addColorStop(0, glowColor(0.95));
      halo.addColorStop(0.24, glowColor(0.72));
      halo.addColorStop(0.48, glowColor(0.34));
      halo.addColorStop(0.72, glowColor(0.1));
      halo.addColorStop(1, glowColor(0));
      ctx.fillStyle = halo;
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
    this.speedBonusFactor = 1;
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.lastBonusShown = '';
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.invertUntil = 0;
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    this.clearBonusTimers();
    this.predicted = null;
    this.fixedAccumulator = 0;
    this.headHistory = [];
    this.tickMs = 1000 / Math.max(1, welcome.tickRate);
    this.clock.reset();
    this.cameraInitialized = false;
    this.impact = null;
    this.pops = [];
    this.blasts = [];
    this.highlightId = 0;
    this.highlightUntil = 0;
    this.fxGfx.clear();
    this.foodInfo.clear();
    this.eatRequestedAt.clear();
    this.lastEatScan = 0;
    this.leaderboard = [];
    this.lastScore = -1;
    this.lastRank = -1;
    this.lastTotal = -1;
    this.clearFood();
    this.clearOrbs();
    this.clearRemotes();
    this.hideEmote(this.ownEmote);
    if (this.ownInvertIcon) this.ownInvertIcon.visible = false;
    this.ownView.hide();
    this.ownName.visible = false;
    this.arenaLayer.clear();
    this.borderLayer.clear();
    this.drawArena(welcome.playRadius);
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
          inverted: snake.inverted,
          reverseAnim: null,
        };
        this.remotes.set(snake.id, entry);
        this.snakeLayer.addChild(view);
        this.nameLayer.addChild(name);
        this.applyEmote(emote, snake.emote, now);
      } else {
        entry.entity.push(snake, now, serverMs);
        entry.protected = snake.protected;
        entry.invisible = snake.invisible;
        entry.inverted = snake.inverted;
        if (entry.name.text !== snake.name) entry.name.text = snake.name;
        this.applyEmote(entry.emote, snake.emote, now);
      }
    }

    for (const [id, entry] of this.remotes) {
      if (!seen.has(id) && now - entry.entity.lastSeen > 500) {
        entry.view.dispose();
        entry.name.destroy();
        entry.emote.sprite.destroy();
        entry.invertIcon.destroy();
        this.remotes.delete(id);
      }
    }

    // After a lost snapshot the server restarts the food diff from scratch.
    if (snapshot.foodReset) this.clearFood();
    for (const food of snapshot.foodAdds) {
      if (this.foodSprites.has(food.id)) continue;
      const baseColor = foodDisplayColor(food);
      let foodTexture = this.foodTextures.get(baseColor);
      if (!foodTexture) {
        foodTexture = this.createFoodTexture(baseColor);
        this.foodTextures.set(baseColor, foodTexture);
      }
      const sprite = new Sprite(foodTexture);
      sprite.anchor.set(0.5);
      const glint = new Sprite(this.foodGlintTexture!);
      glint.anchor.set(0.5);
      glint.blendMode = 'add';
      sprite.tint = 0xffffff;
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
        collectStart: 0,
        collectDuration: 0,
        collectFromX: food.x,
        collectFromY: food.y,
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
      this.foodSprites.set(food.id, sprite);
      this.foodInfo.set(food.id, food);
      this.foodVisuals.set(food.id, visual);
      this.foodLayer.addChild(sprite);
      this.foodGlintLayer.addChild(glint);
      this.animateFoodVisual(visual, now);
    }
    const magnetActive = now < this.magnetUntil;
    for (const id of snapshot.foodRemoves) {
      const sprite = this.foodSprites.get(id);
      const visual = this.foodVisuals.get(id);
      const food = this.foodInfo.get(id);
      this.foodInfo.delete(id);
      this.eatRequestedAt.delete(id);
      if (
        sprite &&
        visual &&
        !visual.collecting &&
        magnetActive &&
        food &&
        this.predicted &&
        Math.hypot(food.x - this.predicted.renderX, food.y - this.predicted.renderY) <=
          MAGNET_RADIUS + 60
      ) {
        // Server magnet consumed this pellet within our radius: animate it
        // flying into the mouth instead of fading out in place.
        this.startFoodPull(visual, now);
      }
      if (sprite && visual && visual.collecting) {
        // Keep the magnet animation running; it cleans up when it finishes.
        visual.removed = true;
      } else if (sprite && visual) {
        // Drop it from gameplay/maps immediately, then fade the sprite out.
        this.foodSprites.delete(id);
        this.foodVisuals.delete(id);
        visual.fadeStart = now;
        visual.fadeDuration = FOOD_FADE_MS;
        visual.fadeGlintAlpha = visual.glint.alpha;
        this.fadingFoods.add(visual);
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
    for (const update of snapshot.foodUpdates) {
      const food = this.foodInfo.get(update.id);
      if (!food) continue;
      food.value = update.value;
      const visual = this.foodVisuals.get(update.id);
      if (!visual) continue;
      const baseSize = foodVisualDiameter(food);
      const baseScale = baseSize / FOOD_TEXTURE_SIZE;
      visual.baseScale = baseScale;
      visual.glintBaseScale = baseScale * (FOOD_TEXTURE_SIZE / FOOD_GLINT_TEXTURE_SIZE) * 0.61;
      visual.orbitRadius = 0.4 + baseSize * (0.055 + seed01(food.id, 2) * 0.05);
      if (!visual.collecting) visual.collectScale = baseScale;
    }
    this.applyOrbs(snapshot.orbs, now);

    if (selfSnap) {
      this.spawnProtected = selfSnap.protected;
      this.invisUntil = selfSnap.invisible
        ? now + Math.max(0, snapshot.invisRemaining) * 1000
        : 0;
      this.zoomBonusUntil =
        snapshot.zoomRemaining > 0 ? now + snapshot.zoomRemaining * 1000 : 0;
      this.antiZoomUntil =
        snapshot.antiZoomRemaining > 0 ? now + snapshot.antiZoomRemaining * 1000 : 0;
      this.invertUntil =
        snapshot.invertRemaining > 0 ? now + snapshot.invertRemaining * 1000 : 0;
      this.magnetUntil =
        snapshot.magnetRemaining > 0 ? now + snapshot.magnetRemaining * 1000 : 0;
      this.speedBonusFactor = selfSnap.speedUp ? 1.2 : selfSnap.speedDown ? 0.8 : 1;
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
        // While the reverse animation runs the server still holds the old
        // pose; skip positional reconciliation until the flip completes.
        if (!this.reverseAnim) {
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
      }
      if (this.lastScore !== score) {
        this.lastScore = score;
        this.callbacks.onScore(score, selfSnap.mass);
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
        this.controlAngle = reverse.angle;
        this.fixedAccumulator = 0;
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
    this.lastBonusShown = '';
    for (const kind of BONUS_TIMER_KINDS) this.callbacks.onBonusTimer(kind, 0);
  }

  private reportBonusTimers(now: number): void {
    const speed = this.bonusKind === 'speed' ? Math.max(0, (this.bonusUntil - now) / 1000) : 0;
    const slow = this.bonusKind === 'slow' ? Math.max(0, (this.bonusUntil - now) / 1000) : 0;
    const invis = Math.max(0, (this.invisUntil - now) / 1000);
    const zoom = Math.max(0, (this.zoomBonusUntil - now) / 1000);
    const antiZoom = Math.max(0, (this.antiZoomUntil - now) / 1000);
    const invert = Math.max(0, (this.invertUntil - now) / 1000);
    const magnet = Math.max(0, (this.magnetUntil - now) / 1000);
    const values: readonly [BonusTimerKind, number][] = [
      ['speed', speed],
      ['slow', slow],
      ['invis', invis],
      ['zoom', zoom],
      ['antizoom', antiZoom],
      ['invert', invert],
      ['magnet', magnet],
    ];
    const key = values
      .map(([kind, remaining]) => `${kind}:${remaining > 0.05 ? remaining.toFixed(1) : '0'}`)
      .join('|');
    if (key === this.lastBonusShown) return;
    this.lastBonusShown = key;
    for (const [kind, remaining] of values) {
      this.callbacks.onBonusTimer(kind, remaining > 0.05 ? remaining : 0);
    }
  }

  private finishSelfReverse(now: number): void {
    const anim = this.reverseAnim;
    if (!anim) return;
    this.reverseAnim = null;
    this.reverseStopUntil = 0;
    if (this.predicted && !this.dead) {
      // Reverse the locally predicted pose at its own tail. Using the server's
      // older tail coordinates here (one latency behind the prediction) puts
      // the new head off the local trail and folds the body into a kink.
      const body = this.predicted.sampleBody();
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
      this.controlAngle = anim.angle;
      this.headHistory = [{ t: now, x: tail.x, y: tail.y }];
      this.fixedAccumulator = 0;
    }
  }

  setLeaderboard(entries: LeaderboardEntry[]): void {
    this.leaderboard = entries;
    this.updateMinimap(performance.now(), true);
  }

  markDead(): void {
    this.dead = true;
    this.predicted = null;
    this.headHistory = [];
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.invertUntil = 0;
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    if (this.lastBonusShown !== '') {
      this.clearBonusTimers();
    }
    for (const id of this.eatRequestedAt.keys()) {
      const sprite = this.foodSprites.get(id);
      if (sprite) sprite.visible = true;
      const visual = this.foodVisuals.get(id);
      if (visual) visual.collecting = false;
    }
    this.eatRequestedAt.clear();
    this.fixedAccumulator = 0;
    this.hideEmote(this.ownEmote);
    if (this.ownInvertIcon) this.ownInvertIcon.visible = false;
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
    this.speedBonusFactor = 1;
    this.bonusKind = null;
    this.bonusUntil = 0;
    this.reverseStopUntil = 0;
    this.reverseAnim = null;
    this.spawnProtected = false;
    this.invisUntil = 0;
    this.zoomBonusUntil = 0;
    this.antiZoomUntil = 0;
    this.invertUntil = 0;
    this.magnetUntil = 0;
    this.ownView.alpha = 1;
    this.ownName.alpha = 1;
    this.clearBonusTimers();
    this.pops = [];
    this.blasts = [];
    this.fxGfx.clear();
    this.fixedAccumulator = 0;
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
    const key =
      this.stopRemaining > 0.05
        ? `s${this.stopCooldownRemaining.toFixed(1)}`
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
    entry.emote.sprite.destroy();
    entry.invertIcon.destroy();
    this.remotes.delete(id);
  }

  private drawFx(now: number): void {
    this.fxGfx.clear();
    this.drawImpact(now);
    this.drawPops(now);
    this.drawBlasts(now);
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
      this.fxGfx.circle(blast.x, blast.y, ringR).stroke({
        width: Math.max(1.5, blast.radius * 0.12 * fade),
        color: 0xffb347,
        alpha: fade * 0.9,
      });
      this.fxGfx.circle(blast.x, blast.y, ringR * 0.72).stroke({
        width: Math.max(1, blast.radius * 0.065 * fade),
        color: 0xfff0b8,
        alpha: fade * 0.8,
      });
      this.fxGfx.circle(blast.x, blast.y, ringR * 0.52).fill({
        color: 0xff8a3d,
        alpha: fade * fade * 0.3,
      });
      for (let i = 0; i < 8; i++) {
        const ang = (i / 8) * Math.PI * 2 + 0.35;
        const r0 = blast.radius * (0.28 + 0.72 * ease);
        const r1 = r0 + blast.radius * 0.2 * fade;
        this.fxGfx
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

  /** True while the control-inversion bonus swaps left and right controls. */
  get controlInverted(): boolean {
    return performance.now() < this.invertUntil;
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

  private protectedBlinkAlpha(now: number): number {
    // Semi-transparent -> opaque blink while spawn protection is active.
    const wave = 0.5 + 0.5 * Math.sin((now / 280) * Math.PI * 2);
    return 0.35 + 0.65 * wave;
  }

  private frame(dt: number): void {
    if (!this.cfg || !this.welcome) return;
    const now = performance.now();
    if (this.sceneFadeStart > 0) {
      const u = Math.min(1, Math.max(0, (now - this.sceneFadeStart) / SCENE_FADE_IN_MS));
      if (u >= 1) {
        this.world.alpha = 1;
        this.sceneFadeStart = 0;
      } else {
        this.world.alpha = u * u * (3 - 2 * u);
      }
    }
    if (this.reverseAnim && now >= this.reverseAnim.endMs) this.finishSelfReverse(now);
    this.arenaSweep.rotation = this.radarSweepAngle(now);
    this.clock.advance(dt * 1000);
    const stopElapsed = Math.max(0, (now - this.stopSnapshotAt) / 1000);
    this.stopRemaining = Math.max(0, this.stopSnapshotRemaining - stopElapsed);
    this.stopCooldownRemaining = Math.max(0, this.stopSnapshotCooldown - stopElapsed);
    this.emitStopState();
    this.reportBonusTimers(now);
    const slowed = this.stopRemaining > 0;
    const reverseFrozen = now < this.reverseStopUntil;
    if (this.predicted && !this.dead) {
      if (!reverseFrozen) {
        this.fixedAccumulator += dt;
        let steps = 0;
        while (this.fixedAccumulator >= FIXED_STEP && steps < MAX_FIXED_STEPS) {
          this.predicted.update(FIXED_STEP, this.controlAngle, this.controlBoost, slowed, this.speedBonusFactor);
          this.fixedAccumulator -= FIXED_STEP;
          steps++;
        }
        if (steps >= MAX_FIXED_STEPS) this.fixedAccumulator = 0;
      } else {
        this.fixedAccumulator = 0;
      }
      this.recordHead(now);
      this.scanFood(now);
    } else {
      this.fixedAccumulator = 0;
    }

    // Own snake body/head. During the reverse animation the head (eyes) slides
    // along the stationary body from head to tail without rotating.
    let ownBody: Point[] | null = null;
    let ownEye: Point | null = null;
    let ownEyeAngle = 0;
    if (this.predicted && !this.dead) {
      ownBody = this.predicted.sampleBody();
      ownEye = ownBody[0];
      ownEyeAngle = this.predicted.angle;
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
    this.zoom += (targetZoom - this.zoom) * (1 - Math.exp(-dt * 3));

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

    const edgeScale = 1 / Math.max(this.zoom, 0.01);
    if (this.predicted && !this.dead && ownBody && ownEye) {
      const radius = this.predicted.radius;
      const invisible = now < this.invisUntil;
      const invisAlpha = invisible ? INVIS_ALPHA : 1;
      this.ownView.render(
        ownBody,
        radius,
        skinAt(this.predicted.skin),
        this.controlBoost && this.predicted.mass > this.cfg.minBoostMass,
        false,
        ownEyeAngle,
        edgeScale,
        ownEye,
      );
      this.ownView.alpha = (this.spawnProtected ? this.protectedBlinkAlpha(now) : 1) * invisAlpha;
      if (this.ownName.text !== this.predicted.name) this.ownName.text = this.predicted.name;
      this.positionName(this.ownName, ownEye, radius);
      this.ownName.alpha = invisAlpha;
      this.ownName.visible = true;
      if (this.ownEmote) this.updateEmote(this.ownEmote, ownEye, radius, now, invisAlpha);
      this.updateInvertIcon(
        this.ownInvertIcon,
        ownEye,
        radius,
        now < this.invertUntil,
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
      if (!sample) {
        entry.view.hide();
        entry.name.visible = false;
        entry.emote.sprite.visible = false;
        entry.invertIcon.visible = false;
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
      // the invisibility bonus makes the whole snake (and label/emote) 98% transparent.
      const invisAlpha = entry.invisible ? INVIS_ALPHA : 1;
      entry.view.alpha = (entry.protected ? this.protectedBlinkAlpha(now) : 1) * invisAlpha;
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

    this.animateFood(now);
    this.animateOrbs(now, dt);
    this.drawFx(now);
    this.updateMinimap(now, false);
  }

  private orbHorizonSeconds(elapsedMs: number): number {
    // The snapshot was generated one-way latency before it arrived.
    const oneWay = Math.min(0.15, Math.max(0, this.roundTripMs) / 2000);
    return Math.min(
      ORB_EXTRAPOLATION_MAX_MS / 1000,
      Math.max(0, elapsedMs) / 1000 + oneWay,
    );
  }

  private makeOrbGlow(type: number, x: number, y: number): Sprite | null {
    const texture = this.orbGlowTextures.get(type);
    if (!texture) return null;
    const glow = new Sprite(texture);
    glow.anchor.set(0.5);
    glow.position.set(x, y);
    glow.scale.set(ORB_SCALE);
    glow.alpha = 0.6;
    // Glow lives beneath the picture in its own top-level layer above snakes.
    this.orbGlowLayer.addChild(glow);
    return glow;
  }

  private applyOrbs(orbs: OrbState[], now: number): void {
    const seen = new Set<number>();
    for (const orb of orbs) {
      seen.add(orb.id);
      const texture = this.orbTextures.get(orb.type) ?? this.orbTextures.get(0);
      let visual = this.orbVisuals.get(orb.id);
      if (!visual) {
        if (!texture) continue;
        const sprite = new Sprite(texture);
        sprite.anchor.set(0.5);
        sprite.scale.set(ORB_SCALE);
        sprite.position.set(orb.x, orb.y);
        this.orbLayer.addChild(sprite);
        const glow = orb.type !== 0 ? this.makeOrbGlow(orb.type, orb.x, orb.y) : null;
        const lead = this.orbHorizonSeconds(0);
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
        };
        this.orbVisuals.set(orb.id, visual);
      } else {
        if (visual.type !== orb.type && texture) {
          visual.type = orb.type;
          visual.sprite.texture = texture;
          if (orb.type === 0 && visual.glow) {
            visual.glow.destroy();
            visual.glow = null;
          } else if (orb.type !== 0 && !visual.glow) {
            visual.glow = this.makeOrbGlow(orb.type, orb.x, orb.y);
          } else if (visual.glow) {
            visual.glow.texture = this.orbGlowTextures.get(orb.type) ?? visual.glow.texture;
          }
        }
        visual.targetX = orb.x;
        visual.targetY = orb.y;
        visual.vx = orb.vx;
        visual.vy = orb.vy;
        visual.arrivalMs = now;
        const lead = this.orbHorizonSeconds(0);
        // Continue from the currently rendered point and decay this offset
        // smoothly, so the new prediction never makes the orb jump.
        visual.offsetX = visual.x - (orb.x + orb.vx * lead);
        visual.offsetY = visual.y - (orb.y + orb.vy * lead);
      }
    }
    for (const [id, visual] of this.orbVisuals) {
      if (!seen.has(id)) {
        visual.sprite.destroy();
        visual.glow?.destroy();
        this.orbVisuals.delete(id);
      }
    }
  }

  private animateOrbs(now: number, dt: number): void {
    if (this.orbVisuals.size === 0) return;
    const correction = Math.exp(-dt * ORB_CORRECTION_RATE);
    const t = now * 0.001;
    const limit = Math.max(0, this.playRadius - ORB_RADIUS);
    const limit2 = limit * limit;
    for (const visual of this.orbVisuals.values()) {
      visual.offsetX *= correction;
      visual.offsetY *= correction;
      const horizon = this.orbHorizonSeconds(now - visual.arrivalMs);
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
      const isBomb = visual.type === 0;
      // Bomb: sharp red blink so the emoji itself stands out while flying.
      const wave = isBomb ? 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.3 + visual.phase) : 0;
      const flash = wave * wave;
      // Every emoji gently pulses and rocks side to side.
      const pulse = 1 + 0.06 * Math.sin(t * 4.1 + visual.phase) + (isBomb ? 0.12 * flash : 0);
      const wobble = Math.sin(t * 3.2 + visual.phase * 1.3) * ORB_WOBBLE_RADIANS;
      const spins = visual.type === ORB_TYPE_REVERSE || visual.type === ORB_TYPE_MAGNET;
      let rotation = wobble;
      if (spins) {
        const dir = visual.type === ORB_TYPE_REVERSE ? -1 : 1;
        rotation += dir * t * ORB_SPIN_SPEED + visual.phase;
      }
      visual.sprite.position.set(x, y);
      visual.sprite.scale.set(ORB_SCALE * pulse);
      visual.sprite.rotation = rotation;
      if (isBomb) {
        const gb = Math.round(255 - 170 * flash);
        visual.sprite.tint = (255 << 16) | (gb << 8) | gb;
      } else {
        if (visual.sprite.tint !== 0xffffff) visual.sprite.tint = 0xffffff;
        if (visual.glow) {
          // Speed/slow: lamp-like brightness flicker on a fixed soft halo,
          // without changing its size or showing an emoji silhouette.
          const gw = 0.5 + 0.5 * Math.sin(t * Math.PI * 2 * 2.4 + visual.phase);
          const gp = Math.pow(gw, 1.6);
          visual.glow.position.set(x, y);
          visual.glow.scale.set(ORB_SCALE);
          visual.glow.alpha = 0.16 + 0.84 * gp;
        }
      }
    }
  }

  playOrbBlast(x: number, y: number, radius: number): void {
    this.blasts.push({ x, y, radius, start: performance.now() });
    if (this.blasts.length > 16) this.blasts.splice(0, this.blasts.length - 16);
  }

  private animateFood(now: number): void {
    for (const visual of this.foodVisuals.values()) {
      this.animateFoodVisual(visual, now);
    }
    for (const visual of this.fadingFoods) {
      this.animateFadingFood(visual, now);
    }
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
      visual.sprite.destroy();
      visual.glint.destroy();
      this.fadingFoods.delete(visual);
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
    visual.collectDuration = Math.min(360, 220 + dist * 2.2);
    visual.collectFromX = sprite.x;
    visual.collectFromY = sprite.y;
    visual.collectScale = sprite.scale.x || visual.baseScale;
    sprite.visible = true;
  }

  private disposeFoodVisual(visual: FoodVisual): void {
    visual.sprite.destroy();
    visual.glint.destroy();
    this.fadingFoods.delete(visual);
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
    const headingX = Math.cos(this.predicted.angle);
    const headingY = Math.sin(this.predicted.angle);
    const magnetActive = now < this.magnetUntil;
    let sent = 0;
    let started = 0;
    for (const food of this.foodInfo.values()) {
      const reach = r + foodCoreRadius(food.value) + sizeBonus;
      const dx = food.x - this.predicted.x;
      const dy = food.y - this.predicted.y;
      const d2 = dx * dx + dy * dy;
      // Forward distance along the heading and lateral offset from the path.
      const fwd = dx * headingX + dy * headingY;
      const lateral = Math.abs(dx * headingY - dy * headingX);
      // Only pull pellets the head will actually pass through (inside the eat
      // corridor); side pellets must not fly in and then reappear uneaten.
      const onPath = fwd > 0 && lateral <= reach;
      const keepPath = fwd > -reach && lateral <= reach + 8;
      const magnetR = reach + FOOD_MAGNET_MARGIN;
      const visual = this.foodVisuals.get(food.id);
      if (visual && visual.collecting && !visual.removed && !this.eatRequestedAt.has(food.id)) {
        // Cancel a speculative suction if the snake turned away or the pellet
        // fell out of the corridor before being eaten. Magnet pulls are valid
        // in every direction while the bonus is active.
        if (!magnetActive && (!keepPath || d2 > (magnetR * 1.35) * (magnetR * 1.35))) {
          visual.collecting = false;
        }
      }
      if (magnetActive) {
        if (visual && !visual.collecting && !visual.removed && d2 <= MAGNET_RADIUS_SQ) {
          this.startFoodPull(visual, now);
        }
      } else if (visual && !visual.collecting && !visual.removed && onPath && d2 <= magnetR * magnetR) {
        if (started < 4) {
          this.startFoodPull(visual, now);
          started++;
        }
      }
      if (d2 > reach * reach) continue;
      const last = this.eatRequestedAt.get(food.id) ?? 0;
      if (now - last < 450 || sent >= 3) continue;
      this.eatRequestedAt.set(food.id, now);
      if (visual) {
        this.startFoodPull(visual, now);
      } else {
        const sprite = this.foodSprites.get(food.id);
        if (sprite) sprite.visible = false;
      }
      this.callbacks.onEatRequest(food.id);
      sent++;
    }
  }

  /**
   * Automatic zoom only (no user zoom controls), non-linear by HUD LENGTH
   * (mass * 10). Zoom-out percentage = (1 - zoomFactor) * 100:
   *   spawn -> -50% (close-up), 5,000 -> 0%, 10,000 -> +10%,
   *   50,000 -> +50% (max far, factor 0.5).
   * The zoom bonus always pulls the camera away (zoom out): it adds +50
   * percentage points of zoom-out distance, capped at +50% (factor floor
   * 0.5): e.g. -40% -> +10%, -10% -> +40%, +40% -> +50%.
   * Anti-zoom is the exact opposite: it narrows visibility by -50pp of
   * zoom-out distance, capped at -50% (factor ceiling 1.5): e.g. +40% ->
   * -10%, +10% -> -40%, -40% -> -50%. Active zoom and anti-zoom neutralize
   * each other (the server clears both timers on an opposite pickup).
   */
  private targetZoomForMass(mass: number, zoomBonus = false, antiZoom = false): number {
    const screenW = this.app.screen.width;
    const targetWorldWidth = Math.min(1600, Math.max(650, screenW * 0.9));
    const baseZoom = screenW / targetWorldWidth;
    const startSize = (this.welcome?.startMass ?? 30) * 10;
    const size = Math.max(0, mass * 10);
    const anchors: readonly [number, number][] = [
      [startSize, 1.5],
      [5000, 1.0],
      [10000, 0.9],
      [50000, 0.5],
    ];
    let zoomFactor = anchors[anchors.length - 1][1];
    if (size <= anchors[0][0]) {
      zoomFactor = anchors[0][1];
    } else {
      for (let i = 1; i < anchors.length; i++) {
        const [endSize, endFactor] = anchors[i];
        if (size <= endSize) {
          const [prevSize, prevFactor] = anchors[i - 1];
          const t = (size - prevSize) / Math.max(1, endSize - prevSize);
          zoomFactor = prevFactor + (endFactor - prevFactor) * t;
          break;
        }
      }
    }
    const factorDelta = (antiZoom ? 0.5 : 0) - (zoomBonus ? 0.5 : 0);
    if (factorDelta !== 0) {
      zoomFactor = Math.min(1.5, Math.max(0.5, zoomFactor + factorDelta));
    }
    return baseZoom * zoomFactor;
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
    for (const visual of this.fadingFoods) {
      visual.sprite.destroy();
      visual.glint.destroy();
    }
    this.fadingFoods.clear();
    this.foodSprites.clear();
    this.foodVisuals.clear();
    this.foodInfo.clear();
    this.eatRequestedAt.clear();
  }

  private clearOrbs(): void {
    for (const visual of this.orbVisuals.values()) {
      visual.sprite.destroy();
      visual.glow?.destroy();
    }
    this.orbVisuals.clear();
    this.blasts = [];
  }

  private clearRemotes(): void {
    for (const entry of this.remotes.values()) {
      entry.view.dispose();
      entry.name.destroy();
      entry.emote.sprite.destroy();
      entry.invertIcon.destroy();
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
    for (const [index, entry] of this.leaderboard.entries()) {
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
    if (this.predicted) {
      const selfIsFirst = this.leaderboard[0]?.id === this.playerId;
      const sx = cx + this.predicted.renderX * scale;
      const sy = cy + this.predicted.renderY * scale;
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
