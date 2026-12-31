// Binary wire format. Keep in sync with server/internal/protocol and
// protocol/PROTOCOL.md.
//
// Protocol v24 is stateful: snapshots are deltas against the previous one on
// the same connection (tick/ack, play radius, own head and score, remote
// bodies, sizes and record slots, pellets by grid cell, orb slots, mouths,
// names). ServerDecoder keeps that state and expands every snapshot back into
// absolute values; it mirrors the reference decoder in
// server/internal/game/wire_decoder_test.go, and both are checked against
// protocol/fixtures/fixture.json.

import { ORB_SPEED_MAX, snakeRadius } from './constants.ts';

export { ORB_SPEED_MAX };

/** Must match server/internal/protocol.ProtocolVersion. */
export const PROTOCOL_VERSION = 24;

/** Wire scales of the self record's turn velocity and speed (v23). */
const SELF_TURN_VEL_SCALE = 4096;
const SELF_SPEED_SCALE = 32;

// Mouth table flags (protocol.MouthGoneLeftView / MouthEnteredView).
const MOUTH_GONE_LEFT_VIEW = 1;
const MOUTH_ENTERED_VIEW = 0x80;

/** Death cause codes in MsgDeath. */
export const DeathCause = {
  None: 0,
  HeadOnSmaller: 1,
  HeadOnEqual: 2,
  Mouth: 3,
  HeadOnLarger: 4,
} as const;

export const Msg = {
  Input: 0x01,
  Ping: 0x02,
  Respawn: 0x03,
  Eat: 0x04,
  Stop: 0x05,
  Hello: 0x06,
  Emote: 0x07,
  Welcome: 0x81,
  Snapshot: 0x82,
  /** No longer sent since v19 (rides in the snapshot: SnapLeaderboard). */
  Leaderboard: 0x83,
  Death: 0x84,
  Pong: 0x85,
  Error: 0x86,
  /** No longer sent since v19 (rides in the snapshot: SnapDeaths). */
  RemoteDeath: 0x87,
  OrbBoom: 0x88,
  OrbReverse: 0x89,
  KillNotice: 0x8A,
  OrbPickup: 0x8B,
} as const;

// Snake record flags (uvarint). Frequent bits sit in the low seven.
export const FlagBoost = 1 << 0;
export const FlagSelf = 1 << 1;
export const FlagStopped = 1 << 2;
/** Spawn invulnerability is still active. */
export const FlagProtected = 1 << 3;
/** The server trail is shorter than the body: cut the trail to TrailLen. */
export const FlagPinned = 1 << 4;
/** The record carries the mass (and, for remote snakes, the body length). */
export const FlagSize = 1 << 5;
/**
 * Remote: the body is sent in full (outline seed) and mass/length are
 * absolute. Self: score and head are absolute (otherwise deltas).
 */
export const FlagSeed = 1 << 6;
/** Active orb speed bonus: +20% / -20% of base speed. */
export const FlagSpeedUp = 1 << 7;
export const FlagSpeedDown = 1 << 8;
/** The record carries skin + name; otherwise reuse the cached identity. */
export const FlagIdentity = 1 << 9;
/** Invisibility bonus is active (98% transparent). */
export const FlagInvisible = 1 << 10;
/** Control inversion bonus is active (show the 💫 icon above the head). */
export const FlagInverted = 1 << 11;
/** The record carries a u8 emote id after the optional identity. */
export const FlagEmote = 1 << 12;
/** Self record carries the player's score (absolute with FlagSeed). */
export const FlagScore = 1 << 13;
/** Remote record carries its u16 net ID after the slot: bind the slot. */
export const FlagBind = 1 << 14;
/** The snake's magnet bonus is active (food is being pulled toward it). */
export const FlagMagnet = 1 << 15;
/** Remote record slot that binds nothing (all slots in use this snapshot). */
export const SLOT_UNBOUND = 255;

// Snapshot header flags (u8).
export const SnapAbsolute = 1 << 0;
/** Drop all per-connection sync state (pellets, bodies, orbs, slots) first. */
export const SnapReset = 1 << 1;
export const SnapPlayRadius = 1 << 2;
export const SnapTimers = 1 << 3;
export const SnapRanks = 1 << 4;
export const SnapOrbTotal = 1 << 5;
/** Net IDs of snakes from the previous snapshot that died since. */
export const SnapDeaths = 1 << 6;
/** The top list follows. */
export const SnapLeaderboard = 1 << 7;

// Grouped food adds: u32 = color/kind byte | escape bit | low bits of qx, qy.
const FOOD_PACK_ESCAPE = 1 << 8;
const FOOD_PACK_SHIFT = 9;

// Leaderboard entry flags (u8).
export const LeaderName = 1 << 0;
/** No position: the snake is invisible and must not be drawn on the minimap. */
export const LeaderHidden = 1 << 1;

/** Remote trail kept beyond the body: bodyLen * TRAIL_KEEP_FACTOR + TRAIL_KEEP_EXTRA. */
const TRAIL_KEEP_FACTOR = 1.25;
const TRAIL_KEEP_EXTRA = 200;

export interface Point {
  x: number;
  y: number;
}

