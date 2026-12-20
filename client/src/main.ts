import './styles.css';
import { AudioManager } from './game/audio';
import { startMenuBonusArena } from './menu-bonuses';
import { Game } from './game/game';
import { arrowDirection, arrowStartInput } from './game/steering';
import { GameClient, OUTDATED_MESSAGE } from './net/client';
import type { Welcome } from './net/protocol';
import { UI, type ProfileStats, type RecordEntry } from './ui';

const gameRoot = document.getElementById('game-root')!;
const minimap = document.getElementById('minimap') as HTMLCanvasElement;
const PROFILE_TOKEN_KEY = 'leasy.profileToken';
const PROFILE_STATS_KEY = 'leasy.profileStats';

let ui: UI;
let client: GameClient | null = null;
let connecting = false;
let pointerAngle = 0;
let mouseBoost = false;
let spaceBoost = false;
let arrowUpBoost = false;
let touchBoost = false;
let activeTouch: number | null = null;
let steerLeft = false;
let steerRight = false;
let steerFrame = 0;
let steerLast = 0;
let profileStats: ProfileStats = { bestScore: 0, games: 0, kills: 0 };
let deathUiTimer: number | null = null;
// Last identity used to play, for automatic reconnects after a dropped socket
// (Cloudflare restarts, network blips). The server keeps the snake alive for a
// few seconds and resumes it when the same profile reconnects.
let lastPlay: { name: string; skin: number } | null = null;
let reconnectAttempt = 0;
let reconnectTimer: number | null = null;
const RECONNECT_DELAYS_MS = [300, 1000, 2500];

interface FullscreenCapableElement extends HTMLElement {
  webkitRequestFullscreen?: () => Promise<void> | void;
  msRequestFullscreen?: () => Promise<void> | void;
}

interface FullscreenCapableDocument extends Document {
  webkitFullscreenElement?: Element | null;
  msFullscreenElement?: Element | null;
  webkitExitFullscreen?: () => Promise<void> | void;
  msExitFullscreen?: () => Promise<void> | void;
}

function isMobileDevice(): boolean {
  const ua = navigator.userAgent || '';
  return window.matchMedia('(pointer: coarse)').matches || /Android|iPhone|iPad|iPod|Mobile/i.test(ua);
}

function swallowFullscreenPromise(result: Promise<void> | void): void {
  if (result && typeof (result as Promise<void>).then === 'function') {
    void Promise.resolve(result).catch(() => {
      // Fullscreen can be rejected by browser policy or when already active.
    });
  }
}

function enterGameFullscreen(): void {
  if (!isMobileDevice()) return;
  const doc = document as FullscreenCapableDocument;
  if (doc.fullscreenElement || doc.webkitFullscreenElement || doc.msFullscreenElement) return;
  const root = document.documentElement as FullscreenCapableElement;
  try {
    if (root.requestFullscreen) swallowFullscreenPromise(root.requestFullscreen());
    else if (root.webkitRequestFullscreen) swallowFullscreenPromise(root.webkitRequestFullscreen());
    else if (root.msRequestFullscreen) swallowFullscreenPromise(root.msRequestFullscreen());
  } catch {
    // Fullscreen API unavailable; keep the normal browser view.
  }
}

function exitGameFullscreen(): void {
  if (!isMobileDevice()) return;
  const doc = document as FullscreenCapableDocument;
  if (!(doc.fullscreenElement || doc.webkitFullscreenElement || doc.msFullscreenElement)) return;
  try {
    if (doc.exitFullscreen) swallowFullscreenPromise(doc.exitFullscreen());
    else if (doc.webkitExitFullscreen) swallowFullscreenPromise(doc.webkitExitFullscreen());
    else if (doc.msExitFullscreen) swallowFullscreenPromise(doc.msExitFullscreen());
  } catch {
    // Ignore browsers that refuse to exit programmatically.
  }
}

function showMenuScreen(message = '', isError = false): void {
  exitGameFullscreen();
  ui.showMenu(message, isError);
}

function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStored(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // private mode: profile still works for the current tab
  }
}

