import './styles.css';
import { AudioManager } from './game/audio';
import { startMenuBonusArena } from './menu-bonuses';
import { Game } from './game/game';
import { arrowDirection, arrowStartInput, inputForHeading } from './game/steering';
import { Joystick } from './joystick';
import { GameClient, OUTDATED_MESSAGE } from './net/client';
import { OrbType } from './net/constants';
import { DeathCause, type Welcome } from './net/protocol';
import { reconnectDelay, STABLE_SESSION_MS } from './net/reconnect';
import { ServerSelect, readStored, writeStored } from './server-select';
import { cacheBustedUrl, clearBrowserCaches, RELOAD_DELAY_MS } from './update-reload';
import { UI } from './ui';

const gameRoot = document.getElementById('game-root')!;
const minimap = document.getElementById('minimap') as HTMLCanvasElement;

let ui: UI;
let serverSelect: ServerSelect;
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
let deathUiTimer: number | null = null;
// Last identity used to play, for automatic reconnects after a dropped socket
// (Cloudflare restarts, network blips). The server keeps the snake alive for a
// few seconds and resumes it when the same profile reconnects.
let lastPlay: { serverId: string; name: string; skin: number } | null = null;
let reconnectAttempt = 0;
let reconnectTimer: number | null = null;
let updateReloadTimer: number | null = null;
let sessionStartedAt = 0;
let lastSceneRestartAt = 0;
/** A scene that breaks again this soon after a restart is given up on. */
const SCENE_RESTART_MIN_INTERVAL_MS = 30_000;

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

function forceReloadForUpdate(): void {
  const navigate = () => {
    window.location.replace(cacheBustedUrl(window.location.href, Date.now()));
  };
  void clearBrowserCaches()
    .catch(() => {})
    .finally(navigate);
}

function scheduleUpdateReload(): void {
  if (updateReloadTimer !== null) return;
  updateReloadTimer = window.setTimeout(() => {
    updateReloadTimer = null;
    forceReloadForUpdate();
  }, RELOAD_DELAY_MS);
}

function showMenuScreen(message = '', isError = false): void {
  exitGameFullscreen();
  ui.showMenu(message, isError);
  void serverSelect?.probePings(true);
  if (message === OUTDATED_MESSAGE) scheduleUpdateReload();
}

function saveProfile(clientRef: GameClient | null): void {
  if (!clientRef) return;
  const serverId = clientRef.serverId || serverSelect.selectedId;
  if (!serverId) return;
  serverSelect.saveToken(serverId, clientRef.profileToken);
  serverSelect.setStats(serverId, { ...clientRef.profile });
}

function loadRecords(): void {
  void serverSelect.loadRecords();
}

function refreshProfile(serverId?: string): void {
  void serverSelect.refreshProfile(serverId);
}