export interface Welcome {
  type: 'welcome';
  playerId: number;
  tick: number;
  tickRate: number;
  snapshotRate: number;
  skin: number;
  name: string;
  /** Coordinate quantization bound (u16 positions span ±arenaRadius). */
  arenaRadius: number;
  foodOrigin: number;
  foodCellSize: number;
  foodCells: number;
  /** Low coordinate bits of grouped food adds. */
  foodPosBits: number;
  startMass: number;
  minBoostMass: number;
  baseSpeed: number;
  boostSpeed: number;
  turnRate: number;
  boostDrain: number;
  radiusBase: number;
  radiusScale: number;
  spacingFactor: number;
  segmentsPerMass: number;
  baseSegments: number;
  maxSegments: number;
  /** Current playable circle radius; arenaRadius is the full quantization bound. */
  playRadius: number;
  protocolVersion: number;
}

export interface SnakeState {
  id: number;
  flags: number;
  boost: boolean;
  self: boolean;
  stopped: boolean;
  speedUp: boolean;
  speedDown: boolean;
  protected: boolean;
  invisible: boolean;
  inverted: boolean;
  magnet: boolean;
  /** The body was re-sent in full this snapshot (new or resynchronised). */
  seed: boolean;
  skin: number;
  mass: number;
  /** Player score (self records only; remote records carry 0). */
  score: number;
  /** Smoothed body length along the trail (remote snakes only). */
  bodyLen: number;
  head: Point;
  angle: number;
  /** Self only: turn velocity (rad/s) and speed (units/s) at the tick. */
  turnVel: number;
  speed: number;
  name: string;
  /** Active reaction id (0..9 for keys 1..9,0), or null. */
  emote: number | null;
  /** Spine points after the head, rebuilt from the trail (remote snakes only). */
  points: Point[];
}

export interface FoodState {
  id: number;
  x: number;
  y: number;
  color: number;
  kind: number;
  value: number;
}

export interface OrbState {
  id: number;
  x: number;
  y: number;
  type: number;
  vx: number;
  vy: number;
  /** Arming time remaining in seconds when it first appeared (0 = armed). */
  armRemaining: number;
}

export interface MouthState {
  id: number;
  x: number;
  y: number;
  /** True during the 5s red ripple warning, false for an active mouth. */
  warning: boolean;
  /** Remaining time of the current phase in seconds (warning or active life). */
  remaining: number;
  /** Increments when the mouth catches a snake (triggers chewing). */
  chewSeq: number;
  /**
   * True in the snapshot where the mouth was sent because it entered this
   * player's view mid-phase (it did not just appear): show it as it is,
   * without the appear animation and sound.
   */
  entered: boolean;
}

export interface Snapshot {
  type: 'snapshot';
  tick: number;
  ackSeq: number;
  playRadius: number;
  /** Remaining RMB 2x-slow time in seconds for the viewing player. */
  stopRemaining: number;
  /** Remaining RMB slow cooldown in seconds (counts from activation). */
  stopCooldown: number;
  /** Remaining active orb speed bonus time in seconds (0 = none). */
  bonusRemaining: number;
  /** Remaining invisibility bonus time in seconds for the viewing player (0 = none). */
  invisRemaining: number;
  /** Remaining zoom-out bonus time in seconds for the viewing player (0 = none). */
  zoomRemaining: number;
  /** Remaining anti-zoom (narrow view) bonus time in seconds (0 = none). */
  antiZoomRemaining: number;
  /** Remaining left/right control inversion bonus time in seconds (0 = none). */
  invertRemaining: number;
  /** Remaining magnet bonus time in seconds for the viewing player (0 = none). */
  magnetRemaining: number;
  /** 1-based current place among all alive snakes (humans + bots). */
  rank: number;
  /** Total alive snakes in the arena, including bots. */
  total: number;
  /** Alive human players in the arena (bots excluded). */
  realPlayers: number;
  /** All previously known pellets are stale; clear them before adding. */
  foodReset: boolean;
  snakes: SnakeState[];
  foodAdds: FoodState[];
  /** Pellets that left the view or were eaten (cell drops expanded to ids). */
  foodRemoves: number[];
  /** Every orb in view (the decoder's slot table, expanded). */
  orbs: OrbState[];
  /** Total alive orbs on the whole map (not only the visible ones). */
  orbTotal: number;
  /** Net IDs of snakes from the previous snapshot that died since (pop them). */
  deaths: number[];
  /** The top list, when this snapshot carries one. */
  leaderboard: LeaderboardEntry[] | null;
  /**
   * Stationary ground mouths near this player (warning ripples and active
   * hazards); the server sends only those within the view radius.
   */
  mouths: MouthState[];
  /** Ids of mouths that left this player's view (not removed): drop silently. */
  mouthsLeftView: number[];
}

export interface LeaderboardEntry {
  id: number;
  score: number;
  /** No position: the snake is invisible (x and y are 0). */
  hidden: boolean;
  x: number;
  y: number;
  name: string;
}

export interface Leaderboard {
  type: 'leaderboard';
  entries: LeaderboardEntry[];
}

export interface Death {
  type: 'death';
  victimId: number;
  killerId: number;
  score: number;
  bestScore: number;
  newRecord: boolean;
  killerName: string;
  /** Best leaderboard position (1-10) reached this run; 0 if never ranked. */
  rank: number;
  /** Death cause code, see DeathCause. */
  deathCause: number;
  /** Head-on victim's win chance in percent; 0 for other deaths. */
  winChance: number;
}

export interface OrbBoom {
  type: 'orbBoom';
  x: number;
  y: number;
  radius: number;
}

