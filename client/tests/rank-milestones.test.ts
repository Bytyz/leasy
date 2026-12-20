import { test } from 'node:test';
import assert from 'node:assert/strict';
import { RankMilestones } from '../src/rank-milestones.ts';

test('first rank of a life is only the baseline', () => {
  const m = new RankMilestones();
  assert.deepEqual(m.update(2, 5, true), []);
  assert.deepEqual(m.update(1, 5, true), [{ message: 'You are #1!', kind: 'top1' }]);
});

test('spawning at #1 never announces #1 for that life', () => {
  const m = new RankMilestones();
  assert.deepEqual(m.update(1, 3, true), []);
  assert.deepEqual(m.update(2, 3, true), []);
  assert.deepEqual(m.update(1, 3, true), []);
});

test('climbing crosses every milestone once', () => {
  const m = new RankMilestones();
  m.update(40, 100, true);
  assert.deepEqual(m.update(12, 100, true), []);
  assert.deepEqual(m.update(8, 100, true), [{ message: 'Top 10! You are #8', kind: 'rank' }]);
  assert.deepEqual(m.update(2, 100, true), [{ message: 'Top 3! You are #2', kind: 'rank' }]);
  assert.deepEqual(m.update(1, 100, true), [{ message: 'You are #1!', kind: 'top1' }]);
  // Losing and regaining #1 in the same life stays quiet.
  m.update(2, 100, true);
  assert.deepEqual(m.update(1, 100, true), []);
});

test('a jump straight into the top 3 reports both milestones', () => {
  const m = new RankMilestones();
  m.update(50, 100, true);
  assert.deepEqual(m.update(3, 100, true), [
    { message: 'Top 10! You are #3', kind: 'rank' },
    { message: 'Top 3! You are #3', kind: 'rank' },
  ]);
});

test('leaving the game or reset starts a new life', () => {
  const m = new RankMilestones();
  m.update(5, 10, true);
  m.update(1, 10, true);
  assert.deepEqual(m.update(1, 10, false), []);
  assert.deepEqual(m.update(2, 10, true), []);
  assert.deepEqual(m.update(1, 10, true), [{ message: 'You are #1!', kind: 'top1' }]);
  m.reset();
  assert.deepEqual(m.update(1, 10, true), []);
});

test('invalid ranks are ignored', () => {
  const m = new RankMilestones();
  assert.deepEqual(m.update(0, 10, true), []);
  assert.deepEqual(m.update(5, 0, true), []);
  m.update(20, 30, true);
  assert.deepEqual(m.update(0, 30, true), []);
  assert.deepEqual(m.update(9, 30, true), [{ message: 'Top 10! You are #9', kind: 'rank' }]);
});
