// Detection of mouths completely hidden under snake bodies.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { emptyCoverBody, mouthCoveredByBodies, setCoverBody, OCCLUDED_MOUTH_MAX_ALPHA, occludedMouthAlpha } from '../src/game/mouth-cover.ts';

const line = (x1: number, y1: number, x2: number, y2: number, radius: number) =>
  setCoverBody(
    emptyCoverBody(),
    [
      { x: x1, y: y1 },
      { x: x2, y: y2 },
    ],
    radius,
  );

test('a mouth is covered only when its whole circle lies under snake bodies', () => {
  assert.equal(mouthCoveredByBodies(0, 0, 40, []), false);
  assert.equal(mouthCoveredByBodies(0, 0, 40, [line(-100, 0, 100, 0, 10)]), false);
  assert.equal(mouthCoveredByBodies(0, 0, 40, [line(-100, 0, 100, 0, 50)]), true);
  assert.equal(mouthCoveredByBodies(200, 0, 40, [line(-100, 0, 100, 0, 50)]), false);
  // The union of two crossing bodies can cover the whole mouth.
  assert.equal(
    mouthCoveredByBodies(0, 0, 40, [line(-100, 0, 100, 0, 30), line(0, -100, 0, 100, 30)]),
    true,
  );
});

test('the bounding box of a body never hides a covering segment', () => {
  // A brute-force reference without the box, on random winding bodies.
  let seed = 7;
  const rnd = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  const everywhere = { minX: -1e9, minY: -1e9, maxX: 1e9, maxY: 1e9 };
  let covered = 0;
  for (let k = 0; k < 3000; k++) {
    const bodies = Array.from({ length: 4 }, () => {
      let x = (rnd() - 0.5) * 200;
      let y = (rnd() - 0.5) * 200;
      const path = Array.from({ length: 6 }, () => ({ x: (x += (rnd() - 0.5) * 60), y: (y += (rnd() - 0.5) * 60) }));
      return setCoverBody(emptyCoverBody(), path, 15 + rnd() * 50);
    });
    const got = mouthCoveredByBodies(0, 0, 30, bodies);
    assert.equal(got, mouthCoveredByBodies(0, 0, 30, bodies.map((b) => ({ ...b, ...everywhere }))));
    if (got) covered++;
  }
  assert.ok(covered > 50 && covered < 2950, `both outcomes must occur, covered ${covered}`);
});

test('covered mouth hint flickers between 0 and a low maximum alpha', () => {
  const low = occludedMouthAlpha(-Math.PI / 2 / 0.009, 0);
  const high = occludedMouthAlpha(Math.PI / 2 / 0.009, 0);
  assert.ok(Math.abs(low) < 1e-9);
  assert.ok(Math.abs(high - OCCLUDED_MOUTH_MAX_ALPHA) < 1e-9);
  assert.ok(OCCLUDED_MOUTH_MAX_ALPHA <= 0.35);
  for (let i = 0; i < 100; i++) {
    const a = occludedMouthAlpha(i * 37, 1.3);
    assert.ok(a >= 0 && a <= OCCLUDED_MOUTH_MAX_ALPHA);
  }
});