export interface OrbReverse {
  type: 'orbReverse';
  snakeId: number;
  x: number;
  y: number;
  angle: number;
  freeze: number;
}

export interface KillNotice {
  type: 'killNotice';
  victimName: string;
}

export interface OrbPickup {
  type: 'orbPickup';
  orbType: number;
  /** Actual score change for cake/poop; 0 for other orbs. */
  scoreDelta: number;
}

export interface Pong {
  type: 'pong';
  clientTime: number;
}

export interface ErrorMessage {
  type: 'error';
  code: number;
  message: string;
}

export type ServerMessage =
  | Welcome
  | Snapshot
  | Death
  | Pong
  | OrbBoom
  | OrbReverse
  | KillNotice
  | OrbPickup
  | ErrorMessage;

/** Thrown for a snapshot that contradicts the decoder state. */
export class ProtocolError extends Error {}

class Reader {
  private view: DataView;
  private offset = 0;
  private decoder = new TextDecoder();

  constructor(buffer: ArrayBuffer) {
    this.view = new DataView(buffer);
  }

  get remaining(): number {
    return this.view.byteLength - this.offset;
  }

  private need(bytes: number): void {
    if (this.remaining < bytes) {
      throw new ProtocolError(
        `truncated message: need ${bytes} byte(s), have ${this.remaining}`,
      );
    }
  }

  u8(): number {
    this.need(1);
    const v = this.view.getUint8(this.offset);
    this.offset += 1;
    return v;
  }

  u16(): number {
    this.need(2);
    const v = this.view.getUint16(this.offset, true);
    this.offset += 2;
    return v;
  }

  u32(): number {
    this.need(4);
    const v = this.view.getUint32(this.offset, true);
    this.offset += 4;
    return v;
  }

  f32(): number {
    this.need(4);
    const v = this.view.getFloat32(this.offset, true);
    this.offset += 4;
    return v;
  }

  f64(): number {
    this.need(8);
    const v = this.view.getFloat64(this.offset, true);
    this.offset += 8;
    return v;
  }

  uvarint(): number {
    let result = 0;
    let mult = 1;
    for (let i = 0; i < 10; i++) {
      const b = this.u8();
      result += (b & 0x7f) * mult;
      if ((b & 0x80) === 0) return result;
      mult *= 128;
    }
    throw new ProtocolError('uvarint too long');
  }

  svarint(): number {
    const u = this.uvarint();
    return u % 2 === 0 ? u / 2 : -(u + 1) / 2;
  }

  str(): string {
    const len = this.u8();
    this.need(len);
    const bytes = new Uint8Array(this.view.buffer, this.view.byteOffset + this.offset, len);
    this.offset += len;
    return this.decoder.decode(bytes);
  }
}

/** protocol.Quantize on the server (only used for a cell centre estimate). */
function quantize(v: number, radius: number): number {
  if (radius <= 0) return 0;
  const t = Math.min(Math.max((v + radius) / (2 * radius), 0), 1);
  return Math.floor(t * 65535 + 0.5);
}

/** Same float64 expression as protocol.Dequantize on the server. */
function dequantize(q: number, radius: number): number {
  return (q / 65535) * (2 * radius) - radius;
}

function dequantizeAngle(q: number): number {
  return (q / 65535) * Math.PI * 2;
}

/** protocol.FloorDiv4: Q8 -> Q2 rounding used to chain the seed outline. */
function floorDiv4(q: number): number {
  return Math.floor((q + 2) / 4);
}

/**
 * A remote snake's head trail (oldest -> newest), rebuilt from body seeds and
 * per-snapshot head deltas. arc[i] is the length of the segment ending at i.
 */
class BodyTrail {
  xs: number[] = [];
  ys: number[] = [];
  arc: number[] = [];
  // Q8 of the point before the head and of the head (delta predictor).
  q0x = 0;
  q0y = 0;
  q1x = 0;
  q1y = 0;
  ok = false;

  /**
   * Replaces the trail: outline (newest first on the wire) reversed, then the
   * previous point and the head. The outline chords are stretched to the true
   * arc length they stand for.
   */
  seed(ox: number[], oy: number[], arcLen: number, px: number, py: number, hx: number, hy: number): void {
    const k = ox.length;
    const xs: number[] = [];
    const ys: number[] = [];
    for (let i = k - 1; i >= 0; i--) {
      xs.push(ox[i] / 2);
      ys.push(oy[i] / 2);
    }
    xs.push(px / 8, hx / 8);
    ys.push(py / 8, hy / 8);
    const arc: number[] = [0];
    let chords = 0;
    for (let i = 1; i < xs.length; i++) {
      const dx = xs[i] - xs[i - 1];
      const dy = ys[i] - ys[i - 1];
      const c = Math.sqrt(dx * dx + dy * dy);
      arc.push(c);
      if (i <= k) chords += c;
    }
    if (chords > 1e-9 && arcLen > 0) {
      const scale = arcLen / chords;
      for (let i = 1; i <= k; i++) arc[i] *= scale;
    }
    this.xs = xs;
    this.ys = ys;
    this.arc = arc;
    this.q0x = px;
    this.q0y = py;
    this.q1x = hx;
    this.q1y = hy;
    this.ok = true;
  }