function loadStoredStats(): ProfileStats {
  try {
    const raw = readStored(PROFILE_STATS_KEY);
    if (!raw) return { bestScore: 0, games: 0, kills: 0 };
    const parsed = JSON.parse(raw) as Partial<ProfileStats>;
    return {
      bestScore: Math.max(0, Number(parsed.bestScore) || 0),
      games: Math.max(0, Number(parsed.games) || 0),
      kills: Math.max(0, Number(parsed.kills) || 0),
    };
  } catch {
    return { bestScore: 0, games: 0, kills: 0 };
  }
}

function saveProfile(clientRef: GameClient | null): void {
  if (!clientRef) return;
  if (clientRef.profileToken) writeStored(PROFILE_TOKEN_KEY, clientRef.profileToken);
  profileStats = { ...clientRef.profile };
  writeStored(PROFILE_STATS_KEY, JSON.stringify(profileStats));
  ui.setProfileStats(profileStats);
}

async function refreshProfile(): Promise<void> {
  const token = readStored(PROFILE_TOKEN_KEY);
  if (!token) return;
  try {
    const response = await fetch('/api/profile', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ profileToken: token }),
      cache: 'no-store',
    });
    if (!response.ok) return;
    const data = (await response.json()) as { profile?: Partial<ProfileStats> };
    if (!data.profile || readStored(PROFILE_TOKEN_KEY) !== token) return;
    profileStats = {
      bestScore: Math.max(0, Number(data.profile.bestScore) || 0),
      games: Math.max(0, Number(data.profile.games) || 0),
      kills: Math.max(0, Number(data.profile.kills) || 0),
    };
    writeStored(PROFILE_STATS_KEY, JSON.stringify(profileStats));
    ui.setProfileStats(profileStats);
  } catch {
    // profile refresh is non-critical
  }
}

async function loadRecords(): Promise<void> {
  try {
    const response = await fetch('/api/records');
    if (!response.ok) return;
    const data = (await response.json()) as { records?: RecordEntry[] };
    ui.setRecords(data.records ?? []);
  } catch {
    // records are non-critical
  }
}

const audio = new AudioManager();
const game = new Game(gameRoot, minimap, {
  onScore: (score, mass) => ui?.setScore(score, mass),
  onRank: (rank, total) => ui?.setRank(rank, total),
  onEat: () => audio.eat(),
  onEatRequest: (foodId) => client?.eat(foodId),
  onStopState: (stopRemaining, cooldownRemaining) => ui?.setStopState(stopRemaining, cooldownRemaining),
  onBonusTimer: (kind, remainingSeconds) => ui?.setBonusTimer(kind, remainingSeconds),
  onControlInvert() {
    // The server re-anchors its stored input the same way at both ends of
    // the inversion, so the snake keeps its course until the next input.
    pointerAngle = normalizeAngle(Math.PI - pointerAngle);
    applyControl();
  },
});

function clearDeathUiTimer(): void {
  if (deathUiTimer !== null) {
    window.clearTimeout(deathUiTimer);
    deathUiTimer = null;
  }
}

function applyControl(): void {
  const boost = mouseBoost || spaceBoost || arrowUpBoost || touchBoost;
  const boosting = boost && !!client && ui?.isInGame && !game.isDead;
  client?.setInput(pointerAngle, boost);
  game.setControl(pointerAngle, boost);
  ui?.setBoostActive(!!boosting);
  audio.setBoosting(!!boosting);
}

function normalizeAngle(angle: number): number {
  const twoPi = Math.PI * 2;
  return ((angle % twoPi) + twoPi) % twoPi;
}

function resetInputState(): void {
  mouseBoost = false;
  spaceBoost = false;
  arrowUpBoost = false;
  touchBoost = false;
  activeTouch = null;
  steerLeft = false;
  steerRight = false;
  if (steerFrame !== 0) {
    window.cancelAnimationFrame(steerFrame);
    steerFrame = 0;
  }
}

const KEYBOARD_TURN_RATE = 2.944; // radians per second (two 20% reductions)

