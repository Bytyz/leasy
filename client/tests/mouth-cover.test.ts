// Detection of mouths completely hidden under snake bodies.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mouthCoveredByBodies } from '../src/game/mouth-cover.ts';

const line = (x1: number, y1: number, x2: number, y2: number, radius: number) => ({
  path: [
    { x: x1, y: y1 },
    { x: x2, y: y2 },
  ],
  radius,
});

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
