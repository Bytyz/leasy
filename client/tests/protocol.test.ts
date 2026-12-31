// Decodes the binary fixtures produced by the Go server encoders
// (server/internal/game/fixtures_test.go) and checks that the TypeScript
// decoder agrees with protocol/fixtures/fixture.json, which the Go reference
// decoder (server/internal/game/wire_decoder_test.go) wrote from the same
// bytes. The stream is stateful (protocol v19), so one decoder reads it all.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  Msg,
  PROTOCOL_VERSION,
  ProtocolError,
  ServerDecoder,
  encodeEmote,
  encodeHello,
  encodeInput,
  quantizeInputAngle,
} from '../src/net/protocol.ts';

type FixturePoint = [number, number];

interface FixtureSnake {
  id: number;
  name: string;
  self: boolean;
  seed?: boolean;
  emote?: number;
  invisible?: boolean;
  inverted?: boolean;
  magnet?: boolean;
  boost?: boolean;
  mass: number;
  score?: number;
  angle: number;
  head: FixturePoint;
  turnVel?: number;
  speed?: number;
  points: FixturePoint[];
}

interface FixtureOrb {
  id: number;
  type: number;
  x: number;
  y: number;
  vx: number;
  vy: number;
  armRemaining?: number;
}

interface FixtureMouth {
  id: number;
  x: number;
  y: number;
  warning?: boolean;
  remaining?: number;
  chew?: number;
  entered?: boolean;
}

interface FixtureLeader {
  id: number;
  score: number;
  hidden?: boolean;
  x?: number;
  y?: number;
  name: string;
}

interface FixtureMsg {
  kind: string;
  data: string;
  playerId?: number;
  protocolVersion?: number;
  arenaRadius?: number;
  foodOrigin?: number;
  foodCellSize?: number;
  foodCells?: number;
  foodPosBits?: number;
  tick?: number;
  rank?: number;
  total?: number;
  realPlayers?: number;
  foodReset?: boolean;
  snakes?: FixtureSnake[];
  adds?: number[];
  removes?: number[];
  orbs?: FixtureOrb[];
  mouths?: FixtureMouth[];
  mouthsLeftView?: number[];
  orbTotal?: number;
  stopRemaining?: number;
  bonusRemaining?: number;
  invisRemaining?: number;
  zoomRemaining?: number;
  antiZoomRemaining?: number;
  invertRemaining?: number;
  magnetRemaining?: number;
  playRadius?: number;
  deaths?: number[];
  leaderboard?: boolean;
  entries?: FixtureLeader[];
  victimId?: number;
  killerId?: number;
  score?: number;
  deathCause?: number;
  winChance?: number;
  x?: number;
  y?: number;
  angle?: number;
  freeze?: number;
  radius?: number;
  snakeId?: number;
  orbType?: number;
  scoreDelta?: number;
  name?: string;
}

const fixtures = JSON.parse(
  readFileSync(new URL('../../protocol/fixtures/fixture.json', import.meta.url), 'utf8'),
) as FixtureMsg[];

function toArrayBuffer(b64: string): ArrayBuffer {
  const bytes = Buffer.from(b64, 'base64');
  return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
}

/** Fixture floats are rounded to 1e-6; f32 config values (spacing) add <1e-5. */
const EPS = 1e-4;

function near(actual: number, expected: number, what: string, eps = EPS): void {
  assert.ok(Math.abs(actual - expected) <= eps, `${what}: ${actual} vs ${expected}`);
}

/** u16 wire coordinate of a dequantized position (leaderboard, orbs). */
function requantize(v: number, radius: number): number {
  return Math.round(((v + radius) / (2 * radius)) * 65535);
}

