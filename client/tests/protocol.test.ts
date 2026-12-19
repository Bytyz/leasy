// Decodes the binary fixtures produced by the Go server encoders
// (server/internal/game/fixtures_test.go) and checks that the TypeScript
// decoder agrees with protocol/fixtures/fixture.json.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  PROTOCOL_VERSION,
  decodeServerMessage,
  encodeEmote,
  encodeHello,
  encodeInput,
  quantizeInputAngle,
  type IdentityCache,
} from '../src/net/protocol.ts';

interface FixtureSnake {
  id: number;
  name: string;
  self: boolean;
  emote?: number;
  invisible?: boolean;
  inverted?: boolean;
  points: number;
}

interface FixtureFoodUpdate {
  id: number;
  value: number;
}

interface FixtureOrb {
  id: number;
  type: number;
  vx?: number;
  vy?: number;
}

interface FixtureMsg {
  kind: string;
  data: string;
  playerId?: number;
  protocolVersion?: number;
  rank?: number;
  total?: number;
  realPlayers?: number;
  foodReset?: boolean;
  snakes?: FixtureSnake[];
  adds?: number[];
  removes?: number[];
  updates?: FixtureFoodUpdate[];
  orbs?: FixtureOrb[];
  orbTotal?: number;
  bonusRemaining?: number;
  invisRemaining?: number;
  zoomRemaining?: number;
  antiZoomRemaining?: number;
  invertRemaining?: number;
  magnetRemaining?: number;
  x?: number;
  y?: number;
  angle?: number;
  freeze?: number;
  radius?: number;
  snakeId?: number;
  orbType?: number;
  name?: string;
}

const fixtures = JSON.parse(
  readFileSync(new URL('../../protocol/fixtures/fixture.json', import.meta.url), 'utf8'),
) as FixtureMsg[];

function toArrayBuffer(b64: string): ArrayBuffer {
  const bytes = Buffer.from(b64, 'base64');
  return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
}

