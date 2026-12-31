// The render loop survives a throwing frame and reports a permanently broken one.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { FrameGuard, STUCK_FRAMES } from '../src/game/frame-guard.ts';

test('a throwing frame does not stop the later steps or the next frames', () => {
  const logged: unknown[] = [];
  let stuck = 0;
  const guard = new FrameGuard(() => stuck++, (e) => logged.push(e));
  let rendered = 0;
  for (let i = 0; i < STUCK_FRAMES * 3; i++) {
    guard.run(
      () => {
        if (i % 2 === 0) throw new Error('boom');
      },
      () => rendered++,
    );
  }
  assert.equal(rendered, STUCK_FRAMES * 3);
  assert.equal(stuck, 0, 'good frames in between reset the count');
  assert.equal(logged.length, 5, 'the log is not flooded');
});

test('a second of failing frames is reported once per second', () => {
  let stuck = 0;
  const guard = new FrameGuard(() => stuck++, () => {});
  const boom = () => {
    throw new Error('boom');
  };
  for (let i = 0; i < STUCK_FRAMES - 1; i++) guard.run(boom);
  assert.equal(stuck, 0);
  guard.run(boom);
  assert.equal(stuck, 1);
  for (let i = 0; i < STUCK_FRAMES; i++) guard.run(boom);
  assert.equal(stuck, 2);
});
