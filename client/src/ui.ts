import { SKINS, cssColor, skinIndexAt } from './game/config';
import { DeathCause, type LeaderboardEntry } from './net/protocol';
import type { GameServer } from './servers';

// All in-game HUD values refresh together once every second.
const UI_VALUE_REFRESH_MS = 1000;
// The very first values after entering a game can appear promptly.
const UI_INITIAL_VALUE_WINDOW_MS = 600;
// Must match the overlay-out/card-out CSS animations.
const OVERLAY_FADE_OUT_MS = 420;
const CARD_FADE_OUT_MS = 360;
const NAME_MAX_LENGTH = 16;

function serverPingText(ms: number | null | undefined): string {
  if (ms === undefined) return '- ms';
  if (ms === null) return 'offline';
  return `${Math.round(ms)} ms`;
}

function serverPingBad(ms: number | null | undefined): boolean {
  return ms === null || (typeof ms === 'number' && ms > 150);
}

export interface UIHandlers {
  onPlay(name: string, skin: number): void;
  onRespawn(): void;
  onExitToMenu(): void;
  onBoostChange(active: boolean): void;
  onToggleSfx(): void;
  onToggleMusic(): void;
  onSelectServer(serverId: string): void;
  onOpenServers(): void;
}

export interface ProfileStats {
  bestScore: number;
  games: number;
  kills: number;
}

type BonusTimerKind = 'speed' | 'slow' | 'invis' | 'zoom' | 'antizoom' | 'invert' | 'magnet';

export interface RecordEntry {
  name: string;
  score: number;
  kills: number;
}

function byId<T extends HTMLElement>(id: string): T {
  const element = document.getElementById(id);
  if (!element) throw new Error(`missing element #${id}`);
  return element as T;
}

function storageGet(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function storageSet(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // ignore private mode
  }
}

export class UI {
  private handlers: UIHandlers;
  private menu = byId<HTMLDivElement>('menu');
  private hud = byId<HTMLDivElement>('hud');
  private death = byId<HTMLDivElement>('death');
  private nameInput = byId<HTMLInputElement>('name');
  private nameLimitEl = byId<HTMLDivElement>('name-limit');
  private skinNameEl = byId<HTMLSpanElement>('skin-name');
  private skinsRoot = byId<HTMLDivElement>('skins');
  private deathSkinsRoot = byId<HTMLDivElement>('death-skins');
  private playButton = byId<HTMLButtonElement>('play');
  private respawnButton = byId<HTMLButtonElement>('respawn');
  private deathMenuButton = byId<HTMLButtonElement>('death-menu');
  private menuStatus = byId<HTMLDivElement>('menu-status');
  private menuLogo = byId<HTMLHeadingElement>('menu-logo');
  private serverButton = byId<HTMLButtonElement>('server-button');
  private serverPingEl = byId<HTMLSpanElement>('server-ping');
  private respawnServerButton = byId<HTMLButtonElement>('respawn-server-button');
  private respawnServerPingEl = byId<HTMLSpanElement>('respawn-server-ping');
  private serverPopover = byId<HTMLDivElement>('server-popover');
  private serverList = byId<HTMLDivElement>('server-list');
  private servers: GameServer[] = [];
  private selectedServerId = '';
  private serverPings = new Map<string, number | null>();
  private serverPopoverOpen = false;
  private serverPopoverAnchor: HTMLButtonElement | null = null;
  private scoreEl = byId<HTMLDivElement>('score');
  private rankEl = byId<HTMLDivElement>('rank');
  private orbCountEl = byId<HTMLDivElement>('orb-count');
  private realPlayersEl = byId<HTMLDivElement>('real-players');
  private massEl = byId<HTMLDivElement>('mass');
  private leaderboardEl = byId<HTMLOListElement>('leaderboard');
  private pingEl = byId<HTMLDivElement>('ping');
  private deathScore = byId<HTMLSpanElement>('death-score');
  private deathKicker = byId<HTMLDivElement>('death-kicker');
  private deathReason = byId<HTMLDivElement>('death-reason');
  private deathRank = byId<HTMLDivElement>('death-rank');
  private deathRecord = byId<HTMLDivElement>('death-record');
  private toastsEl = byId<HTMLDivElement>('toasts');
  private damageEl = byId<HTMLDivElement>('damage');
  private boostButton = byId<HTMLButtonElement>('boost-btn');
  private stopIndicator = byId<HTMLDivElement>('stop-indicator');
  private bonusTimersEl = byId<HTMLDivElement>('bonus-timers');
  private bonusTimerRows = new Map<BonusTimerKind, { row: HTMLElement; value: HTMLElement }>();
  private soundButton = byId<HTMLButtonElement>('sound-btn');
  private musicButton = byId<HTMLButtonElement>('music-btn');
  private menuSoundButton = byId<HTMLButtonElement>('menu-sound');
  private menuMusicButton = byId<HTMLButtonElement>('menu-music');
  private bestScoreEl = byId<HTMLElement>('best-score');
  private gamesEl = byId<HTMLElement>('games-count');
  private killsEl = byId<HTMLElement>('kills-count');
  private recordsEl = byId<HTMLOListElement>('records');