  push(qx: number, qy: number): void {
    const x = qx / 8;
    const y = qy / 8;
    const last = this.xs.length - 1;
    const dx = x - this.xs[last];
    const dy = y - this.ys[last];
    this.arc.push(Math.sqrt(dx * dx + dy * dy));
    this.xs.push(x);
    this.ys.push(y);
    this.q0x = this.q1x;
    this.q0y = this.q1y;
    this.q1x = qx;
    this.q1y = qy;
  }

  /** Shortens the trail to exactly length from the head. */
  cut(length: number): void {
    if (!this.ok) return;
    let acc = 0;
    for (let j = this.xs.length - 1; j > 0; j--) {
      const d = this.arc[j];
      if (acc + d >= length) {
        const t = d > 1e-9 ? (length - acc) / d : 0;
        const x = this.xs[j] + (this.xs[j - 1] - this.xs[j]) * t;
        const y = this.ys[j] + (this.ys[j - 1] - this.ys[j]) * t;
        this.drop(j - 1);
        this.xs[0] = x;
        this.ys[0] = y;
        this.arc[1] = length - acc;
        return;
      }
      acc += d;
    }
  }

  /** Drops the oldest points while the rest still spans keep. */
  trim(keep: number): void {
    let total = 0;
    for (let i = 1; i < this.arc.length; i++) total += this.arc[i];
    let n = 0;
    while (this.xs.length - n > 2 && total - this.arc[n + 1] >= keep) {
      total -= this.arc[n + 1];
      n++;
    }
    if (n > 0) this.drop(n);
  }

  private drop(n: number): void {
    if (n > 0) {
      this.xs.splice(0, n);
      this.ys.splice(0, n);
      this.arc.splice(0, n);
    }
    this.arc[0] = 0;
  }

  /**
   * Places spine points along the trail like Snake.sampleBody on the server:
   * at every spacing from the head plus a tail point at bodyLen, pinned at the
   * oldest point when the trail is shorter.
   */
  sample(spacing: number, bodyLen: number, maxSegments: number): Point[] {
    const maxInterior = Math.max(1, maxSegments - 2);
    const k = Math.min(Math.max(Math.floor(bodyLen / spacing), 1), maxInterior);
    const hasTail = bodyLen - k * spacing > 1e-6;
    const count = hasTail ? k + 1 : k;
    const out: Point[] = [];
    const { xs, ys, arc } = this;
    let j = xs.length - 1;
    let acc = 0;
    for (let i = 1; i <= count; i++) {
      const target = hasTail && i === count ? bodyLen : i * spacing;
      let placed = false;
      while (j > 0) {
        const d = arc[j];
        if (d < 1e-9) {
          j--;
          continue;
        }
        if (acc + d >= target) {
          const t = (target - acc) / d;
          out.push({ x: xs[j] + (xs[j - 1] - xs[j]) * t, y: ys[j] + (ys[j - 1] - ys[j]) * t });
          placed = true;
          break;
        }
        acc += d;
        j--;
      }
      if (!placed) {
        for (; i <= count; i++) out.push({ x: xs[0], y: ys[0] });
        break;
      }
    }
    return out;
  }
}

interface SyncedSnake {
  mass: number;
  /** Remote: mass * 10 and body length * 2 as on the wire (delta bases). */
  massQ: number;
  lenQ: number;
  score: number;
  /** Self: quantized head (delta base). */
  hx: number;
  hy: number;
  bodyLen: number;
  body: BodyTrail;
}

interface OrbSlot {
  used: boolean;
  id: number;
  type: number;
  x: number;
  y: number;
  dir: number;
  speed: number;
  arm: number;
}

interface MouthSlot {
  used: boolean;
  id: number;
  x: number;
  y: number;
  state: number;
  remain: number;
  chew: number;
  entered: boolean;
}

/** Body sampling geometry from the Welcome message. */
interface BodyGeometry {
  radiusBase: number;
  radiusScale: number;
  spacingFactor: number;
  maxSegments: number;
}

const TIMER_COUNT = 8;

/**
 * Per-connection protocol decoder. Create one per socket: snapshots only make
 * sense against the state built from the earlier ones on the same socket.
 */
export class ServerDecoder {
  private radius = 10000;
  private tickRate = 30;
  private foodOrigin = 0;
  private foodCellSize = 1;
  private foodCells = 1;
  private foodPosBits = 10;
  private selfId = 0;
  private geometry: BodyGeometry = { radiusBase: 0, radiusScale: 0, spacingFactor: 1, maxSegments: 3 };
  private tick = 0;
  private ack = 0;
  private playRadius = 0;
  private playR8 = 0;
  private rank = 0;
  private total = 0;
  private realPlayers = 0;
  private orbTotal = 0;
  private identities = new Map<number, { skin: number; name: string }>();
  private snakes = new Map<number, SyncedSnake>();
  /** Pellet id -> grid cell, and cell -> pellet ids (for cell drops). */
  private foodCellOf = new Map<number, number>();
  private cellFoods = new Map<number, Set<number>>();
  private orbSlots: OrbSlot[] = [];
  private mouthSlots: MouthSlot[] = [];
  private leaderNames = new Map<number, string>();
  /** Remote record slot -> net ID (-1 = unbound). */
  private slots = new Int32Array(SLOT_UNBOUND).fill(-1);

