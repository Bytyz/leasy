export interface GameServer {
  id: string;
  name: string;
  description?: string;
  /** Production origin. Empty string means the current page origin. */
  url: string;
  /** Optional origin used by the Vite dev server instead of url. */
  devUrl?: string;
}

export interface ServerDirectory {
  servers: GameServer[];
  defaultId: string;
}

export const FALLBACK_SERVERS: GameServer[] = [
  { id: 'main', name: 'Main Arena', description: '', url: '' },
];

/** Resolve the origin a client should use for this server entry. */
export function resolveServerOrigin(
  server: GameServer,
  currentOrigin: string,
  dev: boolean,
): string {
  const raw = dev && server.devUrl ? server.devUrl : server.url;
  if (!raw) return currentOrigin.replace(/\/+$/, '');
  return raw.replace(/\/+$/, '');
}

export function serverApiUrl(
  server: GameServer,
  path: string,
  currentOrigin: string,
  dev: boolean,
): string {
  const origin = resolveServerOrigin(server, currentOrigin, dev);
  const suffix = path.startsWith('/') ? path : `/${path}`;
  return `${origin}${suffix}`;
}

export function serverWsUrl(
  server: GameServer,
  path: string,
  currentOrigin: string,
  dev: boolean,
): string {
  const origin = resolveServerOrigin(server, currentOrigin, dev);
  const suffix = path.startsWith('/') ? path : `/${path}`;
  const target = new URL(suffix, `${origin}/`);
  target.protocol = target.protocol === 'https:' ? 'wss:' : 'ws:';
  return target.toString();
}

export function parseServerDirectory(raw: unknown): ServerDirectory {
  const source =
    raw && typeof raw === 'object' && Array.isArray((raw as { servers?: unknown }).servers)
      ? (raw as { servers: unknown[]; default?: unknown })
      : null;
  const servers: GameServer[] = [];
  const seen = new Set<string>();
  if (source) {
    for (const item of source.servers) {
      if (!item || typeof item !== 'object') continue;
      const entry = item as Record<string, unknown>;
      const id = typeof entry.id === 'string' ? entry.id.trim() : '';
      const name = typeof entry.name === 'string' ? entry.name.trim() : '';
      if (!id || !name || seen.has(id)) continue;
      const url = typeof entry.url === 'string' ? entry.url.trim() : '';
      const devUrl = typeof entry.devUrl === 'string' ? entry.devUrl.trim() : undefined;
      const description = typeof entry.description === 'string' ? entry.description.trim() : undefined;
      seen.add(id);
      servers.push({ id, name, description, url, devUrl });
    }
  }
  if (servers.length === 0) {
    return {
      servers: FALLBACK_SERVERS.map((server) => ({ ...server })),
      defaultId: FALLBACK_SERVERS[0].id,
    };
  }
  const requested = source && typeof source.default === 'string' ? source.default.trim() : '';
  const defaultId = servers.some((server) => server.id === requested) ? requested : servers[0].id;
  return { servers, defaultId };
}

export async function fetchServerDirectory(
  fetchImpl: typeof fetch = fetch,
): Promise<ServerDirectory> {
  try {
    // Caddy serves servers.json with a short max-age (N12); a normal fetch
    // lets the browser revalidate instead of always downloading it.
    const response = await fetchImpl('/servers.json');
    if (!response.ok) throw new Error(`servers.json: ${response.status}`);
    return parseServerDirectory(await response.json());
  } catch {
    return parseServerDirectory(null);
  }
}

export async function probeServerPing(
  server: GameServer,
  currentOrigin: string,
  dev: boolean,
  options: {
    timeoutMs?: number;
    fetchImpl?: typeof fetch;
    now?: () => number;
  } = {},
): Promise<number | null> {
  const fetchImpl = options.fetchImpl ?? fetch;
  const now = options.now ?? (() => performance.now());
  const timeoutMs = options.timeoutMs ?? 3000;
  const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
  const timer =
    controller !== null
      ? setTimeout(() => controller.abort(), timeoutMs)
      : null;
  const origin = resolveServerOrigin(server, currentOrigin, dev);
  const started = now();
  try {
    const base = serverApiUrl(server, '/api/ping', currentOrigin, dev);
    const response = await fetchImpl(`${base}?t=${Date.now()}`, {
      method: 'GET',
      cache: 'no-store',
      mode: origin === currentOrigin.replace(/\/+$/, '') ? 'same-origin' : 'cors',
      signal: controller?.signal,
    });
    if (!response.ok) return null;
    const data = (await response.json()) as { ok?: unknown };
    if (!data || data.ok !== true) return null;
    return Math.max(0, now() - started);
  } catch {
    return null;
  } finally {
    if (timer !== null) clearTimeout(timer);
  }
}