  private pendingScore: { score: number; mass: number } | null = null;
  private pendingRank: { rank: number; total: number } | null = null;
  private pendingOrbCount: number | null = null;
  private pendingRealPlayers: number | null = null;
  private pendingLeaderboard: { entries: LeaderboardEntry[]; selfId: number } | null = null;
  private pendingPing: number | null = null;
  private valueTimer: number | null = null;
  private initialValueUntil = 0;

  private ready = false;
  private menuFadeTimer: number | null = null;
  private rankMilestonesReady = false;
  private lastRankValue = 0;
  private top1Announced = false;
  private deathFadeTimer: number | null = null;
  private nameLimitTimer: number | null = null;
  sliderObserver: ResizeObserver | null = null;
  private sliderUpdates: (() => void)[] = [];
  private skin = 0;
  private inGame = false;

  constructor(handlers: UIHandlers) {
    this.handlers = handlers;
    const storedName = storageGet('leasy.name');
    // Old auto-filled defaults are not user input: fall back to the new
    // default nickname (leasy.fun) when the field is left empty.
    if (storedName && storedName !== 'Змея' && storedName !== 'Snake') {
      this.nameInput.value = storedName.slice(0, NAME_MAX_LENGTH);
    }
    const storedSkin = Number(storageGet('leasy.skin') ?? '0');
    this.skin = Number.isFinite(storedSkin) ? skinIndexAt(storedSkin) : 0;

    this.buildSkins(this.skinsRoot);
    this.buildSkins(this.deathSkinsRoot);
    this.setupSkinSliders();

    this.playButton.addEventListener('click', () => this.startGame());
    this.menuLogo.addEventListener('click', () => window.location.reload());
    this.menuLogo.addEventListener('keydown', (event) => {
      if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        window.location.reload();
      }
    });
    this.bindServerButton(this.serverButton);
    this.bindServerButton(this.respawnServerButton);
    document.addEventListener('pointerdown', (event) => {
      if (!this.serverPopoverOpen) return;
      const target = event.target;
      if (
        target instanceof Node &&
        (this.serverPopover.contains(target) ||
          this.serverButton.contains(target) ||
          this.respawnServerButton.contains(target))
      ) {
        return;
      }
      this.setServerPopoverOpen(false);
    });
    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape' && this.serverPopoverOpen) {
        const anchor = this.serverPopoverAnchor ?? this.serverButton;
        this.setServerPopoverOpen(false);
        if (anchor.offsetParent !== null) anchor.focus();
      }
    });
    window.addEventListener('resize', () => {
      if (this.serverPopoverOpen) this.positionServerPopover();
    });
    this.nameInput.addEventListener('keydown', (event) => {
      if (event.key === 'Enter') {
        this.startGame();
        return;
      }
      if (event.ctrlKey || event.metaKey || event.altKey || event.key.length !== 1) return;
      if (this.wouldExceedNameLimit(event.key.length)) {
        event.preventDefault();
        this.showNameLimit();
      }
    });
    this.nameInput.addEventListener('beforeinput', (event) => {
      const data = event.data ?? '';
      if (!data) return;
      if (this.wouldExceedNameLimit(data.length)) {
        event.preventDefault();
        this.showNameLimit();
      }
    });
    this.nameInput.addEventListener('paste', (event) => {
      const text = event.clipboardData?.getData('text') ?? '';
      if (!text) return;
      const start = this.nameInput.selectionStart ?? this.nameInput.value.length;
      const end = this.nameInput.selectionEnd ?? start;
      const room = Math.max(0, NAME_MAX_LENGTH - (this.nameInput.value.length - (end - start)));
      if (text.length > room) {
        event.preventDefault();
        this.nameInput.setRangeText(text.slice(0, room), start, end, 'end');
        this.showNameLimit();
      }
    });
    this.nameInput.addEventListener('input', () => {
      if (this.nameInput.value.length > NAME_MAX_LENGTH) {
        this.nameInput.value = this.nameInput.value.slice(0, NAME_MAX_LENGTH);
        this.showNameLimit();
      }
    });
    this.respawnButton.addEventListener('click', () => {
      this.handlers.onRespawn();
    });
    this.deathMenuButton.addEventListener('click', () => {
      this.handlers.onExitToMenu();
    });
    this.soundButton.addEventListener('click', () => this.handlers.onToggleSfx());
    this.menuSoundButton.addEventListener('click', () => this.handlers.onToggleSfx());
    this.musicButton.addEventListener('click', () => this.handlers.onToggleMusic());
    this.menuMusicButton.addEventListener('click', () => this.handlers.onToggleMusic());
    this.boostButton.addEventListener('pointerdown', (event) => {
      event.preventDefault();
      this.handlers.onBoostChange(true);
    });
    const release = () => {
      this.handlers.onBoostChange(false);
    };
    this.boostButton.addEventListener('pointerup', release);
    this.boostButton.addEventListener('pointercancel', release);
    this.boostButton.addEventListener('pointerleave', release);

    for (const row of this.bonusTimersEl.querySelectorAll<HTMLElement>('.bonus-timer[data-bonus]')) {
      const kind = row.dataset.bonus;
      const value = row.querySelector<HTMLElement>('b');
      if (!value) continue;
      if (kind === 'speed' || kind === 'slow' || kind === 'invis' || kind === 'zoom' || kind === 'antizoom' || kind === 'invert' || kind === 'magnet') {
        this.bonusTimerRows.set(kind, { row, value });
      }
    }

    this.updateSkinSelection();
    this.revealSelectedSkin(this.skinsRoot);
    this.refreshSliders();
  }

  private wouldExceedNameLimit(addedLength: number): boolean {
    const start = this.nameInput.selectionStart ?? this.nameInput.value.length;
    const end = this.nameInput.selectionEnd ?? start;
    return this.nameInput.value.length - (end - start) + addedLength > NAME_MAX_LENGTH;
  }

  private showNameLimit(): void {
    this.nameLimitEl.textContent = `Max ${NAME_MAX_LENGTH} characters`;
    this.nameLimitEl.classList.add('show');
    if (this.nameLimitTimer !== null) window.clearTimeout(this.nameLimitTimer);
    this.nameLimitTimer = window.setTimeout(() => {
      this.nameLimitTimer = null;
      this.nameLimitEl.classList.remove('show');
    }, 2400);
  }

  get name(): string {
    const value = this.nameInput.value.trim();
    return value || 'leasy.fun';
  }

  get selectedSkin(): number {
    return this.skin;
  }

  get isInGame(): boolean {
    return this.inGame;
  }

  private startGame(): void {
    if (!this.ready || this.playButton.disabled) return;
    const name = this.name;
    storageSet('leasy.name', name);
    storageSet('leasy.skin', String(this.skin));
    this.handlers.onPlay(name, this.skin);
  }

  private buildSkins(container: HTMLElement): void {
    SKINS.forEach((skinDef, index) => {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'skin';
      button.style.setProperty('--skin', cssColor(skinDef.color));
      if (skinDef.accent !== undefined) {
        button.classList.add('striped');
        button.style.setProperty('--skin2', cssColor(skinDef.accent));
      }
      button.title = skinDef.name;
      button.setAttribute('role', 'radio');
      button.setAttribute('aria-label', skinDef.name);
      button.dataset.skin = String(index);
      button.addEventListener('click', () => {
        this.skin = index;
        this.updateSkinSelection();
        storageSet('leasy.skin', String(index));
      });
      container.appendChild(button);
    });
  }

  private setupSkinSliders(): void {
    for (const slider of document.querySelectorAll<HTMLElement>('.skin-slider')) {
      const track = slider.querySelector<HTMLElement>('.skins');
      if (!track) continue;
      const prev = slider.querySelector<HTMLButtonElement>('.skin-arrow[data-skin-dir="-1"]');
      const next = slider.querySelector<HTMLButtonElement>('.skin-arrow[data-skin-dir="1"]');
      const updateArrows = () => {
        if (!prev || !next) return;
        const maxScroll = Math.max(0, track.scrollWidth - track.clientWidth);
        prev.disabled = track.scrollLeft <= 1;
        next.disabled = track.scrollLeft >= maxScroll - 1;
      };
      for (const arrow of [prev, next]) {
        if (!arrow) continue;
        arrow.addEventListener('click', () => {
          const dir = Number(arrow.dataset.skinDir) || 1;
          const amount = Math.max(128, track.clientWidth * 0.72);
          track.scrollBy({ left: dir * amount, behavior: 'smooth' });
        });
      }
      track.addEventListener('scroll', updateArrows, { passive: true });
      track.addEventListener(
        'wheel',
        (event) => {
          if (Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
          track.scrollLeft += event.deltaY;
          event.preventDefault();
        },
        { passive: false },
      );
      this.sliderUpdates.push(updateArrows);
    }
    // The menu can be display:none while the preloader is active (initial
    // visit), so observe real layout changes and refresh arrows/centering as
    // soon as the slider gets measurable dimensions.
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(() => this.refreshSliders());
      this.sliderObserver = observer;
      for (const slider of document.querySelectorAll<HTMLElement>('.skin-slider')) {
        observer.observe(slider);
      }
      for (const track of document.querySelectorAll<HTMLElement>('.skins')) {
        observer.observe(track);
      }
    }
    window.addEventListener('resize', () => this.refreshSliders());
    this.refreshSliders();
    requestAnimationFrame(() => this.refreshSliders());
  }

  refreshSliders(): void {
    if (this.skinsRoot.clientWidth > 0) this.revealSelectedSkin(this.skinsRoot);
    if (this.deathSkinsRoot.clientWidth > 0) this.revealSelectedSkin(this.deathSkinsRoot);
    for (const update of this.sliderUpdates) update();
  }

  private updateSkinSelection(): void {
    this.skinNameEl.textContent = SKINS[this.skin]?.name ?? '';
    for (const button of document.querySelectorAll<HTMLButtonElement>('.skin')) {
      const selected = Number(button.dataset.skin) === this.skin;
      button.classList.toggle('selected', selected);
      button.setAttribute('aria-checked', selected ? 'true' : 'false');
    }
  }

  private revealSelectedSkin(container: HTMLElement): void {
    const selected = container.querySelector<HTMLButtonElement>('.skin.selected');
    if (!selected || container.clientWidth <= 0) return;
    const target = selected.offsetLeft - (container.clientWidth - selected.offsetWidth) / 2;
    container.scrollLeft = Math.max(0, target);
  }

  setReady(ready: boolean): void {
    this.ready = ready;
    this.playButton.disabled = !ready;
    if (ready) {
      this.menuStatus.textContent = '';
      this.menuStatus.classList.remove('error');
    }
    requestAnimationFrame(() => this.refreshSliders());
  }

  setConnecting(connecting: boolean): void {
    this.playButton.disabled = connecting || !this.ready;
    this.playButton.textContent = connecting ? 'CONNECTING…' : 'PLAY';
    if (connecting) {
      this.menuStatus.textContent = 'Searching for a free arena…';
      this.menuStatus.classList.remove('error');
    }
  }

  private cancelMenuFade(): void {
    if (this.menuFadeTimer !== null) {
      window.clearTimeout(this.menuFadeTimer);
      this.menuFadeTimer = null;
    }
    this.menu.classList.remove('closing');
  }

  private cancelDeathFade(): void {
    if (this.deathFadeTimer !== null) {
      window.clearTimeout(this.deathFadeTimer);
      this.deathFadeTimer = null;
    }
    this.death.classList.remove('closing');
  }

  showMenu(message = '', isError = false): void {
    this.inGame = false;
    this.setServerPopoverOpen(false);
    this.resetRankMilestones();
    this.stopValueUpdates();
    this.cancelMenuFade();
    this.cancelDeathFade();
    this.menu.classList.remove('hidden');
    this.hud.classList.add('hidden');
    this.death.classList.add('hidden');
    this.playButton.textContent = 'PLAY';
    this.playButton.disabled = !this.ready;
    this.menuStatus.textContent = message;
    this.menuStatus.classList.toggle('error', isError);
    this.revealSelectedSkin(this.skinsRoot);
    this.refreshSliders();
  }

  hideMenu(): void {
    this.inGame = true;
    this.setServerPopoverOpen(false);
    this.resetRankMilestones();
    // Starting the game with Enter leaves focus in the (still fading) name
    // input; blur it so arrow/boost/emote keys work immediately.
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    this.cancelDeathFade();
    this.death.classList.add('hidden');
    this.hud.classList.remove('hidden');
    this.stopValueUpdates();
    this.initialValueUntil = performance.now() + UI_INITIAL_VALUE_WINDOW_MS;
    this.valueTimer = window.setInterval(() => this.flushValueUpdates(), UI_VALUE_REFRESH_MS);
    this.cancelMenuFade();
    if (this.menu.classList.contains('hidden')) {
      this.menu.classList.add('hidden');
      return;
    }
    // Fade the overlay away while the game scene fades in underneath.
    void this.menu.offsetWidth;
    this.menu.classList.add('closing');
    this.menuFadeTimer = window.setTimeout(() => {
      this.menuFadeTimer = null;
      this.menu.classList.add('hidden');
      this.menu.classList.remove('closing');
    }, OVERLAY_FADE_OUT_MS);
  }

  setScore(score: number, mass: number): void {
    this.pendingScore = { score, mass };
    this.queueValueUpdate();
  }

  setRank(rank: number, total: number): void {
    this.pendingRank = { rank, total };
    this.checkRankMilestones(rank, total);
    this.queueValueUpdate();
  }

  private resetRankMilestones(): void {
    this.rankMilestonesReady = false;
    this.lastRankValue = 0;
    this.top1Announced = false;
  }

  private checkRankMilestones(rank: number, total: number): void {
    if (!this.inGame || rank < 1 || total < 1) {
      if (!this.inGame) this.resetRankMilestones();
      return;
    }
    if (!this.rankMilestonesReady) {
      // First rank of a life is the baseline: spawning into the top 10 in a
      // tiny arena should not fire a milestone toast.
      this.rankMilestonesReady = true;
      this.lastRankValue = rank;
      this.top1Announced = rank === 1;
      return;
    }
    const prev = this.lastRankValue;
    this.lastRankValue = rank;
    if (prev > 10 && rank <= 10) {
      this.showToast(`Top 10! You are #${rank}`, 'rank', 5000);
    }
    if (prev > 3 && rank <= 3) {
      this.showToast(`Top 3! You are #${rank}`, 'rank', 5000);
    }
    if (prev > 1 && rank === 1 && !this.top1Announced) {
      this.top1Announced = true;
      this.showToast('You are #1!', 'top1', 5000);
    }
  }

  setOrbCount(count: number): void {
    this.pendingOrbCount = Math.max(0, Math.floor(count));
    this.queueValueUpdate();
  }

  setRealPlayers(count: number): void {
    this.pendingRealPlayers = Math.max(0, Math.floor(count));
    this.queueValueUpdate();
  }

  private queueValueUpdate(): void {
    if (!this.inGame || performance.now() < this.initialValueUntil) {
      this.flushValueUpdates();
    }
  }

  private flushValueUpdates(): void {
    if (this.pendingScore) {
      const { score, mass } = this.pendingScore;
      this.pendingScore = null;
      this.scoreEl.textContent = score.toLocaleString('en-US');
      this.massEl.textContent = `mass ${Math.round(mass)}`;
    }
    if (this.pendingRank) {
      const { rank, total } = this.pendingRank;
      this.pendingRank = null;
      this.rankEl.textContent = rank >= 1 && total >= 1 ? `#${rank} / ${total}` : '#- / -';
    }
    if (this.pendingOrbCount !== null) {
      this.orbCountEl.textContent = `BONUSES ${this.pendingOrbCount}`;
      this.pendingOrbCount = null;
    }
    if (this.pendingRealPlayers !== null) {
      this.realPlayersEl.textContent = String(this.pendingRealPlayers);
      this.pendingRealPlayers = null;
    }
    if (this.pendingLeaderboard) {
      const { entries, selfId } = this.pendingLeaderboard;
      this.pendingLeaderboard = null;
      this.applyLeaderboard(entries, selfId);
    }
    if (this.pendingPing !== null) {
      const ms = this.pendingPing;
      this.pendingPing = null;
      this.pingEl.textContent = `${Math.round(ms)} ms`;
      this.pingEl.classList.toggle('bad', ms > 150);
    }
  }

  private stopValueUpdates(): void {
    if (this.valueTimer !== null) {
      window.clearInterval(this.valueTimer);
      this.valueTimer = null;
    }
    this.pendingScore = null;
    this.pendingRank = null;
    this.pendingOrbCount = null;
    this.pendingRealPlayers = null;
    this.pendingLeaderboard = null;
    this.pendingPing = null;
    this.initialValueUntil = 0;
  }

  setFinalScore(score: number): void {
    this.scoreEl.textContent = score.toLocaleString('en-US');
    this.massEl.textContent = 'final score';
  }

  setProfileStats(stats: ProfileStats): void {
    this.bestScoreEl.textContent = stats.bestScore.toLocaleString('en-US');
    this.gamesEl.textContent = stats.games.toLocaleString('en-US');
    this.killsEl.textContent = stats.kills.toLocaleString('en-US');
  }

  setServers(servers: GameServer[], selectedId: string): void {
    this.servers = servers;
    this.selectedServerId = selectedId;
    this.renderServerList();
    this.updateServerButtons();
  }

  setSelectedServer(serverId: string): void {
    if (!this.servers.some((server) => server.id === serverId)) return;
    this.selectedServerId = serverId;
    for (const row of this.serverList.querySelectorAll<HTMLButtonElement>('.server-option')) {
      const selected = row.dataset.serverId === serverId;
      row.classList.toggle('selected', selected);
      row.setAttribute('aria-checked', String(selected));
    }
    this.updateServerButtons();
  }

  setServerPing(serverId: string, ms: number | null): void {
    const previous = this.serverPings.get(serverId);
    this.serverPings.set(serverId, ms);
    if ((previous === null) !== (ms === null)) {
      this.renderServerList();
    } else {
      for (const row of this.serverList.querySelectorAll<HTMLButtonElement>('.server-option')) {
        if (row.dataset.serverId !== serverId) continue;
        const ping = row.querySelector<HTMLElement>('.server-option-ping');
        if (ping) this.applyPing(ping, ms);
      }
    }
    if (serverId === this.selectedServerId) this.updateServerButtons();
  }

  private bindServerButton(button: HTMLButtonElement): void {
    button.addEventListener('click', (event) => {
      event.stopPropagation();
      if (this.serverPopoverOpen && this.serverPopoverAnchor === button) {
        this.setServerPopoverOpen(false);
        return;
      }
      this.setServerPopoverOpen(true, button);
      this.handlers.onOpenServers();
    });
  }

  private renderServerList(): void {
    const fragment = document.createDocumentFragment();
    let shown = 0;
    for (const server of this.servers) {
      const pingValue = this.serverPings.get(server.id);
      // Offline servers are hidden from the selector completely.
      if (pingValue === null) continue;
      shown++;
      const selected = server.id === this.selectedServerId;
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'server-option';
      row.dataset.serverId = server.id;
      row.setAttribute('role', 'radio');
      row.setAttribute('aria-checked', String(selected));
      if (selected) row.classList.add('selected');

      const main = document.createElement('span');
      main.className = 'server-option-main';
      const name = document.createElement('span');
      name.className = 'server-option-name';
      name.textContent = server.name;
      main.appendChild(name);
      if (server.description) {
        const description = document.createElement('span');
        description.className = 'server-option-desc';
        description.textContent = server.description;
        main.appendChild(description);
      }

      const ping = document.createElement('span');
      ping.className = 'server-option-ping';
      this.applyPing(ping, pingValue);

      const check = document.createElement('span');
      check.className = 'server-option-check';
      check.setAttribute('aria-hidden', 'true');
      check.textContent = '✓';

      row.append(main, ping, check);
      row.addEventListener('click', () => {
        this.setServerPopoverOpen(false);
        this.handlers.onSelectServer(server.id);
      });
      fragment.appendChild(row);
    }
    if (shown === 0) {
      const empty = document.createElement('div');
      empty.className = 'server-empty';
      empty.textContent = 'No servers online';
      fragment.appendChild(empty);
    }
    this.serverList.replaceChildren(fragment);
  }

  private applyPing(element: HTMLElement, ms: number | null | undefined): void {
    element.textContent = serverPingText(ms);
    element.classList.toggle('bad', serverPingBad(ms));
    element.classList.toggle('offline', ms === null);
  }

  private updateServerButtons(): void {
    const value = this.serverPings.get(this.selectedServerId);
    const label = serverPingText(value);
    const bad = serverPingBad(value);
    const offline = value === null;
    const server = this.servers.find((candidate) => candidate.id === this.selectedServerId);
    const aria = server ? `Select server. ${server.name}, ${label}` : 'Select server';
    const title = server ? `${server.name} · ${label}` : 'Select server';
    for (const [button, pingEl] of [
      [this.serverButton, this.serverPingEl],
      [this.respawnServerButton, this.respawnServerPingEl],
    ] as const) {
      pingEl.textContent = label;
      button.classList.toggle('bad', bad);
      button.classList.toggle('offline', offline);
      button.setAttribute('aria-label', aria);
      button.title = title;
    }
  }

  private setServerPopoverOpen(open: boolean, anchor?: HTMLButtonElement): void {
    if (open) {
      const nextAnchor = anchor ?? this.serverPopoverAnchor ?? this.serverButton;
      if (this.serverPopoverOpen && this.serverPopoverAnchor === nextAnchor) return;
      this.serverPopoverOpen = true;
      this.serverPopoverAnchor = nextAnchor;
      for (const button of [this.serverButton, this.respawnServerButton]) {
        button.setAttribute('aria-expanded', String(button === nextAnchor));
      }
      this.serverPopover.classList.remove('hidden');
      this.positionServerPopover();
      return;
    }
    this.serverPopoverOpen = false;
    this.serverPopoverAnchor = null;
    for (const button of [this.serverButton, this.respawnServerButton]) {
      button.setAttribute('aria-expanded', 'false');
    }
    this.serverPopover.classList.add('hidden');
  }

  private positionServerPopover(): void {
    const anchor = this.serverPopoverAnchor ?? this.serverButton;
    const rect = anchor.getBoundingClientRect();
    const popover = this.serverPopover;
    const margin = 12;
    const height = popover.offsetHeight;
    let top = rect.bottom + 10;
    if (top + height > window.innerHeight - margin) {
      const above = rect.top - height - 10;
      top = above >= margin ? above : Math.max(margin, window.innerHeight - height - margin);
    }
    popover.style.top = `${Math.round(top)}px`;
  }

  setRecords(records: RecordEntry[]): void {
    const fragment = document.createDocumentFragment();
    // Two columns filled top-to-bottom: the first column holds ranks 1..N,
    // the second column continues with the next ranks.
    const rows = Math.max(1, Math.ceil(records.length / 2));
    this.recordsEl.style.gridTemplateRows = `repeat(${rows}, auto)`;
    if (records.length === 0) {
      const empty = document.createElement('li');
      empty.className = 'empty';
      empty.textContent = 'No records today';
      fragment.appendChild(empty);
    }
    records.forEach((entry, index) => {
      const li = document.createElement('li');
      const rank = document.createElement('span');
      rank.className = 'rank';
      rank.textContent = String(index + 1);
      const name = document.createElement('span');
      name.className = 'rec-name';
      name.textContent = entry.name;
      const score = document.createElement('span');
      score.className = 'rec-score';
      score.textContent = entry.score.toLocaleString('en-US');
      li.append(rank, name, score);
      fragment.appendChild(li);
    });
    this.recordsEl.replaceChildren(fragment);
  }

  setLeaderboard(entries: LeaderboardEntry[], selfId: number): void {
    this.pendingLeaderboard = { entries, selfId };
    this.queueValueUpdate();
  }

  private applyLeaderboard(entries: LeaderboardEntry[], selfId: number): void {
    const fragment = document.createDocumentFragment();
    if (entries.length === 0) {
      const empty = document.createElement('li');
      empty.className = 'empty';
      empty.textContent = 'Nobody here yet';
      fragment.appendChild(empty);
    }
    entries.forEach((entry, index) => {
      const li = document.createElement('li');
      if (index === 0) li.classList.add('top1');
      if (entry.id === selfId) li.classList.add('self');
      const rank = document.createElement('span');
      rank.className = 'rank';
      rank.textContent = String(index + 1);
      const name = document.createElement('span');
      name.className = 'lb-name';
      name.textContent = entry.name;
      const score = document.createElement('span');
      score.className = 'lb-score';
      score.textContent = entry.score.toLocaleString('en-US');
      li.append(rank, name, score);
      fragment.appendChild(li);
    });
    this.leaderboardEl.replaceChildren(fragment);
  }

  flashDamage(): void {
    this.damageEl.classList.remove('active');
    // Force the animation to restart even if two hits arrive close together.
    void this.damageEl.offsetWidth;
    this.damageEl.classList.add('active');
  }

  setPing(ms: number): void {
    this.pendingPing = ms;
    this.queueValueUpdate();
  }

  /** Boost/slow controls update immediately, never via the 1s HUD batch. */
  setBoostActive(active: boolean): void {
    this.boostButton.classList.toggle('active', active);
  }

  /** Timed bonuses update immediately, never via the 1s HUD batch. */
  setBonusTimer(kind: BonusTimerKind, remainingSeconds: number): void {
    const entry = this.bonusTimerRows.get(kind);
    if (!entry) return;
    const visible = remainingSeconds > 0.05;
    entry.row.classList.toggle('hidden', !visible);
    if (visible) {
      const text = `${Math.max(0, remainingSeconds).toFixed(1)}s`;
      if (entry.value.textContent !== text) entry.value.textContent = text;
    }
    let anyVisible = false;
    for (const item of this.bonusTimerRows.values()) {
      if (!item.row.classList.contains('hidden')) {
        anyVisible = true;
        break;
      }
    }
    this.bonusTimersEl.classList.toggle('hidden', !anyVisible);
  }

  setStopState(stopRemaining: number, cooldownRemaining: number): void {
    let state: 'ready' | 'active' | 'cooldown' = 'ready';
    if (stopRemaining > 0.05) state = 'active';
    else if (cooldownRemaining > 0.05) state = 'cooldown';
    const remaining = Math.max(0, cooldownRemaining);
    this.stopIndicator.textContent = state === 'ready' ? 'SLOW' : `cool ${remaining.toFixed(1)}s`;
    this.stopIndicator.classList.remove('ready', 'active', 'cooldown');
    this.stopIndicator.classList.add(state);
  }

  setSfxEnabled(enabled: boolean): void {
    this.soundButton.classList.toggle('off', !enabled);
    this.soundButton.setAttribute('aria-pressed', String(enabled));
    this.soundButton.setAttribute('aria-label', enabled ? 'Mute sound effects' : 'Unmute sound effects');
    this.menuSoundButton.textContent = enabled ? 'SFX: ON' : 'SFX: OFF';
  }

  setMusicEnabled(enabled: boolean): void {
    this.musicButton.classList.toggle('off', !enabled);
    this.musicButton.setAttribute('aria-pressed', String(enabled));
    this.musicButton.setAttribute('aria-label', enabled ? 'Mute music' : 'Unmute music');
    this.menuMusicButton.textContent = enabled ? 'MUSIC: ON' : 'MUSIC: OFF';
  }

  showDeath(
    score: number,
    bestScore: number,
    newRecord: boolean,
    killerName: string,
    rank: number,
    deathCause = 0,
  ): void {
    this.deathScore.textContent = score.toLocaleString('en-US');
    const headOn = deathCause === 1 || deathCause === 2;
    const deathKicker =
      deathCause === DeathCause.Mouth
        ? 'Eaten by a mouth'
        : killerName === 'Boom-shakalaka!'
          ? 'Blown up by a bomb'
          : killerName
            ? headOn
              ? `You crashed head-on into ${killerName}`
              : `You crashed into ${killerName}`
            : 'You crashed into the zone';
    this.deathKicker.textContent = deathKicker;
    if (headOn) {
      this.deathReason.textContent =
        deathCause === 1
          ? 'You lost because your mass was smaller.'
          : 'Equal mass: the left snake wins.';
      this.deathReason.classList.remove('hidden');
    } else {
      this.deathReason.textContent = '';
      this.deathReason.classList.add('hidden');
    }
    this.deathRecord.textContent = newRecord
      ? 'NEW RECORD!'
      : `Best: ${bestScore.toLocaleString('en-US')}`;
    this.deathRecord.classList.toggle('new', newRecord);
    if (rank >= 1 && rank <= 10) {
      this.deathRank.textContent = `You reached #${rank} on the leaderboard`;
      this.deathRank.classList.remove('hidden');
    } else {
      this.deathRank.classList.add('hidden');
    }
    this.cancelDeathFade();
    this.death.classList.remove('hidden');
    this.revealSelectedSkin(this.deathSkinsRoot);
    this.refreshSliders();
  }

  hideDeath(): void {
    this.setServerPopoverOpen(false);
    this.cancelDeathFade();
    this.resetRankMilestones();
    if (this.death.classList.contains('hidden')) return;
    void this.death.offsetWidth;
    this.death.classList.add('closing');
    this.deathFadeTimer = window.setTimeout(() => {
      this.deathFadeTimer = null;
      this.death.classList.add('hidden');
      this.death.classList.remove('closing');
    }, CARD_FADE_OUT_MS);
  }

  toast(message: string): void {
    this.showToast(message, '', 3200);
  }

  tip(message: string): void {
    this.showToast(message, 'info', 4500);
  }

  killNotice(victimName: string): void {
    this.showToast(`Killed ${victimName}`, 'kill', 5000);
  }

  orbSizeNotice(isCake: boolean, delta: number): void {
    const label = isCake ? 'Cake' : 'Poop';
    const amount = Math.abs(Math.trunc(delta)).toLocaleString('en-US');
    const message =
      delta === 0
        ? `${label}: no change`
        : `${label}: ${delta > 0 ? '+' : '-'}${amount}`;
    this.showToast(message, isCake ? 'info' : '', 4000);
  }

  private showToast(
    message: string,
    kind: '' | 'info' | 'kill' | 'rank' | 'top1',
    duration: number,
  ): void {
    // Kill and rank notices stack so events stay visible together. Generic
    // messages replace the previous non-stacked toast.
    const stacked = kind === 'kill' || kind === 'rank' || kind === 'top1';
    if (!stacked) {
      for (const el of Array.from(this.toastsEl.children)) {
        if (!el.classList.contains('kill') && !el.classList.contains('rank') && !el.classList.contains('top1')) {
          el.remove();
        }
      }
    }
    const el = document.createElement('div');
    el.className = 'toast';
    if (kind === 'info') el.classList.add('info');
    if (kind === 'kill') el.classList.add('kill');
    if (kind === 'rank') el.classList.add('rank');
    if (kind === 'top1') el.classList.add('top1');
    el.textContent = message;
    this.toastsEl.appendChild(el);
    while (this.toastsEl.children.length > 5) {
      this.toastsEl.firstElementChild?.remove();
    }
    window.setTimeout(() => {
      el.remove();
    }, duration);
  }
}