  decode(buffer: ArrayBuffer): ServerMessage | null {
    const r = new Reader(buffer);
    const done = (message: ServerMessage): ServerMessage => {
      if (r.remaining !== 0) {
        throw new ProtocolError(`trailing ${r.remaining} byte(s) in message`);
      }
      return message;
    };
    const type = r.u8();
    switch (type) {
      case Msg.Welcome:
        return done(this.welcome(r));
      case Msg.Snapshot:
        return done(this.snapshot(r));
      case Msg.Death: {
        const victimId = r.u16();
        const killerId = r.u16();
        const score = r.u32();
        const bestScore = r.u32();
        const newRecord = r.u8() !== 0;
        const killerName = r.str();
        const rank = r.u8();
        const deathCause = r.u8();
        const winChance = r.u8();
        return done({ type: 'death', victimId, killerId, score, bestScore, newRecord, killerName, rank, deathCause, winChance });
      }
      case Msg.OrbBoom:
        return done({ type: 'orbBoom', x: r.f32(), y: r.f32(), radius: r.f32() });
      case Msg.OrbReverse:
        return done({ type: 'orbReverse', snakeId: r.u16(), x: r.f32(), y: r.f32(), angle: r.f32(), freeze: r.f32() });
      case Msg.KillNotice:
        return done({ type: 'killNotice', victimName: r.str() });
      case Msg.OrbPickup:
        return done({ type: 'orbPickup', orbType: r.u8(), scoreDelta: r.svarint() });
      case Msg.Pong:
        return done({ type: 'pong', clientTime: r.f64() });
      case Msg.Error:
        return done({ type: 'error', code: r.u8(), message: r.str() });
      default:
        return null;
    }
  }

  /** Drops the snapshot sync state (bodies, pellets, orbs, slots, board names). */
  reset(): void {
    this.snakes.clear();
    this.foodCellOf.clear();
    this.cellFoods.clear();
    this.orbSlots.length = 0;
    this.slots.fill(-1);
    this.leaderNames.clear();
    this.mouthSlots.length = 0;
  }

  private welcome(r: Reader): Welcome {
    const playerId = r.u16();
    const tick = r.u32();
    const tickRate = r.u8();
    const snapshotRate = r.u8();
    const skin = r.u8();
    const name = r.str();
    const arenaRadius = r.f64();
    const foodOrigin = r.f64();
    const foodCellSize = r.f64();
    const foodCells = r.u16();
    const foodPosBits = r.u8();
    const w: Welcome = {
      type: 'welcome',
      playerId,
      tick,
      tickRate,
      snapshotRate,
      skin,
      name,
      arenaRadius,
      foodOrigin,
      foodCellSize,
      foodCells,
      foodPosBits,
      startMass: r.f32(),
      minBoostMass: r.f32(),
      baseSpeed: r.f32(),
      boostSpeed: r.f32(),
      turnRate: r.f32(),
      boostDrain: r.f32(),
      radiusBase: r.f32(),
      radiusScale: r.f32(),
      spacingFactor: r.f32(),
      segmentsPerMass: r.f32(),
      baseSegments: r.u16(),
      maxSegments: r.u16(),
      playRadius: r.f32(),
      protocolVersion: r.u8(),
    };
    this.radius = arenaRadius;
    this.tickRate = tickRate || 30;
    this.foodOrigin = foodOrigin;
    this.foodCellSize = foodCellSize || 1;
    this.foodCells = Math.max(1, foodCells);
    this.foodPosBits = foodPosBits;
    this.selfId = playerId;
    this.geometry = {
      radiusBase: w.radiusBase,
      radiusScale: w.radiusScale,
      spacingFactor: w.spacingFactor,
      maxSegments: w.maxSegments,
    };
    this.playRadius = w.playRadius;
    this.reset();
    return w;
  }

  /** Same float64 math as gridGeom.index on the server. */
  private foodCell(x: number, y: number): number {
    const n = this.foodCells;
    const coord = (v: number) => Math.min(Math.max(Math.floor((v - this.foodOrigin) / this.foodCellSize), 0), n - 1);
    return coord(y) * n + coord(x);
  }

  private forgetFood(id: number): void {
    const cell = this.foodCellOf.get(id);
    if (cell === undefined) return;
    this.foodCellOf.delete(id);
    this.cellFoods.get(cell)?.delete(id);
  }

