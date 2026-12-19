// Binary wire format. Keep in sync with server/internal/protocol and
// protocol/PROTOCOL.md.

/** Must match server/internal/protocol.ProtocolVersion. */
export const PROTOCOL_VERSION = 14;

/** Must match orbSpeedMax in server/internal/game/orbs.go. */
export const ORB_SPEED_MAX = 300;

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
  Leaderboard: 0x83,
  Death: 0x84,
  Pong: 0x85,
  Error: 0x86,
  RemoteDeath: 0x87,
  OrbBoom: 0x88,
  OrbReverse: 0x89,
  KillNotice: 0x8A,
  OrbPickup: 0x8B,
} as const;

export const FlagBoost = 1 << 0;
export const FlagSelf = 1 << 1;
export const FlagStopped = 1 << 2;
/** The snake record carries skin + name; otherwise reuse the cached identity. */
export const FlagIdentity = 1 << 3;
/** The snake record carries a u8 emote id after the optional identity. */
export const FlagEmote = 1 << 4;
/** Active orb speed bonus: +20% / -20% of base speed. */
export const FlagSpeedUp = 1 << 5;
export const FlagSpeedDown = 1 << 6;
/** Spawn invulnerability is still active. */
export const FlagProtected = 1 << 7;
/** Invisibility bonus is active (98% transparent). */
export const FlagInvisible = 1 << 8;
/** Control inversion bonus is active (show the 💫 icon above the head). */
export const FlagInverted = 1 << 9;
/** Snapshot header flag: drop every known pellet before applying adds. */
export const SnapFoodReset = 1 << 0;

export interface SnakeIdentity {
  name: string;
  skin: number;
}

/** Per-connection cache of snake names/skins (sent once per identity). */
export type IdentityCache = Map<number, SnakeIdentity>;
const IDENTITY_CACHE_LIMIT = 4096;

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
  arenaRadius: number;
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
  skin: number;
  mass: number;
  head: Point;
  angle: number;
  name: string;
  /** Active reaction id (0..9 for keys 1..9,0), or null. */
  emote: number | null;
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

export interface FoodUpdate {
  id: number;
  value: number;
}

export interface OrbState {
  id: number;
  x: number;
  y: number;
  type: number;
  vx: number;
  vy: number;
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
  foodRemoves: number[];
  foodUpdates: FoodUpdate[];
  orbs: OrbState[];
  /** Total alive orbs on the whole map (not only the visible ones). */
  orbTotal: number;
}

export interface LeaderboardEntry {
  id: number;
  score: number;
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
}

export interface RemoteDeath {
  type: 'remoteDeath';
  id: number;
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
  | Leaderboard
  | Death
  | RemoteDeath
  | Pong
  | OrbBoom
  | OrbReverse
  | KillNotice
  | OrbPickup
  | ErrorMessage;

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

  u8(): number {
    if (this.remaining < 1) return 0;
    const v = this.view.getUint8(this.offset);
    this.offset += 1;
    return v;
  }

  u16(): number {
    if (this.remaining < 2) {
      this.offset = this.view.byteLength;
      return 0;
    }
    const v = this.view.getUint16(this.offset, true);
    this.offset += 2;
    return v;
  }

  u32(): number {
    if (this.remaining < 4) {
      this.offset = this.view.byteLength;
      return 0;
    }
    const v = this.view.getUint32(this.offset, true);
    this.offset += 4;
    return v;
  }

  f32(): number {
    if (this.remaining < 4) {
      this.offset = this.view.byteLength;
      return 0;
    }
    const v = this.view.getFloat32(this.offset, true);
    this.offset += 4;
    return v;
  }

  f64(): number {
    if (this.remaining < 8) {
      this.offset = this.view.byteLength;
      return 0;
    }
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
    return result;
  }

  svarint(): number {
    const u = this.uvarint();
    return u % 2 === 0 ? u / 2 : -(u + 1) / 2;
  }

  str(): string {
    const len = this.u8();
    if (this.remaining < len) {
      this.offset = this.view.byteLength;
      return '';
    }
    const bytes = new Uint8Array(this.view.buffer, this.view.byteOffset + this.offset, len);
    this.offset += len;
    return this.decoder.decode(bytes);
  }
}

function dequantize(q: number, radius: number): number {
  return (q / 65535) * (2 * radius) - radius;
}

function dequantizeAngle(q: number): number {
  return (q / 65535) * Math.PI * 2;
}