// Digits 1..9 then 0 map to reaction ids 0..9.
const EMOTE_KEYS: Record<string, number> = {
  Digit1: 0,
  Digit2: 1,
  Digit3: 2,
  Digit4: 3,
  Digit5: 4,
  Digit6: 5,
  Digit7: 6,
  Digit8: 7,
  Digit9: 8,
  Digit0: 9,
  Numpad1: 0,
  Numpad2: 1,
  Numpad3: 2,
  Numpad4: 3,
  Numpad5: 4,
  Numpad6: 5,
  Numpad7: 6,
  Numpad8: 7,
  Numpad9: 8,
  Numpad0: 9,
};

function stepKeyboardSteer(now: number): void {
  steerFrame = 0;
  if (game.isDead || (!steerLeft && !steerRight)) {
    steerLeft = false;
    steerRight = false;
    return;
  }
  const dt = Math.min(0.05, Math.max(0, (now - steerLast) / 1000));
  steerLast = now;
  // Inversion is applied by the server (and mirrored by the predictor).
  const dir = (steerRight ? 1 : 0) - (steerLeft ? 1 : 0);
  if (dir !== 0) {
    pointerAngle = normalizeAngle(pointerAngle + dir * KEYBOARD_TURN_RATE * dt);
    applyControl();
  }
  steerFrame = window.requestAnimationFrame(stepKeyboardSteer);
}

function startKeyboardSteer(): void {
  if (steerFrame === 0) {
    steerLast = performance.now();
    steerFrame = window.requestAnimationFrame(stepKeyboardSteer);
  }
}

function requestStop(): void {
  if (!ui?.isInGame || game.isDead) return;
  if (!game.requestStop()) return;
  audio.slowPress();
  ui.setStopState(1, 6);
  client?.stop();
}

function updateAngle(event: PointerEvent): void {
  // Arrow steering takes priority while held; release arrows to aim with mouse.
  if (steerLeft || steerRight) return;
  const dx = event.clientX - window.innerWidth / 2;
  const dy = event.clientY - window.innerHeight / 2;
  if (Math.abs(dx) + Math.abs(dy) > 2) {
    pointerAngle = Math.atan2(dy, dx);
  }
}

