import { test } from 'node:test';
import assert from 'node:assert/strict';
import { serverPingBad, serverPingText } from '../src/server-popover.ts';
import { PING_IDLE_MS, PING_MENU_MS, pingProbeDue } from '../src/server-select.ts';

const menu = { inGame: false, hidden: false, selectorOpen: false };

test('pings are never probed in a game or a hidden tab', () => {
  assert.equal(pingProbeDue(1e9, 0, { ...menu, inGame: true }), false);
  assert.equal(pingProbeDue(1e9, 0, { ...menu, hidden: true }), false);
  assert.equal(pingProbeDue(1e9, 0, { ...menu, inGame: true, selectorOpen: true }), false);
});

test('open selector probes every PING_MENU_MS, closed every PING_IDLE_MS', () => {
  const open = { ...menu, selectorOpen: true };
  assert.equal(pingProbeDue(1000 + PING_MENU_MS - 1, 1000, open), false);
  assert.equal(pingProbeDue(1000 + PING_MENU_MS, 1000, open), true);
  assert.equal(pingProbeDue(1000 + PING_MENU_MS, 1000, menu), false);
  assert.equal(pingProbeDue(1000 + PING_IDLE_MS - 1, 1000, menu), false);
  assert.equal(pingProbeDue(1000 + PING_IDLE_MS, 1000, menu), true);
  assert.equal(pingProbeDue(0, -Infinity, menu), true);
});

test('ping labels', () => {
  assert.equal(serverPingText(undefined), '- ms');
  assert.equal(serverPingText(null), 'offline');
  assert.equal(serverPingText(42.6), '43 ms');
  assert.equal(serverPingBad(undefined), false);
  assert.equal(serverPingBad(null), true);
  assert.equal(serverPingBad(150), false);
  assert.equal(serverPingBad(151), true);
});
