import {
  PROTOCOL_VERSION,
  ServerDecoder,
  encodeEat,
  encodeEmote,
  encodeHello,
  encodeInput,
  encodePing,
  encodeRespawn,
  encodeStop,
  type Death,
  type Leaderboard,
  type OrbBoom,
  type OrbPickup,
  type OrbReverse,
  type Snapshot,
  type Welcome,
} from './protocol';
import { serverApiUrl, serverWsUrl, type GameServer } from '../servers';

export interface NetCallbacks {
  onWelcome(welcome: Welcome): void;
  onSnapshot(snapshot: Snapshot): void;
  onLeaderboard(leaderboard: Leaderboard): void;
  onDeath(death: Death): void;
  onRemoteDeath(id: number): void;
  onOrbBoom(boom: OrbBoom): void;
  onOrbReverse(reverse: OrbReverse): void;
  onOrbPickup(pickup: OrbPickup): void;
  onKillNotice(victimName: string): void;
  onPong(rtt: number): void;
  onError(message: string): void;
  /**
   * retryable: the socket dropped unexpectedly and reconnecting may help.
   * serverRestart: the server said it is restarting (e.g. an update).
   */
  onClose(reason: string, retryable: boolean, serverRestart: boolean): void;
}

interface JoinResponse {
  token: string;
  playerId: number;
  wsPath: string;
  profileToken: string;
  protocolVersion?: number;
  profile: {
    bestScore: number;
    games: number;
    kills: number;
  };
}

export interface ProfileStats {
  bestScore: number;
  games: number;
  kills: number;
}

export const OUTDATED_MESSAGE = 'Page will be reloaded to play again';

/** WebSocket close codes after which reconnecting cannot help. */
const FATAL_CLOSE_CODES = new Set([1008 /* policy */, 1003 /* unsupported */]);
/** The server closes every socket with this code before it restarts. */
const CLOSE_SERVICE_RESTART = 1012;

/** /api/join must answer within this time, body included. */
const JOIN_TIMEOUT_MS = 8000;
const UNAVAILABLE_MESSAGE = 'Server is not responding, try again in a moment';

export class GameClient {
  private ws: WebSocket | null = null;
  private callbacks: NetCallbacks;
  private pingTimer: number | null = null;
  private manualClose = false;
  private fatalMessage = '';
  private decoder = new ServerDecoder();
  private readonly joinAbort = new AbortController();

  playerId = 0;
  serverId = '';
  connected = false;
  profileToken = '';
  profile: ProfileStats = { bestScore: 0, games: 0, kills: 0 };

  constructor(callbacks: NetCallbacks) {
    this.callbacks = callbacks;
  }