function makeClient(): GameClient {
  let self: GameClient;
  self = new GameClient({
    onWelcome(welcome: Welcome) {
      game.reset(welcome);
      ui.setConnecting(false);
      ui.hideMenu();
      connecting = false;
      profileStats = { ...self.profile };
      ui.setProfileStats(profileStats);
      audio.startMusic();
      audio.click();
      if (!readStored('leasy.tutorialSeen')) {
        writeStored('leasy.tutorialSeen', '1');
        ui.tip('Eat glowing pellets. Your head hitting another snake is death. Hold LMB / Up to boost. RMB / Down slows you 2x for 1s (6s cooldown). Use Left / Right arrows to steer.');
      }
      applyControl();
    },
    onSnapshot(snapshot) {
      ui?.setOrbCount(snapshot.orbTotal);
      ui?.setRealPlayers(snapshot.realPlayers);
      game.applySnapshot(snapshot);
    },
    onLeaderboard(leaderboard) {
      game.setLeaderboard(leaderboard.entries);
      ui.setLeaderboard(leaderboard.entries, self.playerId);
    },
    onDeath(death) {
      if (death.victimId !== self.playerId) return;
      exitGameFullscreen();
      clearDeathUiTimer();
      // Show where the head hit first, then the summary slightly later.
      game.playDeathImpact(death.killerId);
      game.markDead();
      ui.setBoostActive(false);
      audio.setBoosting(false);
      audio.death();
      ui.flashDamage();
      profileStats = {
        bestScore: death.bestScore,
        games: profileStats.games + 1,
        kills: profileStats.kills,
      };
      writeStored(PROFILE_STATS_KEY, JSON.stringify(profileStats));
      ui.setProfileStats(profileStats);
      void refreshProfile();
      ui.setFinalScore(death.score);
      deathUiTimer = window.setTimeout(() => {
        deathUiTimer = null;
        ui.showDeath(death.score, death.bestScore, death.newRecord, death.killerName, death.rank, death.deathCause);
        void refreshProfile();
      }, 720);
    },
    onRemoteDeath(id) {
      game.playRemoteDeath(id);
    },
    onOrbBoom(boom) {
      game.playOrbBlast(boom.x, boom.y, boom.radius);
      audio.explosion();
    },
    onOrbReverse(reverse) {
      game.applyOrbReverse(reverse);
      if (reverse.snakeId === self.playerId) {
        // The server stores the input that steers to the new heading.
        pointerAngle = game.steerForInput(reverse.angle);
        applyControl();
      }
    },
    onOrbPickup(pickup) {
      game.noteOrbPickup(pickup.orbType);
      if (pickup.orbType === 7) ui?.orbSizeNotice(true, pickup.scoreDelta);
      else if (pickup.orbType === 8) ui?.orbSizeNotice(false, pickup.scoreDelta);
      // Positive: speed, reverse, invisibility, zoom, magnet, cake.
      // Negative: slow, poop, anti-zoom, control inversion.
      // Bombs already play the explosion sound.
      if (pickup.orbType === 1 || pickup.orbType === 3 || pickup.orbType === 4 ||
          pickup.orbType === 5 || pickup.orbType === 6 || pickup.orbType === 7) {
        audio.positiveBonus();
      } else if (pickup.orbType === 2 || pickup.orbType === 8 || pickup.orbType === 9 || pickup.orbType === 10) {
        audio.negativeBonus();
      }
    },
    onKillNotice(victimName) {
      ui?.killNotice(victimName);
    },
    onPong(rtt) {
      ui.setPing(rtt);
      game.setRoundTripMs(rtt);
    },
    onError(message) {
      if (client === self) client = null;
      connecting = false;
      clearDeathUiTimer();
      ui?.setBoostActive(false);
      audio.setBoosting(false);
      audio.stopMusic();
      game.markDead();
      showMenuScreen(message, true);
      void loadRecords();
      void refreshProfile();
    },
    onClose(reason, retryable) {
      if (client !== self) return;
      client = null;
      connecting = false;
      ui?.setBoostActive(false);
      audio.setBoosting(false);
      // Only a live snake is worth resuming; on the death screen show the menu.
      if (retryable && lastPlay && !game.isDead && reconnectAttempt < RECONNECT_DELAYS_MS.length) {
        scheduleReconnect();
        return;
      }
      clearDeathUiTimer();
      game.markDead();
      audio.stopMusic();
      showMenuScreen(reason || 'Connection lost', true);
      void loadRecords();
      void refreshProfile();
    },
  });
  return self;
}

function scheduleReconnect(): void {
  const delay = RECONNECT_DELAYS_MS[reconnectAttempt];
  reconnectAttempt++;
  ui.toast('Connection lost, reconnecting…');
  if (reconnectTimer !== null) window.clearTimeout(reconnectTimer);
  reconnectTimer = window.setTimeout(() => {
    reconnectTimer = null;
    if (!lastPlay || client) return;
    void reconnect(lastPlay.name, lastPlay.skin);
  }, delay);
}

async function reconnect(name: string, skin: number): Promise<void> {
  if (connecting) return;
  connecting = true;
  const next = makeClient();
  client = next;
  try {
    await next.connect(name, skin, readStored(PROFILE_TOKEN_KEY) ?? '');
    saveProfile(next);
    reconnectAttempt = 0;
  } catch (error) {
    if (client === next) client = null;
    connecting = false;
    next.close();
    const message = error instanceof Error ? error.message : 'Could not connect';
    if (message !== OUTDATED_MESSAGE && reconnectAttempt < RECONNECT_DELAYS_MS.length) {
      scheduleReconnect();
      return;
    }
    clearDeathUiTimer();
    game.markDead();
    audio.stopMusic();
    showMenuScreen(message, true);
    void loadRecords();
    void refreshProfile();
  }
}

