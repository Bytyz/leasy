// Invisibility fades over one second when entering and leaving the bonus.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { INVIS_ALPHA, INVIS_FADE_SECONDS, stepInvisibilityAlpha } from '../src/game/invisibility.ts';

const close = (actual: number, expected: number) =>
  assert.ok(Math.abs(actual - expected) < 1e-9, `${actual} != ${expected}`);

test('invisibility alpha fades down and back up over one second', () => {
  assert.equal(INVIS_FADE_SECONDS, 1);
  const mid = (1 + INVIS_ALPHA) / 2;
  close(stepInvisibilityAlpha(1, true, 0.5), mid);
  close(stepInvisibilityAlpha(mid, true, 0.5), INVIS_ALPHA);
  close(stepInvisibilityAlpha(1, true, 5), INVIS_ALPHA);
  close(stepInvisibilityAlpha(INVIS_ALPHA, false, 0.5), mid);
  close(stepInvisibilityAlpha(mid, false, 0.5), 1);
  close(stepInvisibilityAlpha(INVIS_ALPHA, false, 5), 1);
  assert.equal(stepInvisibilityAlpha(0.6, true, 0), 0.6);
});