test('client decoder matches server fixtures', () => {
  const identities: IdentityCache = new Map();
  let arenaRadius = 10000;
  for (const [i, fx] of fixtures.entries()) {
    const msg = decodeServerMessage(toArrayBuffer(fx.data), arenaRadius, identities);
    assert.ok(msg, `fixture ${i} decodes`);
    if (fx.kind === 'welcome') {
      assert.equal(msg.type, 'welcome');
      if (msg.type !== 'welcome') continue;
      arenaRadius = msg.arenaRadius;
      assert.equal(msg.playerId, fx.playerId);
      assert.equal(msg.protocolVersion, fx.protocolVersion);
      assert.equal(msg.protocolVersion, PROTOCOL_VERSION, 'client and server protocol versions differ');
      continue;
    }
    if (fx.kind === 'orbBoom') {
      assert.equal(msg.type, 'orbBoom');
      if (msg.type !== 'orbBoom') continue;
      assert.ok(Math.abs(msg.x - (fx.x ?? 0)) < 1e-4);
      assert.ok(Math.abs(msg.y - (fx.y ?? 0)) < 1e-4);
      assert.ok(Math.abs(msg.radius - (fx.radius ?? 0)) < 1e-4);
      continue;
    }
    if (fx.kind === 'orbReverse') {
      assert.equal(msg.type, 'orbReverse');
      if (msg.type !== 'orbReverse') continue;
      assert.equal(msg.snakeId, fx.snakeId ?? 0);
      assert.ok(Math.abs(msg.x - (fx.x ?? 0)) < 1e-4);
      assert.ok(Math.abs(msg.y - (fx.y ?? 0)) < 1e-4);
      assert.ok(Math.abs(msg.angle - (fx.angle ?? 0)) < 1e-4);
      assert.ok(Math.abs(msg.freeze - (fx.freeze ?? 0)) < 1e-4);
      continue;
    }
    if (fx.kind === 'killNotice') {
      assert.equal(msg.type, 'killNotice');
      if (msg.type !== 'killNotice') continue;
      assert.equal(msg.victimName, fx.name ?? '');
      continue;
    }
    if (fx.kind === 'orbPickup') {
      assert.equal(msg.type, 'orbPickup');
      if (msg.type !== 'orbPickup') continue;
      assert.equal(msg.orbType, fx.orbType ?? 0);
      continue;
    }
    assert.equal(msg.type, 'snapshot');
    if (msg.type !== 'snapshot') continue;
    assert.equal(msg.foodReset, fx.foodReset ?? false, `fixture ${i} foodReset`);
    assert.equal(msg.rank, fx.rank ?? 0, `fixture ${i} rank`);
    assert.equal(msg.total, fx.total ?? 0, `fixture ${i} total`);
    assert.equal(msg.realPlayers, fx.realPlayers ?? 0, `fixture ${i} realPlayers`);
    assert.deepEqual(
      msg.snakes.map((s) => ({
        id: s.id,
        name: s.name,
        self: s.self,
        emote: s.emote,
        invisible: s.invisible,
        inverted: s.inverted,
        points: s.points.length,
      })),
      (fx.snakes ?? []).map((s) => ({
        id: s.id,
        name: s.name,
        self: s.self,
        emote: s.emote ?? null,
        invisible: s.invisible ?? false,
        inverted: s.inverted ?? false,
        points: s.points,
      })),
      `fixture ${i} snakes`,
    );
    assert.deepEqual(msg.foodAdds.map((f) => f.id), fx.adds ?? [], `fixture ${i} adds`);
    assert.deepEqual(msg.foodRemoves, fx.removes ?? [], `fixture ${i} removes`);
    assert.deepEqual(
      msg.foodUpdates.map((u) => ({ id: u.id, value: Math.round(u.value * 10) })),
      fx.updates ?? [],
      `fixture ${i} food updates`,
    );
    assert.deepEqual(
      msg.orbs.map((o) => ({ id: o.id, type: o.type })),
      (fx.orbs ?? []).map((o) => ({ id: o.id, type: o.type })),
      `fixture ${i} orbs`,
    );
    for (const [j, orb] of msg.orbs.entries()) {
      const expected = fx.orbs?.[j];
      if (!expected) continue;
      assert.ok(Math.abs(orb.vx - (expected.vx ?? 0)) < 1e-3, `fixture ${i} orb ${j} vx`);
      assert.ok(Math.abs(orb.vy - (expected.vy ?? 0)) < 1e-3, `fixture ${i} orb ${j} vy`);
    }
    assert.equal(msg.orbTotal, fx.orbTotal ?? 0, `fixture ${i} orbTotal`);
    assert.ok(
      Math.abs(msg.bonusRemaining - (fx.bonusRemaining ?? 0)) < 1e-4,
      `fixture ${i} bonusRemaining`,
    );
    assert.ok(
      Math.abs(msg.invisRemaining - (fx.invisRemaining ?? 0)) < 1e-4,
      `fixture ${i} invisRemaining`,
    );
    assert.ok(
      Math.abs(msg.zoomRemaining - (fx.zoomRemaining ?? 0)) < 1e-4,
      `fixture ${i} zoomRemaining`,
    );
    assert.ok(
      Math.abs(msg.antiZoomRemaining - (fx.antiZoomRemaining ?? 0)) < 1e-4,
      `fixture ${i} antiZoomRemaining`,
    );
    assert.ok(
      Math.abs(msg.invertRemaining - (fx.invertRemaining ?? 0)) < 1e-4,
      `fixture ${i} invertRemaining`,
    );
    assert.ok(
      Math.abs(msg.magnetRemaining - (fx.magnetRemaining ?? 0)) < 1e-4,
      `fixture ${i} magnetRemaining`,
    );
  }
});

test('input and hello frames have the server layout', () => {
  const input = encodeInput(7, Math.PI, true);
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