  async connect(server: GameServer, name: string, skin: number, profileToken = ''): Promise<void> {
    const dev = import.meta.env.DEV;
    const join = await this.requestJoin(serverApiUrl(server, '/api/join', location.origin, dev), {
      name,
      skin,
      profileToken,
    });
    if (join.protocolVersion !== undefined && join.protocolVersion !== PROTOCOL_VERSION) {
      throw new Error(OUTDATED_MESSAGE);
    }
    this.serverId = server.id;
    this.playerId = join.playerId;
    this.profileToken = join.profileToken || '';
    this.profile = join.profile ?? { bestScore: 0, games: 0, kills: 0 };

    // The token is not put in the URL (it would land in proxy logs); it is
    // the first frame on the socket instead.
    const ws = new WebSocket(serverWsUrl(server, join.wsPath || '/ws', location.origin, dev));
    ws.binaryType = 'arraybuffer';
    this.ws = ws;
    this.manualClose = false;
    this.fatalMessage = '';
    // Snapshots are deltas against earlier ones on the same socket.
    this.decoder = new ServerDecoder();

    await new Promise<void>((resolve, reject) => {
      let settled = false;
      const timeout = window.setTimeout(() => finish(new Error('Server is not responding')), 10000);
      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        window.clearTimeout(timeout);
        if (error) reject(error);
        else resolve();
      };
      ws.onopen = () => ws.send(encodeHello(join.token));
      ws.onmessage = (event) => {
        if (event.data instanceof ArrayBuffer) {
          const kind = this.handleMessage(event.data);
          if (kind === 'welcome') finish();
          else if (kind === 'error') finish(new Error(this.fatalMessage || 'Could not connect'));
        }
      };
      ws.onerror = () => {
        // onclose carries the user-facing reason
      };
      ws.onclose = (event) => {
        this.connected = false;
        this.stopTimers();
        if (!settled) {
          finish(new Error(this.fatalMessage || event.reason || 'Could not connect'));
          return;
        }
        if (!this.manualClose) {
          const reason = event.reason || (event.wasClean ? 'Connection closed' : 'Connection lost');
          this.callbacks.onClose(
            reason,
            !FATAL_CLOSE_CODES.has(event.code) && !this.fatalMessage,
            event.code === CLOSE_SERVICE_RESTART,
          );
        }
      };
    });
  }

  /** Requests a join token; aborted by close() or after JOIN_TIMEOUT_MS. */
  private async requestJoin(
    url: string,
    body: { name: string; skin: number; profileToken: string },
  ): Promise<JoinResponse> {
    const timeout = window.setTimeout(() => this.joinAbort.abort(), JOIN_TIMEOUT_MS);
    let status: number;
    let text: string;
    try {
      const response = await fetch(url, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify(body),
        signal: this.joinAbort.signal,
      });
      status = response.status;
      text = await response.text();
    } catch {
      // Offline, refused, timed out or cancelled: the browser's own message
      // ("Failed to fetch") says nothing useful to a player.
      throw new Error(UNAVAILABLE_MESSAGE);
    } finally {
      window.clearTimeout(timeout);
    }
    if (status === 429) throw new Error('Too many attempts, wait a few seconds');
    // 5xx bodies come from the proxy while the server restarts (HTML pages).
    if (status >= 500) throw new Error(UNAVAILABLE_MESSAGE);
    if (status < 200 || status >= 300) throw new Error(text || `join failed: ${status}`);
    return JSON.parse(text) as JoinResponse;
  }

  /**
   * Sends steering for server tick `tick` (the game's tick prediction
   * decides when, see Game.tickInput); false when the socket is not open.
   */
  sendInput(tick: number, angleQ: number, boost: boolean): boolean {
    return this.send(encodeInput(tick, angleQ, boost));
  }

  respawn(skin: number): void {
    // The game sends the current steering with its first predicted tick of
    // the new snake.
    this.send(encodeRespawn(skin));
  }

  eat(foodID: number): void {
    this.send(encodeEat(foodID));
  }

  stop(): void {
    this.send(encodeStop());
  }

  emote(id: number): void {
    this.send(encodeEmote(id));
  }

  /** Drops the socket so that the reconnect logic starts a fresh session. */
  restart(): void {
    this.ws?.close(4000, 'client restart');
  }

  close(): void {
    this.manualClose = true;
    this.joinAbort.abort();
    this.connected = false;
    this.stopTimers();
    this.ws?.close();
    this.ws = null;
  }

  private handleMessage(buffer: ArrayBuffer): string | null {
    let message;
    try {
      message = this.decoder.decode(buffer);
    } catch (error) {
      // A snapshot that contradicts the sync state cannot be applied, and
      // every later delta would build on it: reconnect for a fresh state.
      console.error('protocol error', error);
      this.ws?.close(4000, 'protocol error');
      return null;
    }
    if (!message) return null;
    switch (message.type) {
      case 'welcome':
        this.playerId = message.playerId;
        this.connected = true;
        this.callbacks.onWelcome(message);
        this.startTimers();
        break;
      case 'snapshot':
        // Pops first: they animate the last body the client has, which the
        // snapshot (no longer carrying those snakes) would drop.
        for (const id of message.deaths) this.callbacks.onRemoteDeath(id);
        this.callbacks.onSnapshot(message);
        if (message.leaderboard) this.callbacks.onLeaderboard({ type: 'leaderboard', entries: message.leaderboard });
        break;
      case 'death':
        this.callbacks.onDeath(message);
        break;
      case 'orbBoom':
        this.callbacks.onOrbBoom(message);
        break;
      case 'orbReverse':
        this.callbacks.onOrbReverse(message);
        break;
      case 'orbPickup':
        this.callbacks.onOrbPickup(message);
        break;
      case 'killNotice':
        this.callbacks.onKillNotice(message.victimName);
        break;
      case 'pong':
        this.callbacks.onPong(performance.now() - message.clientTime);
        break;
      case 'error':
        this.fatalMessage = message.message || 'Server error';
        this.callbacks.onError(this.fatalMessage);
        this.manualClose = true;
        this.ws?.close();
        break;
    }
    return message.type;
  }

  private startTimers(): void {
    this.stopTimers();
    this.send(encodePing(performance.now()));
    this.pingTimer = window.setInterval(() => {
      this.send(encodePing(performance.now()));
    }, 1000);
  }

  private stopTimers(): void {
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
  }

  private send(data: Uint8Array<ArrayBuffer>): boolean {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(data);
      return true;
    }
    return false;
  }
}
