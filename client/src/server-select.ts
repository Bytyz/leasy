// Server selection state: the server directory, the selected server, each
// server's stored profile (token + stats), the records table and the
// /api/ping probes shown in the server selector.
//
// Pings are only probed while the menu is visible (N9): every PING_MENU_MS
// while the selector is open, otherwise every PING_IDLE_MS. In a game the
// round trip comes from the socket's Pong instead.

import {
  FALLBACK_SERVERS,
  fetchServerDirectory,
  probeServerPing,
  serverApiUrl,
  type GameServer,
  type ServerDirectory,
} from './servers.ts';
import type { ProfileStats, RecordEntry } from './ui';

const LEGACY_PROFILE_TOKEN_KEY = 'leasy.profileToken';
const LEGACY_PROFILE_STATS_KEY = 'leasy.profileStats';
const PROFILE_TOKEN_PREFIX = 'leasy.profileToken';
const PROFILE_STATS_PREFIX = 'leasy.profileStats';
const SERVER_ID_KEY = 'leasy.serverId';
/** Probe cadence while the server selector is open. */
export const PING_MENU_MS = 4000;
/** Probe cadence in the menu with the selector closed. */
export const PING_IDLE_MS = 30000;

export function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeStored(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // private mode: profile still works for the current tab
  }
}

export function profileTokenKey(serverId: string): string {
  return `${PROFILE_TOKEN_PREFIX}.${serverId}`;
}

export function profileStatsKey(serverId: string): string {
  return `${PROFILE_STATS_PREFIX}.${serverId}`;
}

const EMPTY_STATS: ProfileStats = { bestScore: 0, games: 0, kills: 0 };

/**
 * Whether a ping probe is due: never in a game or a hidden tab; in the menu
 * every PING_MENU_MS with the selector open, else every PING_IDLE_MS.
 */
export function pingProbeDue(
  now: number,
  lastProbe: number,
  state: { inGame: boolean; hidden: boolean; selectorOpen: boolean },
): boolean {
  if (state.inGame || state.hidden) return false;
  const every = state.selectorOpen ? PING_MENU_MS : PING_IDLE_MS;
  return now - lastProbe >= every;
}

/** What the selection needs from the UI. */
export interface ServerSelectView {
  readonly isInGame: boolean;
  readonly isServerPopoverOpen: boolean;
  setServers(servers: GameServer[], selectedId: string): void;
  setSelectedServer(serverId: string): void;
  setServerPing(serverId: string, ms: number | null): void;
  setProfileStats(stats: ProfileStats): void;
  setRecords(records: RecordEntry[]): void;
}

export class ServerSelect {
  servers: GameServer[] = [];
  selectedId = '';
  profileStats: ProfileStats = { ...EMPTY_STATS };
  private status = new Map<string, number | null>();
  private pingInFlight = false;
  private lastProbe = -Infinity;
  private pingTimer: number | null = null;
  private readonly view: ServerSelectView;
  /** True while a game connection exists (no ping polling then). */
  private readonly playing: () => boolean;

  constructor(view: ServerSelectView, playing: () => boolean) {
    this.view = view;
    this.playing = playing;
  }

  /** Applies a fetched directory and restores the stored selection. */
  init(directory: ServerDirectory): void {
    this.servers = directory.servers;
    const stored = readStored(SERVER_ID_KEY);
    this.selectedId =
      stored && this.servers.some((server) => server.id === stored) ? stored : directory.defaultId;
    this.migrateLegacyProfile(directory.defaultId);
    this.view.setServers(this.servers, this.selectedId);
    this.profileStats = this.loadStoredStats(this.selectedId);
    this.view.setProfileStats(this.profileStats);
    void this.loadRecords(this.selectedId);
    void this.refreshProfile(this.selectedId);
    this.startPingLoop();
  }

  /** Fetches servers.json (the fallback list when it is unavailable). */
  static fetchDirectory(): Promise<ServerDirectory> {
    return fetchServerDirectory();
  }

  byId(serverId: string): GameServer | undefined {
    return this.servers.find((server) => server.id === serverId);
  }

  current(): GameServer {
    return this.byId(this.selectedId) ?? this.servers[0] ?? FALLBACK_SERVERS[0];
  }

  url(server: GameServer, path: string): string {
    return serverApiUrl(server, path, location.origin, import.meta.env.DEV);
  }

  select(serverId: string): void {
    if (serverId === this.selectedId || !this.byId(serverId)) return;
    this.selectedId = serverId;
    writeStored(SERVER_ID_KEY, serverId);
    this.profileStats = this.loadStoredStats(serverId);
    this.view.setSelectedServer(serverId);
    this.view.setProfileStats(this.profileStats);
    this.view.setRecords([]);
    void this.refreshProfile(serverId);
    void this.loadRecords(serverId);
    void this.probePings(true);
  }

