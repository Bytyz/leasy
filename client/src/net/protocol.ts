// Binary wire format. Keep in sync with server/internal/protocol and
// protocol/PROTOCOL.md.

export const Msg = {
  Input: 0x01,
  Ping: 0x02,
  Respawn: 0x03,
  Eat: 0x04,
  Stop: 0x05,
  Welcome: 0x81,
  Snapshot: 0x82,
  Leaderboard: 0x83,
  Death: 0x84,
  Pong: 0x85,
  Error: 0x86,
  RemoteDeath: 0x87,
} as const;

export const FlagBoost = 1 << 0;
export const FlagSelf = 1 << 1;
export const FlagStopped = 1 << 2;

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
}

export interface SnakeState {
  id: number;
  flags: number;
  boost: boolean;
  self: boolean;
  stopped: boolean;
  skin: number;
  mass: number;
  head: Point;
  angle: number;
  name: string;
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

export interface Snapshot {
  type: 'snapshot';
  tick: number;
  ackSeq: number;
  playRadius: number;
  /** Remaining RMB-stop freeze time in seconds for the viewing player. */
  stopRemaining: number;
  /** Remaining RMB-stop cooldown in seconds (counts from activation). */
  stopCooldown: number;
  snakes: SnakeState[];
  foodAdds: FoodState[];
  foodRemoves: number[];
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

export function decodeServerMessage(buffer: ArrayBuffer, arenaRadius: number): ServerMessage | null {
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
      };
    }
    case Msg.Snapshot: {
      const tick = r.u32();
      const ackSeq = r.u32();
      const playRadius = r.f32();
      const stopRemaining = r.f32();
      const stopCooldown = r.f32();
      const snakeCount = r.u16();
      const snakes: SnakeState[] = [];
      for (let i = 0; i < snakeCount; i++) {
        const id = r.u32();
        const flags = r.u8();
        const skin = r.u8();
        const mass = r.f32();
        const hx = r.u16();
        const hy = r.u16();
        const angle = dequantizeAngle(r.u16());
        const name = r.str();
        const pointCount = r.u16();
        const points: Point[] = [];
        for (let p = 0; p < pointCount; p++) {
          points.push({
            x: dequantize(r.u16(), arenaRadius),
            y: dequantize(r.u16(), arenaRadius),
          });
        }
        snakes.push({
          id,
          flags,
          boost: (flags & FlagBoost) !== 0,
          self: (flags & FlagSelf) !== 0,
          stopped: (flags & FlagStopped) !== 0,
          skin,
          mass,
          head: { x: dequantize(hx, arenaRadius), y: dequantize(hy, arenaRadius) },
          angle,
          name,
          points,
        });
      }
      const addCount = r.u16();
      const foodAdds: FoodState[] = [];
      for (let i = 0; i < addCount; i++) {
        foodAdds.push({
          id: r.u32(),
          x: dequantize(r.u16(), arenaRadius),
          y: dequantize(r.u16(), arenaRadius),
          color: r.u8(),
          kind: r.u8(),
          value: r.u16() / 10,
        });
      }
      const removeCount = r.u16();
      const foodRemoves: number[] = [];
      for (let i = 0; i < removeCount; i++) {
        foodRemoves.push(r.u32());
      }
      return { type: 'snapshot', tick, ackSeq, playRadius, stopRemaining, stopCooldown, snakes, foodAdds, foodRemoves };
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
    case Msg.Pong:
      return { type: 'pong', clientTime: r.f64() };
    case Msg.Error:
      return { type: 'error', code: r.u8(), message: r.str() };
    default:
      return null;
  }
}

export function encodeInput(seq: number, angle: number, boost: boolean): Uint8Array {
  const buf = new ArrayBuffer(10);
  const view = new DataView(buf);
  view.setUint8(0, Msg.Input);
  view.setUint32(1, seq, true);
  view.setFloat32(5, angle, true);
  view.setUint8(9, boost ? 1 : 0);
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
