// Cache-busting reload URL used when an outdated client is replaced.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cacheBustedUrl, RELOAD_DELAY_MS } from '../src/update-reload.ts';

test('update reload waits one second and busts the current URL cache', () => {
  assert.equal(RELOAD_DELAY_MS, 1000);
  assert.equal(
    cacheBustedUrl('https://leasy.fun/?ref=test#arena', 12345),
    'https://leasy.fun/?ref=test&_reload=12345#arena',
  );
  assert.equal(
    cacheBustedUrl('https://leasy.fun/path?foo=1', 99),
    'https://leasy.fun/path?foo=1&_reload=99',
  );
});