test('client decoder matches server fixtures', () => {
  const decoder = new ServerDecoder();
  let radius = 0;
  let snapshots = 0;
  let remoteBodies = 0;
  for (const [i, fx] of fixtures.entries()) {
    const msg = decoder.decode(toArrayBuffer(fx.data));
    assert.ok(msg, `fixture ${i} decodes`);
    const at = `fixture ${i} (${fx.kind})`;
    switch (fx.kind) {
      case 'welcome': {
        assert.equal(msg.type, 'welcome');
        if (msg.type !== 'welcome') break;
        radius = msg.arenaRadius;
        assert.equal(msg.playerId, fx.playerId);
        assert.equal(msg.protocolVersion, fx.protocolVersion);
        assert.equal(msg.protocolVersion, PROTOCOL_VERSION, 'client and server protocol versions differ');
        assert.equal(msg.arenaRadius, fx.arenaRadius);
        assert.equal(msg.foodOrigin, fx.foodOrigin);
        assert.equal(msg.foodCellSize, fx.foodCellSize);
        assert.equal(msg.foodCells, fx.foodCells);
        assert.equal(msg.foodPosBits, fx.foodPosBits);
        break;
      }
      case 'snapshot': {
        assert.equal(msg.type, 'snapshot');
        if (msg.type !== 'snapshot') break;
        snapshots++;
        assert.equal(msg.tick, fx.tick ?? 0, `${at} tick`);
        assert.equal(msg.foodReset, fx.foodReset ?? false, `${at} foodReset`);
        assert.equal(msg.rank, fx.rank ?? 0, `${at} rank`);
        assert.equal(msg.total, fx.total ?? 0, `${at} total`);
        assert.equal(msg.realPlayers, fx.realPlayers ?? 0, `${at} realPlayers`);
        const expected = fx.snakes ?? [];
        assert.equal(msg.snakes.length, expected.length, `${at} snake count`);
        for (const [j, s] of msg.snakes.entries()) {
          const e = expected[j];
          const sat = `${at} snake ${e.id}`;
          assert.deepEqual(
            { id: s.id, name: s.name, self: s.self, seed: s.seed, emote: s.emote, invisible: s.invisible, inverted: s.inverted, magnet: s.magnet, boost: s.boost },
            {
              id: e.id,
              name: e.name,
              self: e.self,
              seed: e.seed ?? false,
              emote: e.emote ?? null,
              invisible: e.invisible ?? false,
              inverted: e.inverted ?? false,
              magnet: e.magnet ?? false,
              boost: e.boost ?? false,
            },
            sat,
          );
          near(s.mass, e.mass, `${sat} mass`);
          assert.equal(s.score, e.score ?? 0, `${sat} score`);
          near(s.angle, e.angle, `${sat} angle`);
          near(s.head.x, e.head[0], `${sat} head.x`);
          near(s.head.y, e.head[1], `${sat} head.y`);
          near(s.turnVel, e.turnVel ?? 0, `${sat} turnVel`);
          near(s.speed, e.speed ?? 0, `${sat} speed`);
          assert.equal(s.points.length, e.points.length, `${sat} point count`);
          for (const [k, p] of s.points.entries()) {
            near(p.x, e.points[k][0], `${sat} point ${k}.x`);
            near(p.y, e.points[k][1], `${sat} point ${k}.y`);
          }
          if (!s.self && s.points.length > 0) remoteBodies++;
        }
        assert.deepEqual(msg.foodAdds.map((f) => f.id).sort((a, b) => a - b), fx.adds ?? [], `${at} adds`);
        near(msg.playRadius, fx.playRadius ?? 0, `${at} playRadius`, 1e-9);
        assert.deepEqual(msg.deaths, fx.deaths ?? [], `${at} deaths`);
        if (fx.leaderboard) {
          assert.ok(msg.leaderboard, `${at} leaderboard present`);
          assert.deepEqual(
            msg.leaderboard.map((e) => ({
              id: e.id,
              score: e.score,
              hidden: e.hidden,
              x: e.hidden ? 0 : requantize(e.x, radius),
              y: e.hidden ? 0 : requantize(e.y, radius),
              name: e.name,
            })),
            (fx.entries ?? []).map((e) => ({
              id: e.id,
              score: e.score,
              hidden: e.hidden ?? false,
              x: e.x ?? 0,
              y: e.y ?? 0,
              name: e.name,
            })),
            `${at} leaderboard`,
          );
        } else {
          assert.equal(msg.leaderboard, null, `${at} no leaderboard`);
        }
        assert.deepEqual([...msg.foodRemoves].sort((a, b) => a - b), fx.removes ?? [], `${at} removes`);
        const orbs = fx.orbs ?? [];
        assert.equal(msg.orbs.length, orbs.length, `${at} orb count`);
        for (const [j, o] of msg.orbs.entries()) {
          const e = orbs[j];
          assert.equal(o.id, e.id, `${at} orb ${j} id`);
          assert.equal(o.type, e.type, `${at} orb ${j} type`);
          near(o.armRemaining, e.armRemaining ?? 0, `${at} orb ${j} armRemaining`);
          assert.equal(requantize(o.x, radius), e.x, `${at} orb ${j} x`);
          assert.equal(requantize(o.y, radius), e.y, `${at} orb ${j} y`);
          near(o.vx, e.vx, `${at} orb ${j} vx`);
          near(o.vy, e.vy, `${at} orb ${j} vy`);
        }
        assert.equal(msg.orbTotal, fx.orbTotal ?? 0, `${at} orbTotal`);
        const mouths = fx.mouths ?? [];
        assert.equal(msg.mouths.length, mouths.length, `${at} mouth count`);
        for (const [j, m] of msg.mouths.entries()) {
          const e = mouths[j];
          assert.equal(m.id, e.id, `${at} mouth ${j} id`);
          assert.equal(requantize(m.x, radius), e.x, `${at} mouth ${j} x`);
          assert.equal(requantize(m.y, radius), e.y, `${at} mouth ${j} y`);
          assert.equal(m.warning, e.warning ?? false, `${at} mouth ${j} warning`);
          near(m.remaining, e.remaining ?? 0, `${at} mouth ${j} remaining`, 1e-4);
          assert.equal(m.chewSeq, e.chew ?? 0, `${at} mouth ${j} chewSeq`);
          assert.equal(m.entered, e.entered ?? false, `${at} mouth ${j} entered`);
        }
        assert.deepEqual(msg.mouthsLeftView, fx.mouthsLeftView ?? [], `${at} mouthsLeftView`);
        near(msg.stopRemaining, fx.stopRemaining ?? 0, `${at} stopRemaining`, 1e-4);
        near(msg.bonusRemaining, fx.bonusRemaining ?? 0, `${at} bonusRemaining`, 1e-4);
        near(msg.invisRemaining, fx.invisRemaining ?? 0, `${at} invisRemaining`, 1e-4);
        near(msg.zoomRemaining, fx.zoomRemaining ?? 0, `${at} zoomRemaining`, 1e-4);
        near(msg.antiZoomRemaining, fx.antiZoomRemaining ?? 0, `${at} antiZoomRemaining`, 1e-4);
        near(msg.invertRemaining, fx.invertRemaining ?? 0, `${at} invertRemaining`, 1e-4);
        near(msg.magnetRemaining, fx.magnetRemaining ?? 0, `${at} magnetRemaining`, 1e-4);
        break;
      }
      case 'death':
        assert.equal(msg.type, 'death');
        if (msg.type !== 'death') break;
        assert.equal(msg.victimId, fx.victimId ?? 0);
        assert.equal(msg.killerId, fx.killerId ?? 0);
        assert.equal(msg.score, fx.score ?? 0);
        assert.equal(msg.killerName, fx.name ?? '');
        assert.equal(msg.deathCause, fx.deathCause ?? 0);
        assert.equal(msg.winChance, fx.winChance ?? 0);
        break;
      case 'orbBoom':
        assert.equal(msg.type, 'orbBoom');
        if (msg.type !== 'orbBoom') break;
        near(msg.x, fx.x ?? 0, `${at} x`, 1e-4);
        near(msg.y, fx.y ?? 0, `${at} y`, 1e-4);
        near(msg.radius, fx.radius ?? 0, `${at} radius`, 1e-4);
        break;
      case 'orbReverse':
        assert.equal(msg.type, 'orbReverse');
        if (msg.type !== 'orbReverse') break;
        assert.equal(msg.snakeId, fx.snakeId ?? 0);
        near(msg.x, fx.x ?? 0, `${at} x`, 1e-4);
        near(msg.y, fx.y ?? 0, `${at} y`, 1e-4);
        near(msg.angle, fx.angle ?? 0, `${at} angle`, 1e-4);
        near(msg.freeze, fx.freeze ?? 0, `${at} freeze`, 1e-4);
        break;
      case 'killNotice':
        assert.equal(msg.type, 'killNotice');
        if (msg.type !== 'killNotice') break;
        assert.equal(msg.victimName, fx.name ?? '');
        break;
      case 'orbPickup':
        assert.equal(msg.type, 'orbPickup');
        if (msg.type !== 'orbPickup') break;
        assert.equal(msg.orbType, fx.orbType ?? 0);
        assert.equal(msg.scoreDelta, fx.scoreDelta ?? 0);
        break;
      default:
        assert.fail(`unknown fixture kind ${fx.kind}`);
    }
  }
  assert.ok(snapshots >= 10, 'fixture stream has snapshots');
  assert.ok(remoteBodies >= 5, 'fixture stream has rebuilt remote bodies');
});