async function play(name: string, skin: number): Promise<void> {
  if (connecting) return;
  enterGameFullscreen();
  lastPlay = { name, skin };
  reconnectAttempt = 0;
  clearDeathUiTimer();
  ui.hideDeath();
  audio.ensure();
  audio.startMusic(true);
  audio.click();
  connecting = true;
  client?.close();
  client = null;
  ui.setConnecting(true);
  const next = makeClient();
  client = next;
  try {
    await next.connect(name, skin, readStored(PROFILE_TOKEN_KEY) ?? '');
    saveProfile(next);
  } catch (error) {
    if (client === next) client = null;
    connecting = false;
    next.close();
    audio.stopMusic();
    ui.setConnecting(false);
    showMenuScreen(error instanceof Error ? error.message : 'Could not connect', true);
  }
}

function respawn(): void {
  enterGameFullscreen();
  clearDeathUiTimer();
  audio.ensure();
  audio.startMusic(true);
  audio.click();
  ui.hideDeath();
  game.markRespawning();
  resetInputState();
  applyControl();
  client?.respawn(ui.selectedSkin);
}

function exitToMenu(): void {
  lastPlay = null;
  if (reconnectTimer !== null) {
    window.clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }
  clearDeathUiTimer();
  audio.ensure();
  audio.click();
  ui?.setBoostActive(false);
  audio.setBoosting(false);
  audio.stopMusic();
  ui.hideDeath();
  client?.close();
  client = null;
  connecting = false;
  game.markDead();
  showMenuScreen();
  void loadRecords();
  void refreshProfile();
}

function isTextInput(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable;
}

window.addEventListener('pointermove', (event) => {
  if (event.pointerType === 'mouse' || event.pointerId === activeTouch) {
    updateAngle(event);
    applyControl();
  }
});

window.addEventListener('pointerdown', (event) => {
  // RMB triggers the 1s 2x-slow ability (6s cooldown) while in a match.
  if (event.pointerType === 'mouse' && event.button === 2) {
    if (ui?.isInGame && !isTextInput(event.target)) {
      event.preventDefault();
      requestStop();
    }
  }
});

gameRoot.addEventListener('pointerdown', (event) => {
  if (event.pointerType === 'mouse' && event.button !== 0) return;
  updateAngle(event);
  if (event.pointerType === 'mouse') {
    mouseBoost = true;
  } else if (activeTouch === null) {
    activeTouch = event.pointerId;
  }
  applyControl();
});

window.addEventListener('pointerup', (event) => {
  if (event.pointerType === 'mouse') {
    if (event.button === 0) mouseBoost = false;
  }
  if (event.pointerId === activeTouch) activeTouch = null;
  applyControl();
});

window.addEventListener('pointercancel', (event) => {
  if (event.pointerType === 'mouse') mouseBoost = false;
  if (event.pointerId === activeTouch) activeTouch = null;
  applyControl();
});

window.addEventListener('keydown', (event) => {
  if (!ui?.isInGame || game.isDead) return;
  const emoteId = EMOTE_KEYS[event.code];
  if (emoteId !== undefined) {
    event.preventDefault();
    if (!event.repeat) client?.emote(emoteId);
    return;
  }
  const arrow = arrowDirection(event.code, event.key);
  if (arrow !== null) {
    event.preventDefault();
    switch (arrow) {
      case 'up':
        arrowUpBoost = true;
        applyControl();
        break;
      case 'down':
        if (!event.repeat) requestStop();
        break;
      case 'left':
      case 'right':
        if (!steerLeft && !steerRight) {
          // pointerAngle is always raw input; while inverted the current
          // heading must be mirrored back before arrow steering starts.
          pointerAngle = arrowStartInput(game.ownAngle, pointerAngle, game.controlInverted);
        }
        if (arrow === 'left') steerLeft = true;
        else steerRight = true;
        applyControl();
        startKeyboardSteer();
        break;
    }
    return;
  }
  if (event.code === 'Space' || event.key === ' ') {
    event.preventDefault();
    spaceBoost = true;
    applyControl();
  }
});