  /** Stores and shows new stats for a server (death, profile refresh). */
  setStats(serverId: string, stats: ProfileStats): void {
    writeStored(profileStatsKey(serverId), JSON.stringify(stats));
    if (serverId === this.selectedId) {
      this.profileStats = stats;
      this.view.setProfileStats(stats);
    }
  }

  /** Stored profile token of a server ('' when none). */
  token(serverId: string): string {
    return readStored(profileTokenKey(serverId)) ?? '';
  }

  saveToken(serverId: string, token: string): void {
    if (token) writeStored(profileTokenKey(serverId), token);
  }

  private migrateLegacyProfile(defaultServerId: string): void {
    const token = readStored(LEGACY_PROFILE_TOKEN_KEY);
    if (token && !readStored(profileTokenKey(defaultServerId))) {
      writeStored(profileTokenKey(defaultServerId), token);
    }
    const stats = readStored(LEGACY_PROFILE_STATS_KEY);
    if (stats && !readStored(profileStatsKey(defaultServerId))) {
      writeStored(profileStatsKey(defaultServerId), stats);
    }
  }

  loadStoredStats(serverId = this.selectedId): ProfileStats {
    try {
      const raw = readStored(profileStatsKey(serverId));
      if (!raw) return { ...EMPTY_STATS };
      const parsed = JSON.parse(raw) as Partial<ProfileStats>;
      return {
        bestScore: Math.max(0, Number(parsed.bestScore) || 0),
        games: Math.max(0, Number(parsed.games) || 0),
        kills: Math.max(0, Number(parsed.kills) || 0),
      };
    } catch {
      return { ...EMPTY_STATS };
    }
  }

  async refreshProfile(serverId = this.selectedId): Promise<void> {
    const server = this.byId(serverId);
    if (!server) return;
    const token = readStored(profileTokenKey(serverId));
    if (!token) {
      if (serverId === this.selectedId) this.setStats(serverId, { ...EMPTY_STATS });
      return;
    }
    try {
      const response = await fetch(this.url(server, '/api/profile'), {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ profileToken: token }),
        cache: 'no-store',
      });
      if (!response.ok) return;
      const data = (await response.json()) as { profile?: Partial<ProfileStats> };
      if (!data.profile || readStored(profileTokenKey(serverId)) !== token) return;
      this.setStats(serverId, {
        bestScore: Math.max(0, Number(data.profile.bestScore) || 0),
        games: Math.max(0, Number(data.profile.games) || 0),
        kills: Math.max(0, Number(data.profile.kills) || 0),
      });
    } catch {
      // profile refresh is non-critical
    }
  }

  async loadRecords(serverId = this.selectedId): Promise<void> {
    const server = this.byId(serverId);
    if (!server) return;
    try {
      // The server answers with a short public max-age; let the browser
      // reuse it instead of forcing a fetch on every death (N11).
      const response = await fetch(this.url(server, '/api/records'));
      if (!response.ok) return;
      const data = (await response.json()) as { records?: RecordEntry[] };
      if (serverId !== this.selectedId) return;
      this.view.setRecords(data.records ?? []);
    } catch {
      // records are non-critical
    }
  }

  /**
   * Probes every server's /api/ping. force skips the cadence check (menu
   * shown, selector opened, server picked); during a game only while the
   * selector is open (the respawn screen).
   */
  async probePings(force = false): Promise<void> {
    if (this.pingInFlight || this.servers.length === 0) return;
    const state = {
      inGame: this.playing() || this.view.isInGame,
      hidden: document.hidden,
      selectorOpen: this.view.isServerPopoverOpen,
    };
    // A forced probe also runs on the respawn screen once its selector is
    // opened (the player is dead, so no game traffic competes).
    const blocked = state.hidden || (state.inGame && !state.selectorOpen);
    if (force ? blocked : !pingProbeDue(performance.now(), this.lastProbe, state)) return;
    this.pingInFlight = true;
    this.lastProbe = performance.now();
    try {
      const servers = this.servers.slice();
      const results = await Promise.all(
        servers.map(async (server) => ({
          id: server.id,
          ms: await probeServerPing(server, location.origin, import.meta.env.DEV),
        })),
      );
      for (const { id, ms } of results) {
        if (!this.byId(id)) continue;
        this.status.set(id, ms);
        this.view.setServerPing(id, ms);
      }
      // Never leave the menu pointing at an offline map when another is up.
      if (!this.playing() && !this.view.isInGame && this.status.get(this.selectedId) === null) {
        const fallback = this.servers.find((server) => typeof this.status.get(server.id) === 'number');
        if (fallback && fallback.id !== this.selectedId) this.select(fallback.id);
      }
    } finally {
      this.pingInFlight = false;
    }
  }

  private startPingLoop(): void {
    if (this.pingTimer !== null) return;
    void this.probePings(true);
    this.pingTimer = window.setInterval(() => void this.probePings(), PING_MENU_MS);
  }
}