  private snapshot(r: Reader): Snapshot {
    const flags = r.u8();
    if ((flags & SnapReset) !== 0) this.reset();
    if ((flags & SnapAbsolute) !== 0) {
      this.tick = r.uvarint() >>> 0;
      this.ack = r.uvarint() >>> 0;
    } else {
      this.tick = (this.tick + r.uvarint()) >>> 0;
      this.ack = (this.ack + r.svarint()) >>> 0;
    }
    if ((flags & SnapPlayRadius) !== 0) {
      this.playR8 = (flags & SnapAbsolute) !== 0 ? r.uvarint() : this.playR8 + r.svarint();
      this.playRadius = this.playR8 / 8;
    }
    const timers = new Array<number>(TIMER_COUNT).fill(0);
    if ((flags & SnapTimers) !== 0) {
      const mask = r.u8();
      for (let i = 0; i < TIMER_COUNT; i++) {
        if ((mask & (1 << i)) !== 0) timers[i] = r.uvarint() / this.tickRate;
      }
    }
    if ((flags & SnapRanks) !== 0) {
      this.rank = r.uvarint();
      this.total = r.uvarint();
      this.realPlayers = r.uvarint();
    }
    if ((flags & SnapOrbTotal) !== 0) this.orbTotal = r.uvarint();
    const deaths: number[] = [];
    if ((flags & SnapDeaths) !== 0) {
      for (let i = 0, n = r.uvarint(); i < n; i++) deaths.push(r.u16());
    }
    const leaderboard = (flags & SnapLeaderboard) !== 0 ? this.leaderboard(r) : null;

    const snakeCount = r.uvarint();
    const snakes: SnakeState[] = [];
    const present = new Set<number>();
    for (let i = 0; i < snakeCount; i++) {
      const s = this.decodeSnake(r);
      present.add(s.id);
      snakes.push(s);
    }
    // The server sends bodies as deltas against the previous snapshot only:
    // state of snakes absent from this one is gone.
    for (const id of this.snakes.keys()) {
      if (!present.has(id)) this.snakes.delete(id);
    }

    const foodAdds: FoodState[] = [];
    const addFood = (id: number, qx: number, qy: number, packed: number, value: number): number => {
      const x = dequantize(qx, this.radius);
      const y = dequantize(qy, this.radius);
      foodAdds.push({ id, x, y, color: packed & 0x3f, kind: (packed >>> 6) & 0x03, value });
      this.forgetFood(id);
      const cell = this.foodCell(x, y);
      this.foodCellOf.set(id, cell);
      let set = this.cellFoods.get(cell);
      if (!set) {
        set = new Set();
        this.cellFoods.set(cell, set);
      }
      set.add(id);
      return cell;
    };
    // Grouped adds: the cell index once, then the low bits of each
    // coordinate, unwrapped around the cell centre.
    const bits = this.foodPosBits;
    const mask = (1 << bits) - 1;
    const half = 1 << (bits - 1);
    const unpack = (local: number, center: number): number => {
      let d = (local - center) & mask;
      if (d >= half) d -= mask + 1;
      return center + d;
    };
    let id = 0;
    let groupCell = 0;
    for (let g = 0, groups = r.uvarint(); g < groups; g++) {
      groupCell += r.uvarint();
      const n = r.uvarint();
      const cx = groupCell % this.foodCells;
      const cy = Math.floor(groupCell / this.foodCells);
      const qcx = quantize(this.foodOrigin + (cx + 0.5) * this.foodCellSize, this.radius);
      const qcy = quantize(this.foodOrigin + (cy + 0.5) * this.foodCellSize, this.radius);
      for (let i = 0; i < n; i++) {
        id = (id + r.svarint()) >>> 0;
        const packed = r.u32();
        let qx: number;
        let qy: number;
        if ((packed & FOOD_PACK_ESCAPE) !== 0) {
          qx = r.u16();
          qy = r.u16();
        } else {
          qx = unpack((packed >>> FOOD_PACK_SHIFT) & mask, qcx);
          qy = unpack((packed >>> (FOOD_PACK_SHIFT + bits)) & mask, qcy);
        }
        const cell = addFood(id, qx, qy, packed & 0xff, r.uvarint() / 10);
        if (cell !== groupCell) throw new ProtocolError(`pellet ${id} outside its group cell ${groupCell}`);
      }
    }
    id = 0;
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      id += r.uvarint();
      const qx = r.u16();
      const qy = r.u16();
      const packed = r.u8();
      addFood(id, qx, qy, packed, r.uvarint() / 10);
    }
    const foodRemoves: number[] = [];
    let cell = 0;
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      cell += r.uvarint();
      const set = this.cellFoods.get(cell);
      if (!set) continue;
      for (const foodId of set) {
        foodRemoves.push(foodId);
        this.foodCellOf.delete(foodId);
      }
      this.cellFoods.delete(cell);
    }
    id = 0;
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      id += r.uvarint();
      foodRemoves.push(id);
      this.forgetFood(id);
    }

    this.decodeOrbs(r);
    const orbs: OrbState[] = [];
    for (const o of this.orbSlots) {
      if (!o.used) continue;
      const dir = dequantizeAngle(o.dir);
      const speed = (o.speed / 255) * ORB_SPEED_MAX;
      orbs.push({
        id: o.id,
        x: dequantize(o.x, this.radius),
        y: dequantize(o.y, this.radius),
        type: o.type,
        vx: Math.cos(dir) * speed,
        vy: Math.sin(dir) * speed,
        armRemaining: o.arm / this.tickRate,
      });
    }

    const mouthsLeftView = this.decodeMouths(r);
    const mouths: MouthState[] = [];
    for (const m of this.mouthSlots) {
      if (!m.used) continue;
      mouths.push({
        id: m.id,
        x: dequantize(m.x, this.radius),
        y: dequantize(m.y, this.radius),
        warning: m.state === 0,
        remaining: m.remain / this.tickRate,
        chewSeq: m.chew,
        entered: m.entered,
      });
      m.entered = false;
    }

    return {
      type: 'snapshot',
      tick: this.tick,
      ackSeq: this.ack,
      playRadius: this.playRadius,
      stopRemaining: timers[0],
      stopCooldown: timers[1],
      bonusRemaining: timers[2],
      invisRemaining: timers[3],
      zoomRemaining: timers[4],
      antiZoomRemaining: timers[5],
      invertRemaining: timers[6],
      magnetRemaining: timers[7],
      rank: this.rank,
      total: this.total,
      realPlayers: this.realPlayers,
      foodReset: (flags & SnapReset) !== 0,
      snakes,
      foodAdds,
      foodRemoves,
      orbs,
      orbTotal: this.orbTotal,
      deaths,
      leaderboard,
      mouths,
      mouthsLeftView,
    };
  }

  /** Applies the mouth table section; returns ids of mouths that left the view. */
  private decodeMouths(r: Reader): number[] {
    const slots = this.mouthSlots;
    const leftView: number[] = [];
    const live = (si: number, what: string): MouthSlot => {
      const m = slots[si];
      if (!m || !m.used) throw new ProtocolError(`mouth slot ${si} ${what} but unused`);
      return m;
    };
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      const g = r.uvarint();
      const m = live(Math.floor(g / 2), 'removed');
      if (g & MOUTH_GONE_LEFT_VIEW) leftView.push(m.id);
      m.used = false;
    }
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      const m = live(r.uvarint(), 'updated');
      m.x = (m.x + r.svarint()) & 0xffff;
      m.y = (m.y + r.svarint()) & 0xffff;
      m.state = r.u8();
      m.remain = r.uvarint();
      m.chew = r.u8();
    }
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      const si = r.uvarint();
      while (slots.length <= si) {
        slots.push({ used: false, id: 0, x: 0, y: 0, state: 0, remain: 0, chew: 0, entered: false });
      }
      if (slots[si].used) throw new ProtocolError(`mouth slot ${si} reused while in use`);
      const id = r.uvarint();
      const x = r.u16();
      const y = r.u16();
      const state = r.u8();
      slots[si] = {
        used: true,
        id,
        x,
        y,
        state: state & ~MOUTH_ENTERED_VIEW,
        remain: r.uvarint(),
        chew: r.u8(),
        entered: (state & MOUTH_ENTERED_VIEW) !== 0,
      };
    }
    return leftView;
  }

  private decodeOrbs(r: Reader): void {
    const slots = this.orbSlots;
    const live = (si: number, what: string): OrbSlot => {
      const o = slots[si];
      if (!o || !o.used) throw new ProtocolError(`orb slot ${si} ${what} but unused`);
      return o;
    };
    for (let i = 0, n = r.uvarint(); i < n; i++) live(r.uvarint(), 'removed').used = false;
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      const o = live(r.uvarint(), 'updated');
      o.x = (o.x + r.svarint()) & 0xffff;
      o.y = (o.y + r.svarint()) & 0xffff;
      o.dir = (o.dir + r.svarint()) & 0xffff;
      o.speed = (o.speed + r.svarint()) & 0xff;
    }
    for (let i = 0, n = r.uvarint(); i < n; i++) {
      const si = r.uvarint();
      while (slots.length <= si) slots.push({ used: false, id: 0, type: 0, x: 0, y: 0, dir: 0, speed: 0, arm: 0 });
      if (slots[si].used) throw new ProtocolError(`orb slot ${si} reused while in use`);
      slots[si] = {
        used: true,
        id: r.uvarint(),
        x: r.u16(),
        y: r.u16(),
        type: r.u8(),
        dir: r.u16(),
        speed: r.u8(),
        arm: r.uvarint(),
      };
    }
  }

  private decodeSnake(r: Reader): SnakeState {
    const flags = r.uvarint();
    const self = (flags & FlagSelf) !== 0;
    let id: number;
    if (self) {
      id = this.selfId; // the self record carries no net ID (Welcome has it)
    } else {
      const slot = r.u8();
      if ((flags & FlagBind) !== 0) {
        id = r.u16();
        if (slot !== SLOT_UNBOUND) this.slots[slot] = id;
      } else {
        id = slot === SLOT_UNBOUND ? -1 : this.slots[slot];
        if (id < 0) throw new ProtocolError(`record uses unbound slot ${slot}`);
      }
    }
    if ((flags & FlagIdentity) !== 0) {
      const skin = r.u8();
      this.identities.set(id, { skin, name: r.str() });
    }
    const identity = this.identities.get(id);
    const emote = (flags & FlagEmote) !== 0 ? r.u8() : null;
    let st = this.snakes.get(id);
    if (!st) {
      st = { mass: 0, massQ: 0, lenQ: 0, score: 0, hx: 0, hy: 0, bodyLen: 0, body: new BodyTrail() };
      this.snakes.set(id, st);
    }
    const absolute = (flags & FlagSeed) !== 0;
    if ((flags & FlagSize) !== 0) {
      if (self) {
        st.mass = r.f32();
      } else {
        if (absolute) {
          st.massQ = r.uvarint();
          st.lenQ = r.uvarint();
        } else {
          st.massQ += r.svarint();
          st.lenQ += r.svarint();
        }
        st.mass = st.massQ / 10;
        st.bodyLen = st.lenQ / 2;
      }
    }
    if ((flags & FlagScore) !== 0) st.score = absolute ? r.uvarint() : (st.score + r.svarint()) >>> 0;
    const angle = dequantizeAngle(r.u16());
    const seed = !self && (flags & FlagSeed) !== 0;
    let head: Point = { x: 0, y: 0 };
    let points: Point[] = [];
    let turnVel = 0;
    let speed = 0;
    if (self) {
      if (absolute) {
        st.hx = r.u16();
        st.hy = r.u16();
      } else {
        st.hx = (st.hx + r.svarint()) & 0xffff;
        st.hy = (st.hy + r.svarint()) & 0xffff;
      }
      head = { x: dequantize(st.hx, this.radius), y: dequantize(st.hy, this.radius) };
      const tv = r.u16();
      turnVel = (tv >= 0x8000 ? tv - 0x10000 : tv) / SELF_TURN_VEL_SCALE;
      speed = r.u16() / SELF_SPEED_SCALE;
    } else {
      const b = st.body;
      if (seed) {
        const hx = r.svarint();
        const hy = r.svarint();
        const px = hx + r.svarint();
        const py = hy + r.svarint();
        const arc = r.uvarint() / 2;
        const k = r.uvarint();
        const ox: number[] = [];
        const oy: number[] = [];
        let cx = floorDiv4(px);
        let cy = floorDiv4(py);
        for (let i = 0; i < k; i++) {
          cx += r.svarint();
          cy += r.svarint();
          ox.push(cx);
          oy.push(cy);
        }
        b.seed(ox, oy, arc, px, py, hx, hy);
      } else {
        const n = r.uvarint();
        if (!b.ok && n > 0) throw new ProtocolError(`body delta for unknown snake ${id}`);
        for (let i = 0; i < n; i++) {
          const rx = r.svarint();
          const ry = r.svarint();
          b.push(2 * b.q1x - b.q0x + rx, 2 * b.q1y - b.q0y + ry);
        }
      }
      if ((flags & FlagPinned) !== 0) b.cut(r.uvarint() / 2);
      if (b.ok) {
        b.trim(st.bodyLen * TRAIL_KEEP_FACTOR + TRAIL_KEEP_EXTRA);
        const last = b.xs.length - 1;
        head = { x: b.xs[last], y: b.ys[last] };
        const g = this.geometry;
        const spacing = Math.max(4, snakeRadius(g.radiusBase, g.radiusScale, st.mass) * g.spacingFactor);
        points = b.sample(spacing, st.bodyLen, g.maxSegments);
      }
    }
    return {
      id,
      flags,
      boost: (flags & FlagBoost) !== 0,
      self,
      stopped: (flags & FlagStopped) !== 0,
      speedUp: (flags & FlagSpeedUp) !== 0,
      speedDown: (flags & FlagSpeedDown) !== 0,
      protected: (flags & FlagProtected) !== 0,
      invisible: (flags & FlagInvisible) !== 0,
      inverted: (flags & FlagInverted) !== 0,
      magnet: (flags & FlagMagnet) !== 0,
      seed,
      skin: identity?.skin ?? 0,
      mass: st.mass,
      score: st.score,
      bodyLen: st.bodyLen,
      head,
      angle,
      turnVel,
      speed,
      name: identity?.name ?? '',
      emote,
      points,
    };
  }

  private leaderboard(r: Reader): LeaderboardEntry[] {
    const count = r.u8();
    const entries: LeaderboardEntry[] = [];
    for (let i = 0; i < count; i++) {
      const id = r.u16();
      const flags = r.u8();
      const score = r.uvarint();
      const hidden = (flags & LeaderHidden) !== 0;
      let x = 0;
      let y = 0;
      if (!hidden) {
        x = dequantize(r.u16(), this.radius);
        y = dequantize(r.u16(), this.radius);
      }
      if ((flags & LeaderName) !== 0) this.leaderNames.set(id, r.str());
      entries.push({ id, score, hidden, x, y, name: this.leaderNames.get(id) ?? '' });
    }
    return entries;
  }
}

