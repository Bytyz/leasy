import {
  decodeServerMessage,
  encodeEat,
  encodeInput,
  encodePing,
  encodeRespawn,
  encodeStop,
  type Death,
  type Leaderboard,
  type Snapshot,
  type Welcome,
} from './protocol';

export interface NetCallbacks {
  onWelcome(welcome: Welcome): void;
  onSnapshot(snapshot: Snapshot): void;
  onLeaderboard(leaderboard: Leaderboard): void;
  onDeath(death: Death): void;
  onRemoteDeath(id: number): void;
  onPong(rtt: number): void;
  onError(message: string): void;
  onClose(reason: string): void;
}

interface JoinResponse {
  token: string;
  playerId: number;
  wsPath: string;
  profileToken: string;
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

export class GameClient {
  private ws: WebSocket | null = null;
  private callbacks: NetCallbacks;
  private seq = 0;
  private angle = 0;
  private boost = false;
  private inputTimer: number | null = null;
  private pingTimer: number | null = null;
  private manualClose = false;
  private gotWelcome = false;
  private fatalMessage = '';

  playerId = 0;
  arenaRadius = 10000;
  connected = false;
  profileToken = '';
  profile: ProfileStats = { bestScore: 0, games: 0, kills: 0 };

  constructor(callbacks: NetCallbacks) {
    this.callbacks = callbacks;
  }

  async connect(name: string, skin: number, profileToken = ''): Promise<void> {
    const response = await fetch('/api/join', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ name, skin, profileToken }),
    });
    if (!response.ok) {
      const text = await response.text();
      throw new Error(text || `join failed: ${response.status}`);
    }
    const join = (await response.json()) as JoinResponse;
    this.playerId = join.playerId;
    this.profileToken = join.profileToken || '';
    this.profile = join.profile ?? { bestScore: 0, games: 0, kills: 0 };

    const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
    const url = `${scheme}://${location.host}${join.wsPath}?token=${encodeURIComponent(join.token)}`;
    const ws = new WebSocket(url);
    ws.binaryType = 'arraybuffer';
    this.ws = ws;
    this.manualClose = false;
    this.gotWelcome = false;
    this.fatalMessage = '';

    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        this.handleMessage(event.data);
      }
    };
    ws.onclose = (event) => {
      this.connected = false;
      this.stopTimers();
      if (!this.manualClose) {
        const reason = event.reason || (event.wasClean ? 'Connection closed' : 'Connection lost');
        this.callbacks.onClose(reason);
      }
    };
    ws.onerror = () => {
      // onclose carries the user-facing reason
    };

    await new Promise<void>((resolve, reject) => {
      const timeout = window.setTimeout(() => reject(new Error('Server is not responding')), 10000);
      const check = () => {
        if (this.gotWelcome) {
          window.clearTimeout(timeout);
          resolve();
        } else if (this.ws?.readyState === WebSocket.OPEN || this.ws?.readyState === WebSocket.CONNECTING) {
          window.setTimeout(check, 50);
        } else {
          window.clearTimeout(timeout);
          reject(new Error(this.fatalMessage || 'Could not connect'));
        }
      };
      window.setTimeout(check, 50);
    });
  }

  setInput(angle: number, boost: boolean): void {
    this.angle = angle;
    this.boost = boost;
  }

  respawn(skin: number): void {
    this.send(encodeRespawn(skin));
  }

  eat(foodID: number): void {
    this.send(encodeEat(foodID));
  }

  stop(): void {
    this.send(encodeStop());
  }

  close(): void {
    this.manualClose = true;
    this.connected = false;
    this.stopTimers();
    this.ws?.close();
    this.ws = null;
  }

  private handleMessage(buffer: ArrayBuffer): void {
    let message;
    try {
      message = decodeServerMessage(buffer, this.arenaRadius);
    } catch {
      return;
    }
    if (!message) return;
    switch (message.type) {
      case 'welcome':
        this.playerId = message.playerId;
        this.arenaRadius = message.arenaRadius;
        this.gotWelcome = true;
        this.connected = true;
        this.callbacks.onWelcome(message);
        this.startTimers();
        break;
      case 'snapshot':
        this.callbacks.onSnapshot(message);
        break;
      case 'leaderboard':
        this.callbacks.onLeaderboard(message);
        break;
      case 'death':
        this.callbacks.onDeath(message);
        break;
      case 'remoteDeath':
        this.callbacks.onRemoteDeath(message.id);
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
  }

  private startTimers(): void {
    this.stopTimers();
    this.inputTimer = window.setInterval(() => {
      this.seq++;
      this.send(encodeInput(this.seq, this.angle, this.boost));
    }, 33);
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

  private send(data: Uint8Array): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(data);
    }
  }
}