test('decoder rejects truncated and trailing frames', () => {
  const exact = (bytes: Uint8Array): ArrayBuffer =>
    bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer;
  const ping = new Uint8Array(9);
  ping[0] = Msg.Pong;
  new DataView(ping.buffer).setFloat64(1, 1234.5, true);
  const ok = new ServerDecoder().decode(exact(ping));
  assert.equal(ok?.type, 'pong');

  const truncatedPing = ping.slice(0, ping.length - 1);
  assert.throws(
    () => new ServerDecoder().decode(exact(truncatedPing)),
    ProtocolError,
    'truncated fixed field',
  );
  const emptyPickup = new Uint8Array([0x8b]);
  assert.throws(
    () => new ServerDecoder().decode(exact(emptyPickup)),
    ProtocolError,
    'missing trailing field',
  );
  const truncatedString = new Uint8Array([0x8a, 0x05, 0x41]);
  assert.throws(
    () => new ServerDecoder().decode(exact(truncatedString)),
    ProtocolError,
    'truncated string payload',
  );
  const trailing = new Uint8Array(ping.length + 1);
  trailing.set(ping);
  assert.throws(
    () => new ServerDecoder().decode(exact(trailing)),
    ProtocolError,
    'trailing bytes after a complete message',
  );
});

test('a body delta without a prior seed is a protocol error', () => {
  const decoder = new ServerDecoder();
  const welcome = fixtures.find((f) => f.kind === 'welcome');
  assert.ok(welcome);
  decoder.decode(toArrayBuffer(welcome.data));
  // Snapshot: absolute header, one remote snake bound to slot 0 as net id 1
  // (flags = FlagBind) with a 1-point body delta and no seed.
  const bytes = new Uint8Array([0x82, 0x01, 0x00, 0x00, 0x01, 0x80, 0x80, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00]);
  assert.throws(() => decoder.decode(bytes.buffer), /unknown snake/);
});