const audio = new AudioManager();
const game = new Game(gameRoot, minimap, {
  onScore: (score) => ui?.setScore(score),
  onRenderStuck: restartScene,
  onRank: (rank, total) => ui?.setRank(rank, total),
  onEat: () => audio.eat(),
  onEatRequest: (foodId) => client?.eat(foodId),
  onStopState: (stopRemaining, cooldownRemaining) => ui?.setStopState(stopRemaining, cooldownRemaining),
  onBonusTimer: (kind, remainingSeconds) => ui?.setBonusTimer(kind, remainingSeconds),
  onMouthSound: (kind) => {
    if (kind === 'appear') audio.mouthAppear();
    else if (kind === 'disappear') audio.mouthDisappear();
    else audio.mouthChew(kind, 0);
  },
  onOpponentDeath: (closeness) => audio.opponentDeath(closeness),
  sendInput: (tick, angleQ, boost) => client?.sendInput(tick, angleQ, boost) ?? false,
  onControlInvert() {
    // The server re-anchors its stored input the same way at both ends of
    // the inversion, so the snake keeps its course until the next input.
    pointerAngle = inputForHeading(pointerAngle, true);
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
  game.setControl(pointerAngle, boost);
  ui?.setBoostActive(!!boosting);
  audio.setBoosting(!!boosting);
}

const joystick = new Joystick(
  document.getElementById('joystick')!,
  document.getElementById('joystick-knob')!,
  (angle) => {
    pointerAngle = angle;
    applyControl();
  },
);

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
  joystick.reset();
  steerLeft = false;
  steerRight = false;
  if (steerFrame !== 0) {
    window.cancelAnimationFrame(steerFrame);
    steerFrame = 0;
  }
}

const KEYBOARD_TURN_RATE = 2.944; // radians per second (two 20% reductions)

// Pickup sounds. Positive: speed, reverse, invisibility, zoom, magnet, cake.
// Negative: slow, poop, anti-zoom, control inversion.
const POSITIVE_ORBS = new Set<number>([OrbType.speed, OrbType.reverse, OrbType.invis, OrbType.zoom, OrbType.magnet, OrbType.cake]);
const NEGATIVE_ORBS = new Set<number>([OrbType.slow, OrbType.poop, OrbType.antiZoom, OrbType.invert]);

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
      sessionStartedAt = performance.now();
      game.reset(welcome);
      ui.setConnecting(false);
      ui.hideMenu();
      connecting = false;
      saveProfile(self);
      audio.startMusic();
      audio.click();
      if (!readStored('leasy.tutorialSeen')) {
        writeStored('leasy.tutorialSeen', '1');
        ui.tip('Eat glowing pellets. Your head hitting another snake is death. Hold LMB / Up to boost. RMB / Down slows you 2x for 1s (6s cooldown). Use Left / Right arrows to steer.');
      }
      applyControl();
    },
    onSnapshot(snapshot) {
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
      if (death.deathCause === DeathCause.Mouth) game.playMouthDeathChew();
      game.markDead();
      ui.setBoostActive(false);
      audio.setBoosting(false);
      audio.death();
      ui.flashDamage();
      const activeServerId = self.serverId || serverSelect.selectedId;
      const before = serverSelect.loadStoredStats(activeServerId);
      serverSelect.setStats(activeServerId, {
        bestScore: death.bestScore,
        games: before.games + 1,
        kills: before.kills,
      });
      refreshProfile(activeServerId);
      ui.setFinalScore(death.score);
      // A mouth death waits long enough to show the full ~1.35s chew before
      // the RESPAWN card covers the arena.
      const deathDelayMs = death.deathCause === DeathCause.Mouth ? 1600 : 720;
      deathUiTimer = window.setTimeout(() => {
        deathUiTimer = null;
        ui.showDeath(death.score, death.bestScore, death.newRecord, death.killerName, death.rank, death.deathCause, death.winChance);
        refreshProfile(activeServerId);
      }, deathDelayMs);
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
      if (pickup.orbType === OrbType.cake) ui?.orbSizeNotice(true, pickup.scoreDelta);
      else if (pickup.orbType === OrbType.poop) ui?.orbSizeNotice(false, pickup.scoreDelta);
      // Bombs already play the explosion sound.
      if (POSITIVE_ORBS.has(pickup.orbType)) audio.positiveBonus();
      else if (NEGATIVE_ORBS.has(pickup.orbType)) audio.negativeBonus();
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
      loadRecords();
      refreshProfile();
    },
    onClose(reason, retryable, serverRestart) {
      if (client !== self) return;
      client = null;
      connecting = false;
      ui?.setBoostActive(false);
      audio.setBoosting(false);
      // Only a live snake is worth resuming; on the death screen show the menu.
      // The count carries over from a session that broke right away, so a
      // server that accepts and drops us does not get an endless loop.
      if (performance.now() - sessionStartedAt >= STABLE_SESSION_MS) reconnectAttempt = 0;
      if (retryable && lastPlay && !game.isDead && scheduleReconnect(serverRestart)) return;
      clearDeathUiTimer();
      game.markDead();
      audio.stopMusic();
      showMenuScreen(reason || 'Connection lost', true);
      loadRecords();
      refreshProfile();
    },
  });
  return self;
}

