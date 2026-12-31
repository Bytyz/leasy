// Reconnect schedule: quick enough to resume a dropped snake, long enough to
// outlast a server restart, spread out so clients do not return all at once.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { reconnectDelay } from '../src/net/reconnect.ts';

const total = (restart: boolean, random: () => number, attempts = Infinity): number => {
  let sum = 0;
  for (let i = 0; i < attempts; i++) {
    const d = reconnectDelay(i, restart, random);
    if (d === null) break;
    sum += d;
  }
  return sum;
};

test('the first attempts fit into the 5 s the server keeps a dropped snake', () => {
  assert.ok(total(false, () => 1, 3) < 5000);
});

test('attempts go on for at least 20 s and then end', () => {
  for (const restart of [false, true]) {
    assert.ok(total(restart, () => 0) >= 20_000);
    assert.ok(total(restart, () => 1) <= 35_000);
  }
});

test('an announced restart spreads the first attempts over seconds', () => {
  assert.equal(reconnectDelay(0, true, () => 0), 500);
  assert.equal(reconnectDelay(0, true, () => 1), 3000);
});