test('a record on a slot that was never bound is a protocol error', () => {
  const decoder = new ServerDecoder();
  const welcome = fixtures.find((f) => f.kind === 'welcome');
  assert.ok(welcome);
  decoder.decode(toArrayBuffer(welcome.data));
  // One remote record (flags 0) on slot 3 without FlagBind.
  const bytes = new Uint8Array([0x82, 0x01, 0x00, 0x00, 0x01, 0x00, 0x03, 0x00, 0x00, 0x00]);
  assert.throws(() => decoder.decode(bytes.buffer), /unbound slot 3/);
});

test('input and hello frames have the server layout', () => {
  const input = encodeInput(7, quantizeInputAngle(Math.PI), true);
  assert.equal(input.length, 8);
  const view = new DataView(input.buffer);
  assert.equal(view.getUint8(0), 0x01);
  assert.equal(view.getUint32(1, true), 7);
  assert.equal(view.getUint16(5, true), 32768);
  assert.equal(view.getUint8(7), 1);
  assert.equal(quantizeInputAngle(-Math.PI / 2), 49152);

  const hello = encodeHello('tok.sig');
  const hv = new DataView(hello.buffer);
  assert.equal(hv.getUint8(0), 0x06);
  assert.equal(hv.getUint8(1), PROTOCOL_VERSION);
  assert.equal(hv.getUint16(2, true), 7);
  assert.equal(new TextDecoder().decode(hello.subarray(4)), 'tok.sig');

  const emote = encodeEmote(9);
  assert.equal(emote.length, 2);
  assert.equal(emote[0], 0x07);
  assert.equal(emote[1], 9);
});
