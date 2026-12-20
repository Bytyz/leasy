// Mouths grow out of their center when appearing and collapse to 0 when
// disappearing (count shrink or relocation).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  MOUTH_APPEAR_MS,
  MOUTH_DISAPPEAR_MS,
  MOUTH_IDLE_CHEW_REMAIN_MAX,
  MOUTH_IDLE_CHEW_REMAIN_MIN,
  mouthAppearScale,
  mouthDisappearFactor,
  mouthDisappearFinished,
  mouthIdleChewDelay,
} from '../src/game/mouth-animation.ts';

test('mouth appear scale grows smoothly from 0 to 1', () => {
  assert.equal(mouthAppearScale(1000, 1000), 0);
  assert.equal(mouthAppearScale(1000 + MOUTH_APPEAR_MS / 2, 1000), 0.5);
  assert.equal(mouthAppearScale(1000 + MOUTH_APPEAR_MS, 1000), 1);
  let previous = 0;
  for (let t = 0; t <= MOUTH_APPEAR_MS; t += MOUTH_APPEAR_MS / 20) {
    const scale = mouthAppearScale(1000 + t, 1000);
    assert.ok(scale >= previous && scale >= 0 && scale <= 1);
    previous = scale;
  }
});

test('mouth disappear factor collapses smoothly from 1 to 0', () => {
  assert.equal(mouthDisappearFactor(2000, 2000), 1);
  assert.equal(mouthDisappearFactor(2000 + MOUTH_DISAPPEAR_MS / 2, 2000), 0.5);
  assert.equal(mouthDisappearFactor(2000 + MOUTH_DISAPPEAR_MS, 2000), 0);
  assert.equal(mouthDisappearFinished(2000 + MOUTH_DISAPPEAR_MS - 1, 2000), false);
  assert.equal(mouthDisappearFinished(2000 + MOUTH_DISAPPEAR_MS, 2000), true);
  let previous = 1;
  for (let t = 0; t <= MOUTH_DISAPPEAR_MS; t += MOUTH_DISAPPEAR_MS / 20) {
    const factor = mouthDisappearFactor(2000 + t, 2000);
    assert.ok(factor <= previous && factor >= 0 && factor <= 1);
    previous = factor;
  }
});

test('idle mouth chewing happens once around a third of lifetime remaining', () => {
  assert.ok(MOUTH_IDLE_CHEW_REMAIN_MIN >= 0.2);
  assert.ok(MOUTH_IDLE_CHEW_REMAIN_MAX <= 0.45);
  const average =
    (MOUTH_IDLE_CHEW_REMAIN_MIN + MOUTH_IDLE_CHEW_REMAIN_MAX) / 2;
  assert.ok(Math.abs(average - 1 / 3) < 1e-9, `average remaining fraction = ${average}`);
  const activeMs = 30000;
  for (let id = 1; id <= 50; id++) {
    const delay = mouthIdleChewDelay(activeMs, id);
    const remain = activeMs - delay;
    assert.ok(
      remain >= activeMs * MOUTH_IDLE_CHEW_REMAIN_MIN - 1e-6 &&
        remain <= activeMs * MOUTH_IDLE_CHEW_REMAIN_MAX + 1e-6,
      `remain(${id}) = ${remain}`,
    );
    assert.equal(delay, mouthIdleChewDelay(activeMs, id));
  }
});