export function decodeServerMessage(
  buffer: ArrayBuffer,
  arenaRadius: number,
  identities: IdentityCache = new Map(),
): ServerMessage | null {
  const r = new Reader(buffer);
  const type = r.u8();
  switch (type) {
    case Msg.Welcome: {
      const playerId = r.u32();
      const tick = r.u32();
      const tickRate = r.u8();
      const snapshotRate = r.u8();
      const skin = r.u8();
      const name = r.str();
      const radius = r.f32();
      return {
        type: 'welcome',
        playerId,
        tick,
        tickRate,
        snapshotRate,
        skin,
        name,
        arenaRadius: radius,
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
    }
    case Msg.Snapshot: {
      const tick = r.u32();
      const ackSeq = r.u32();
      const playRadius = r.f32();
      const timerMask = r.u8();
      const stopRemaining = (timerMask & 1) !== 0 ? r.f32() : 0;
      const stopCooldown = (timerMask & 2) !== 0 ? r.f32() : 0;
      const bonusRemaining = (timerMask & 4) !== 0 ? r.f32() : 0;
      const invisRemaining = (timerMask & 8) !== 0 ? r.f32() : 0;
      const zoomRemaining = (timerMask & 16) !== 0 ? r.f32() : 0;
      const antiZoomRemaining = (timerMask & 32) !== 0 ? r.f32() : 0;
      const invertRemaining = (timerMask & 64) !== 0 ? r.f32() : 0;
      const magnetRemaining = (timerMask & 128) !== 0 ? r.f32() : 0;
      const rank = r.u16();
      const total = r.u16();
      const realPlayers = r.u16();
      const headerFlags = r.u8();
      const snakeCount = r.u16();
      const snakes: SnakeState[] = [];
      for (let i = 0; i < snakeCount; i++) {
        const id = r.u32();
        const flags = r.u16();
        let identity = identities.get(id);
        if ((flags & FlagIdentity) !== 0) {
          const skin = r.u8();
          identity = { skin, name: r.str() };
          if (identities.size >= IDENTITY_CACHE_LIMIT) identities.clear();
          identities.set(id, identity);
        }
        const skin = identity?.skin ?? 0;
        const name = identity?.name ?? '';
        const emote = (flags & FlagEmote) !== 0 ? r.u8() : null;
        const mass = r.f32();
        const hx = r.u16();
        const hy = r.u16();
        const angle = dequantizeAngle(r.u16());
        const pointCount = r.uvarint();
        const points: Point[] = [];
        let prevX = hx;
        let prevY = hy;
        for (let p = 0; p < pointCount; p++) {
          prevX += r.svarint();
          prevY += r.svarint();
          points.push({
            x: dequantize(prevX, arenaRadius),
            y: dequantize(prevY, arenaRadius),
          });
        }
        snakes.push({
          id,
          flags,
          boost: (flags & FlagBoost) !== 0,
          self: (flags & FlagSelf) !== 0,
          stopped: (flags & FlagStopped) !== 0,
          speedUp: (flags & FlagSpeedUp) !== 0,
          speedDown: (flags & FlagSpeedDown) !== 0,
          protected: (flags & FlagProtected) !== 0,
          invisible: (flags & FlagInvisible) !== 0,
          inverted: (flags & FlagInverted) !== 0,
          skin,
          mass,
          head: { x: dequantize(hx, arenaRadius), y: dequantize(hy, arenaRadius) },
          angle,
          name,
          emote,
          points,
        });
      }
      const addCount = r.u16();
      const foodAdds: FoodState[] = [];
      let prevFoodId = 0;
      for (let i = 0; i < addCount; i++) {
        prevFoodId += r.uvarint();
        const x = dequantize(r.u16(), arenaRadius);
        const y = dequantize(r.u16(), arenaRadius);
        const packed = r.u8();
        foodAdds.push({
          id: prevFoodId,
          x,
          y,
          color: packed & 0x3f,
          kind: (packed >>> 6) & 0x03,
          value: r.uvarint() / 10,
        });
      }
      const removeCount = r.u16();
      const foodRemoves: number[] = [];
      prevFoodId = 0;
      for (let i = 0; i < removeCount; i++) {
        prevFoodId += r.uvarint();
        foodRemoves.push(prevFoodId);
      }
      const updateCount = r.u16();
      const foodUpdates: FoodUpdate[] = [];
      for (let i = 0; i < updateCount; i++) {
        foodUpdates.push({ id: r.u32(), value: r.u16() / 10 });
      }
      const orbCount = r.u16();
      const orbs: OrbState[] = [];
      for (let i = 0; i < orbCount; i++) {
        const id = r.u32();
        const x = dequantize(r.u16(), arenaRadius);
        const y = dequantize(r.u16(), arenaRadius);
        const type = r.u8();
        const dir = (r.u16() / 65535) * Math.PI * 2;
        const speed = (r.u8() / 255) * ORB_SPEED_MAX;
        orbs.push({ id, x, y, type, vx: Math.cos(dir) * speed, vy: Math.sin(dir) * speed });
      }
      const orbTotal = r.u16();
      return {
        type: 'snapshot',
        tick,
        ackSeq,
        playRadius,
        stopRemaining,
        stopCooldown,
        bonusRemaining,
        invisRemaining,
        zoomRemaining,
        antiZoomRemaining,
        invertRemaining,
        magnetRemaining,
        rank,
        total,
        realPlayers,
        foodReset: (headerFlags & SnapFoodReset) !== 0,
        snakes,
        foodAdds,
        foodRemoves,
        foodUpdates,
        orbs,
        orbTotal,
      };
    }
    case Msg.Leaderboard: {
      const count = r.u8();
      const entries: LeaderboardEntry[] = [];
      for (let i = 0; i < count; i++) {
        entries.push({
          id: r.u32(),
          score: r.u32(),
          x: dequantize(r.u16(), arenaRadius),
          y: dequantize(r.u16(), arenaRadius),
          name: r.str(),
        });
      }
      return { type: 'leaderboard', entries };
    }
    case Msg.Death: {
      const victimId = r.u32();
      const killerId = r.u32();
      const score = r.u32();
      const bestScore = r.u32();
      const newRecord = r.u8() !== 0;
      const killerName = r.str();
      return {
        type: 'death',
        victimId,
        killerId,
        score,
        bestScore,
        newRecord,
        killerName,
        rank: r.u8(),
      };
    }
    case Msg.RemoteDeath:
      return { type: 'remoteDeath', id: r.u32() };
    case Msg.OrbBoom:
      return { type: 'orbBoom', x: r.f32(), y: r.f32(), radius: r.f32() };
    case Msg.OrbReverse:
      return {
        type: 'orbReverse',
        snakeId: r.u32(),
        x: r.f32(),
        y: r.f32(),
        angle: r.f32(),
        freeze: r.f32(),
      };
    case Msg.KillNotice:
      return { type: 'killNotice', victimName: r.str() };
    case Msg.OrbPickup:
      return { type: 'orbPickup', orbType: r.u8() };
    case Msg.Pong:
      return { type: 'pong', clientTime: r.f64() };
    case Msg.Error:
      return { type: 'error', code: r.u8(), message: r.str() };
    default:
      return null;
  }
}

/** Angle in radians -> u16 (0..65535 = 0..2π), the input wire format. */
export function quantizeInputAngle(angle: number): number {
  const twoPi = Math.PI * 2;
  const a = ((angle % twoPi) + twoPi) % twoPi;
  return Math.round((a / twoPi) * 65536) & 0xffff;
}

export function encodeInput(seq: number, angle: number, boost: boolean): Uint8Array {
  const buf = new ArrayBuffer(8);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Input);
  view.setUint32(1, seq >>> 0, true);
  view.setUint16(5, quantizeInputAngle(angle), true);
  view.setUint8(7, boost ? 1 : 0);
  return new Uint8Array(buf);
}

/** First frame on a socket: authenticates with the single-use join token. */
export function encodeHello(token: string): Uint8Array {
  const bytes = new TextEncoder().encode(token);
  const buf = new ArrayBuffer(4 + bytes.length);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Hello);
  view.setUint8(1, PROTOCOL_VERSION);
  view.setUint16(2, bytes.length, true);
  new Uint8Array(buf, 4).set(bytes);
  return new Uint8Array(buf);
}

export function encodePing(clientTime: number): Uint8Array {
  const buf = new ArrayBuffer(9);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Ping);
  view.setFloat64(1, clientTime, true);
  return new Uint8Array(buf);
}

export function encodeRespawn(skin: number): Uint8Array {
  return new Uint8Array([Msg.Respawn, skin & 0xff]);
}

export function encodeEat(foodID: number): Uint8Array {
  const buf = new ArrayBuffer(5);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Eat);
  view.setUint32(1, foodID, true);
  return new Uint8Array(buf);
}

export function encodeStop(): Uint8Array {
  return new Uint8Array([Msg.Stop]);
}

/** Reaction id 0..9 (keys 1..9,0). */
export function encodeEmote(emote: number): Uint8Array {
  return new Uint8Array([Msg.Emote, emote & 0xff]);
}
