import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  fetchServerDirectory,
  parseServerDirectory,
  probeServerPing,
  resolveServerOrigin,
  serverApiUrl,
  serverWsUrl,
  type GameServer,
} from '../src/servers.ts';

const superServer: GameServer = {
  id: 'super',
  name: 'Super Arena',
  description: '3 super bots',
  url: 'https://s2.leasy.fun',
  devUrl: 'http://127.0.0.1:8091',
};

test('server directory parsing validates entries and keeps fallback default', () => {
  const parsed = parseServerDirectory({
    default: 'missing',
    servers: [
      { id: 'main', name: 'Main Arena', url: '' },
      { id: 'main', name: 'Duplicate', url: 'https://dup.example' },
      { id: '', name: 'No id', url: '' },
      { id: 'super', name: 'Super Arena', description: '3 super bots', url: 'https://s2.leasy.fun' },
    ],
  });
  assert.equal(parsed.defaultId, 'main');
  assert.deepEqual(
    parsed.servers.map((server) => server.id),
    ['main', 'super'],
  );
  assert.equal(parsed.servers[1].description, '3 super bots');

  const fallback = parseServerDirectory({ servers: [] });
  assert.equal(fallback.defaultId, 'main');
  assert.equal(fallback.servers.length, 1);
});

test('server origins resolve production and Vite dev addresses', () => {
  assert.equal(resolveServerOrigin(superServer, 'https://leasy.fun', false), 'https://s2.leasy.fun');
  assert.equal(resolveServerOrigin(superServer, 'http://127.0.0.1:5173', true), 'http://127.0.0.1:8091');
  assert.equal(
    resolveServerOrigin({ ...superServer, url: 'https://leasy.fun/' }, 'https://anything.example', false),
    'https://leasy.fun',
  );
  assert.equal(serverApiUrl(superServer, '/api/ping', 'https://leasy.fun', false), 'https://s2.leasy.fun/api/ping');
  assert.equal(serverWsUrl(superServer, '/ws', 'https://leasy.fun', false), 'wss://s2.leasy.fun/ws');
  assert.equal(serverWsUrl(superServer, '/ws', 'http://127.0.0.1:5173', true), 'ws://127.0.0.1:8091/ws');
  assert.equal(serverApiUrl({ id: 'main', name: 'Main', url: '' }, '/api/join', 'https://leasy.fun', false), 'https://leasy.fun/api/join');
});

test('ping probe measures elapsed time and sends no-store CORS request', async () => {
  let time = 100;
  let seenUrl = '';
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    seenUrl = String(input);
    assert.equal(init?.cache, 'no-store');
    assert.equal(init?.mode, 'cors');
    time = 142;
    return new Response('{"ok":true}', { status: 200 });
  }) as typeof fetch;
  const ms = await probeServerPing(superServer, 'https://leasy.fun', false, {
    fetchImpl: fakeFetch,
    now: () => time,
  });
  assert.equal(ms, 42);
  assert.match(seenUrl, /^https:\/\/s2\.leasy\.fun\/api\/ping\?t=\d+$/);
});

test('ping probe reports offline on errors or non-OK responses', async () => {
  const failing = (async () => {
    throw new Error('down');
  }) as typeof fetch;
  assert.equal(await probeServerPing(superServer, 'https://leasy.fun', false, { fetchImpl: failing }), null);

  const notOk = (async () => new Response('nope', { status: 503 })) as typeof fetch;
  assert.equal(await probeServerPing(superServer, 'https://leasy.fun', false, { fetchImpl: notOk }), null);

  const wrongPayload = (async () => new Response('{"ok":false}', { status: 200 })) as typeof fetch;
  assert.equal(await probeServerPing(superServer, 'https://leasy.fun', false, { fetchImpl: wrongPayload }), null);
});

test('server directory falls back to the default when servers.json is unavailable', async () => {
  const failing = (async () => {
    throw new Error('offline');
  }) as typeof fetch;
  const directory = await fetchServerDirectory(failing);
  assert.equal(directory.defaultId, 'main');
  assert.equal(directory.servers[0].id, 'main');
  assert.equal(directory.servers[0].url, '');
});
