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
  quantizeInputAngle,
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
  /** retryable: the socket dropped unexpectedly and reconnecting may help. */
  onClose(reason: string, retryable: boolean): void;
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

export const OUTDATED_MESSAGE = 'Game updated, please reload the page';

/** WebSocket close codes after which reconnecting cannot help. */
const FATAL_CLOSE_CODES = new Set([1008 /* policy */, 1003 /* unsupported */]);

// Input is sent when it changes, and at least this often as a heartbeat.
const INPUT_CHECK_MS = 33;
const INPUT_HEARTBEAT_MS = 1000;
const ANGLE_EPSILON = 24; // in 1/65536 turns (~0.13°)

export class GameClient {
  private ws: WebSocket | null = null;
  private callbacks: NetCallbacks;
  private seq = 0;
  private angle = 0;
  private boost = false;
  private sentAngleQ = -1;
  private sentBoost = false;
  private sentAt = 0;
  private inputTimer: number | null = null;
  private pingTimer: number | null = null;
  private manualClose = false;
  private fatalMessage = '';
  private decoder = new ServerDecoder();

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
    const response = await fetch(serverApiUrl(server, '/api/join', location.origin, dev), {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ name, skin, profileToken }),
    });
    if (!response.ok) {
      const text = await response.text();
      throw new Error(response.status === 429 ? 'Too many attempts, wait a few seconds' : text || `join failed: ${response.status}`);
    }
    const join = (await response.json()) as JoinResponse;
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
          this.callbacks.onClose(reason, !FATAL_CLOSE_CODES.has(event.code) && !this.fatalMessage);
        }
      };
    });
  }

  setInput(angle: number, boost: boolean): void {
    this.angle = angle;
    this.boost = boost;
  }

  respawn(skin: number): void {
    // The new snake must get the current steering right away, not at the
    // next heartbeat: force the next input check to send.
    this.sentAngleQ = -1;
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

  close(): void {
    this.manualClose = true;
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

  /** Sends steering only when it changed, plus a slow heartbeat. */
  private flushInput(): void {
    const now = performance.now();
    const q = quantizeInputAngle(this.angle);
    let diff = Math.abs(q - this.sentAngleQ);
    diff = Math.min(diff, 65536 - diff);
    const changed = this.sentAngleQ < 0 || diff >= ANGLE_EPSILON || this.boost !== this.sentBoost;
    if (!changed && now - this.sentAt < INPUT_HEARTBEAT_MS) return;
    this.seq = (this.seq + 1) >>> 0;
    if (this.send(encodeInput(this.seq, this.angle, this.boost))) {
      this.sentAngleQ = q;
      this.sentBoost = this.boost;
      this.sentAt = now;
    }
  }

  private startTimers(): void {
    this.stopTimers();
    this.sentAngleQ = -1;
    this.send(encodePing(performance.now()));
    this.inputTimer = window.setInterval(() => this.flushInput(), INPUT_CHECK_MS);
    this.pingTimer = window.setInterval(() => {
      this.send(encodePing(performance.now()));
    }, 1000);
  }

  private stopTimers(): void {
    if (this.inputTimer !== null) {
      window.clearInterval(this.inputTimer);
      this.inputTimer = null;
    }
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
  }

  private send(data: Uint8Array): boolean {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(data);
      return true;
    }
    return false;
  }
}