window.addEventListener('keyup', (event) => {
  const arrow = arrowDirection(event.code, event.key);
  if (arrow === 'up') {
    if (!arrowUpBoost) return;
    arrowUpBoost = false;
    applyControl();
    return;
  }
  if (arrow === 'left' || arrow === 'right') {
    if (ui?.isInGame) event.preventDefault();
    if (arrow === 'left') steerLeft = false;
    else steerRight = false;
    if (!steerLeft && !steerRight) {
      if (steerFrame !== 0) {
        window.cancelAnimationFrame(steerFrame);
        steerFrame = 0;
      }
      applyControl();
    }
    return;
  }
  if (event.code === 'Space' || event.key === ' ') {
    if (!spaceBoost) return;
    spaceBoost = false;
    applyControl();
  }
});

window.addEventListener('blur', () => {
  resetInputState();
  applyControl();
});

window.addEventListener('contextmenu', (event) => {
  if (ui?.isInGame) event.preventDefault();
});

// Disable browser/page zoom from mouse wheel + Ctrl, trackpad pinch, keyboard
// shortcuts and touch pinches; in-game zoom is automatic only.
window.addEventListener(
  'wheel',
  (event) => {
    if (event.ctrlKey || event.metaKey) event.preventDefault();
  },
  { passive: false },
);
gameRoot.addEventListener('wheel', (event) => event.preventDefault(), { passive: false });
window.addEventListener(
  'keydown',
  (event) => {
    if (!(event.ctrlKey || event.metaKey)) return;
    if (['+', '-', '=', '_', '0'].includes(event.key)) event.preventDefault();
  },
  { capture: true, passive: false },
);
for (const gesture of ['gesturestart', 'gesturechange', 'gestureend']) {
  window.addEventListener(gesture, (event) => event.preventDefault(), { passive: false });
}
window.addEventListener(
  'touchmove',
  (event) => {
    if (event.touches.length > 1) event.preventDefault();
  },
  { passive: false },
);

// Chrome keeps HTMLAudioElement playing when the window is minimized or the
// screen is off; pause it on visibility loss and resume when the tab returns.
document.addEventListener('visibilitychange', () => {
  if (document.hidden) audio.pauseForBackground();
  else audio.resumeFromBackground();
});
window.addEventListener('pagehide', () => {
  audio.pauseForBackground();
});
window.addEventListener('pageshow', () => {
  if (!document.hidden) audio.resumeFromBackground();
});

function hidePreloader(): void {
  const root = document.documentElement;
  const preloader = document.getElementById('preloader');
  requestAnimationFrame(() => {
    root.classList.remove('loading');
    ui?.refreshSliders();
    requestAnimationFrame(() => ui?.refreshSliders());
    if (!preloader) return;
    preloader.classList.add('done');
    const remove = () => preloader.remove();
    preloader.addEventListener('transitionend', remove, { once: true });
    window.setTimeout(remove, 600);
  });
}

async function boot(): Promise<void> {
  ui = new UI({
    onPlay: (name, skin) => {
      void play(name, skin);
    },
    onRespawn: respawn,
    onExitToMenu: exitToMenu,
    onBoostChange: (active) => {
      touchBoost = active;
      applyControl();
    },
    onToggleSfx: () => {
      audio.ensure();
      const enabled = audio.toggleSfx();
      ui.setSfxEnabled(enabled);
      if (enabled) audio.click();
    },
    onToggleMusic: () => {
      audio.ensure();
      const enabled = audio.toggleMusic();
      ui.setMusicEnabled(enabled);
      if (audio.sfxEnabled) audio.click();
    },
  });
  ui.setSfxEnabled(audio.sfxEnabled);
  ui.setMusicEnabled(audio.musicEnabled);

  profileStats = loadStoredStats();
  ui.setProfileStats(profileStats);
  void loadRecords();
  void refreshProfile();

  try {
    await game.init();
    ui.setReady(true);
    showMenuScreen();
    if (import.meta.env.DEV) {
      (window as unknown as { __leasy?: unknown }).__leasy = {
        game,
        ui,
        getClient: () => client,
        setControl: (angle: number, boost: boolean) => {
          pointerAngle = angle;
          mouseBoost = boost;
          applyControl();
        },
      };
    }
  } catch (error) {
    console.error(error);
    showMenuScreen('Your browser does not support WebGL2', true);
  } finally {
    hidePreloader();
  }
}

void boot();
startMenuBonusArena();