/** Schedules the next attempt; false when there are none left. */
function scheduleReconnect(serverRestart = false): boolean {
  const delay = reconnectDelay(reconnectAttempt, serverRestart);
  if (delay === null) return false;
  reconnectAttempt++;
  game.markConnectionLost();
  ui.toast(serverRestart ? 'Server is updating, reconnecting…' : 'Connection lost, reconnecting…');
  if (reconnectTimer !== null) window.clearTimeout(reconnectTimer);
  reconnectTimer = window.setTimeout(() => {
    reconnectTimer = null;
    if (!lastPlay || client) return;
    void reconnect({ ...lastPlay });
  }, delay);
  return true;
}

/** Frames keep failing: start the scene over from a fresh session. */
function restartScene(): void {
  if (!client || !ui?.isInGame) return;
  const now = performance.now();
  if (lastSceneRestartAt === 0 || now - lastSceneRestartAt > SCENE_RESTART_MIN_INTERVAL_MS) {
    lastSceneRestartAt = now;
    client.restart();
    return;
  }
  exitToMenu('Something went wrong while drawing the game, please reload the page');
}

async function reconnect(playState: { serverId: string; name: string; skin: number }): Promise<void> {
  if (connecting) return;
  const server = serverSelect.byId(playState.serverId);
  if (!server) {
    showMenuScreen('Server is no longer available', true);
    return;
  }
  connecting = true;
  const next = makeClient();
  client = next;
  try {
    await next.connect(server, playState.name, playState.skin, serverSelect.token(playState.serverId));
    saveProfile(next);
  } catch (error) {
    next.close();
    // The player left for the menu meanwhile, or onError already showed it.
    if (client !== next) return;
    client = null;
    connecting = false;
    const message = error instanceof Error ? error.message : 'Could not connect';
    if (message !== OUTDATED_MESSAGE && scheduleReconnect()) return;
    clearDeathUiTimer();
    game.markDead();
    audio.stopMusic();
    showMenuScreen(message, true);
    loadRecords();
    refreshProfile();
  }
}

async function play(name: string, skin: number): Promise<void> {
  if (connecting) return;
  const server = serverSelect.current();
  enterGameFullscreen();
  lastPlay = { serverId: server.id, name, skin };
  reconnectAttempt = 0;
  clearDeathUiTimer();
  ui.hideDeath();
  audio.ensure();
  audio.startMusic();
  audio.click();
  connecting = true;
  client?.close();
  client = null;
  ui.setConnecting(true);
  const next = makeClient();
  client = next;
  try {
    await next.connect(server, name, skin, serverSelect.token(server.id));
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
  const server = serverSelect.current();
  const name = lastPlay?.name ?? ui.name;
  const skin = ui.selectedSkin;
  // The dead snake still lives on its original connection. If the player
  // picked another server on the respawn screen, open a fresh connection to
  // the selected one instead of respawning on the old map.
  if (!client || client.serverId !== server.id) {
    void play(name, skin);
    return;
  }
  enterGameFullscreen();
  clearDeathUiTimer();
  audio.ensure();
  audio.startMusic();
  audio.click();
  ui.hideDeath();
  game.markRespawning();
  resetInputState();
  applyControl();
  client.respawn(skin);
}

function exitToMenu(message = ''): void {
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
  showMenuScreen(message, message !== '');
  loadRecords();
  refreshProfile();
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
    onExitToMenu: () => exitToMenu(),
    onBoostChange: (active) => {
      touchBoost = active;
      applyControl();
    },
    onSlow: () => requestStop(),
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
    onSelectServer: (serverId) => serverSelect.select(serverId),
    onOpenServers: () => {
      void serverSelect.probePings(true);
    },
  });
  serverSelect = new ServerSelect(ui, () => client !== null);
  ui.setSfxEnabled(audio.sfxEnabled);
  ui.setMusicEnabled(audio.musicEnabled);

  // servers.json and the renderer start together (R19): the menu needs
  // both, and neither waits for the other.
  const directory = ServerSelect.fetchDirectory();
  const rendererReady = game.init();
  // A WebGL failure is handled below; mark it handled while servers.json loads.
  rendererReady.catch(() => {});
  serverSelect.init(await directory);

  try {
    await rendererReady;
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
