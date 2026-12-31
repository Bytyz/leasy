// Checks the constants the client shares with the server against
// protocol/fixtures/constants.json (written by the Go TestSharedConstants).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import * as shared from '../src/net/constants.ts';
import { SKINS } from '../src/game/config.ts';
import { DeathCause } from '../src/net/protocol.ts';

interface Sample {
  in: number;
  out: number;
}

interface SharedConstants {
  maxBodyRadius: number;
  orbRadius: number;
  orbSpeedMax: number;
  orbMagnetRadius: number;
  turnResponse: number;
  turnMaxAccel: number;
  tailGrowRate: number;
  tailShrinkRate: number;
  tailGrowMaxSpeed: number;
  speedResponseRate: number;
  eatMouthFactor: number;
  minFoodColorLuma: number;
  viewHalfDiag: number;
  cameraZoomRate: number;
  boostDrainMidMass: number;
  boostDrainHighMass: number;
  boostDrainMidRate: number;
  boostDrainMinRate: number;
  boostDrainMaxMassPerSec: number;
  radiusBase: number;
  radiusScale: number;
  snakeRadius: Sample[];
  foodRadius: Sample[];
  skins: { color: number; accent?: number }[];
  orbDurations: Record<string, number>;
  orbTypes: Record<string, number>;
  deathCauses: Record<string, number>;
}

const server = JSON.parse(
  readFileSync(new URL('../../protocol/fixtures/constants.json', import.meta.url), 'utf8'),
) as SharedConstants;

test('shared constants match the server', () => {
  assert.deepEqual(
    {
      maxBodyRadius: shared.MAX_SNAKE_RADIUS,
      orbRadius: shared.ORB_RADIUS,
      orbSpeedMax: shared.ORB_SPEED_MAX,
      orbMagnetRadius: shared.ORB_MAGNET_RADIUS,
      turnResponse: shared.TURN_RESPONSE,
      turnMaxAccel: shared.TURN_MAX_ACCEL,
      tailGrowRate: shared.TAIL_GROW_RATE,
      tailShrinkRate: shared.TAIL_SHRINK_RATE,
      tailGrowMaxSpeed: shared.TAIL_GROW_MAX_SPEED,
      speedResponseRate: shared.SPEED_RESPONSE_RATE,
      eatMouthFactor: shared.EAT_MOUTH_FACTOR,
      minFoodColorLuma: shared.MIN_FOOD_COLOR_LUMA,
      viewHalfDiag: shared.VIEW_HALF_DIAG,
      cameraZoomRate: shared.CAMERA_ZOOM_RATE,
      boostDrainMidMass: shared.BOOST_DRAIN_MID_MASS,
      boostDrainHighMass: shared.BOOST_DRAIN_HIGH_MASS,
      boostDrainMidRate: shared.BOOST_DRAIN_MID_RATE,
      boostDrainMinRate: shared.BOOST_DRAIN_MIN_RATE,
      boostDrainMaxMassPerSec: shared.BOOST_DRAIN_MAX_PER_SECOND,
    },
    {
      maxBodyRadius: server.maxBodyRadius,
      orbRadius: server.orbRadius,
      orbSpeedMax: server.orbSpeedMax,
      orbMagnetRadius: server.orbMagnetRadius,
      turnResponse: server.turnResponse,
      turnMaxAccel: server.turnMaxAccel,
      tailGrowRate: server.tailGrowRate,
      tailShrinkRate: server.tailShrinkRate,
      tailGrowMaxSpeed: server.tailGrowMaxSpeed,
      speedResponseRate: server.speedResponseRate,
      eatMouthFactor: server.eatMouthFactor,
      minFoodColorLuma: server.minFoodColorLuma,
      viewHalfDiag: server.viewHalfDiag,
      cameraZoomRate: server.cameraZoomRate,
      boostDrainMidMass: server.boostDrainMidMass,
      boostDrainHighMass: server.boostDrainHighMass,
      boostDrainMidRate: server.boostDrainMidRate,
      boostDrainMinRate: server.boostDrainMinRate,
      boostDrainMaxMassPerSec: server.boostDrainMaxMassPerSec,
    },
  );
});

test('radius formulas match the server', () => {
  for (const s of server.snakeRadius) {
    const r = shared.snakeRadius(server.radiusBase, server.radiusScale, s.in);
    assert.ok(Math.abs(r - s.out) < 1e-6, `snake radius(${s.in}) = ${r}, server ${s.out}`);
  }
  for (const s of server.foodRadius) {
    const r = shared.foodRadiusForValue(s.in);
    assert.ok(Math.abs(r - s.out) < 1e-6, `food radius(${s.in}) = ${r}, server ${s.out}`);
  }
});

test('skin palette matches the server', () => {
  assert.deepEqual(
    SKINS.map((s) => ({ color: s.color, accent: s.accent ?? 0 })),
    server.skins.map((s) => ({ color: s.color, accent: s.accent ?? 0 })),
  );
});

test('orb types, bonus durations and death causes match the server', () => {
  assert.deepEqual({ ...shared.OrbType }, server.orbTypes);
  assert.deepEqual(
    {
      antiZoom: shared.ORB_ANTI_ZOOM_SECONDS,
      invert: shared.ORB_INVERT_SECONDS,
      invis: shared.ORB_INVIS_SECONDS,
      magnet: shared.ORB_MAGNET_SECONDS,
      reverseFreeze: shared.ORB_REVERSE_FREEZE_SECONDS,
      speed: shared.ORB_SPEED_SECONDS,
      zoom: shared.ORB_ZOOM_SECONDS,
    },
    server.orbDurations,
  );
  assert.deepEqual(
    {
      none: DeathCause.None,
      headOnSmaller: DeathCause.HeadOnSmaller,
      headOnEqual: DeathCause.HeadOnEqual,
      mouth: DeathCause.Mouth,
      headOnLarger: DeathCause.HeadOnLarger,
    },
    server.deathCauses,
  );
});