/** Angle in radians -> u16 (0..65535 = 0..2π), the input wire format. */
export function quantizeInputAngle(angle: number): number {
  const twoPi = Math.PI * 2;
  const a = ((angle % twoPi) + twoPi) % twoPi;
  return Math.round((a / twoPi) * 65536) & 0xffff;
}

/**
 * Input for server tick `tick` (protocol v23): the tick at which the client's
 * prediction applied it. `angleQ` is already quantized (quantizeInputAngle).
 */
export function encodeInput(tick: number, angleQ: number, boost: boolean): Uint8Array<ArrayBuffer> {
  const buf = new ArrayBuffer(8);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Input);
  view.setUint32(1, tick >>> 0, true);
  view.setUint16(5, angleQ & 0xffff, true);
  view.setUint8(7, boost ? 1 : 0);
  return new Uint8Array(buf);
}

/** First frame on a socket: authenticates with the single-use join token. */
export function encodeHello(token: string): Uint8Array<ArrayBuffer> {
  const bytes = new TextEncoder().encode(token);
  const buf = new ArrayBuffer(4 + bytes.length);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Hello);
  view.setUint8(1, PROTOCOL_VERSION);
  view.setUint16(2, bytes.length, true);
  new Uint8Array(buf, 4).set(bytes);
  return new Uint8Array(buf);
}

export function encodePing(clientTime: number): Uint8Array<ArrayBuffer> {
  const buf = new ArrayBuffer(9);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Ping);
  view.setFloat64(1, clientTime, true);
  return new Uint8Array(buf);
}

export function encodeRespawn(skin: number): Uint8Array<ArrayBuffer> {
  return new Uint8Array([Msg.Respawn, skin & 0xff]);
}

export function encodeEat(foodID: number): Uint8Array<ArrayBuffer> {
  const buf = new ArrayBuffer(5);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Eat);
  view.setUint32(1, foodID, true);
  return new Uint8Array(buf);
}

export function encodeStop(): Uint8Array<ArrayBuffer> {
  return new Uint8Array([Msg.Stop]);
}

/** Reaction id 0..9 (keys 1..9,0). */
export function encodeEmote(emote: number): Uint8Array<ArrayBuffer> {
  return new Uint8Array([Msg.Emote, emote & 0xff]);
}
