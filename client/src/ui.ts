import { SKINS, cssColor, skinIndexAt } from './game/config';
import { DeathCause, type LeaderboardEntry } from './net/protocol';
import { RankMilestones } from './rank-milestones';
import { ServerPopover } from './server-popover';
import type { GameServer } from './servers';
import { Toasts, type ToastKind } from './toasts';

// In-game HUD values are batched at 10 Hz, matching the snapshot rate, so
// score/length changes appear promptly without extra network traffic.
const UI_VALUE_REFRESH_MS = 100;
// The very first values after entering a game can appear promptly.
const UI_INITIAL_VALUE_WINDOW_MS = 600;
// Must match the overlay-out/card-out CSS animations.
const OVERLAY_FADE_OUT_MS = 420;
const CARD_FADE_OUT_MS = 360;
const NAME_MAX_LENGTH = 16;

export interface UIHandlers {
  onPlay(name: string, skin: number): void;
  onRespawn(): void;
  onExitToMenu(): void;
  onBoostChange(active: boolean): void;
  onSlow(): void;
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
  private serverPopover: ServerPopover;
  private rankMilestones = new RankMilestones();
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
  private scoreEl = byId<HTMLDivElement>('score');
  private rankEl = byId<HTMLDivElement>('rank');
  private realPlayersEl = byId<HTMLDivElement>('real-players');
  private leaderboardEl = byId<HTMLOListElement>('leaderboard');
  private pingEl = byId<HTMLDivElement>('ping');
  private deathScore = byId<HTMLSpanElement>('death-score');
  private deathKicker = byId<HTMLDivElement>('death-kicker');
  private deathReason = byId<HTMLDivElement>('death-reason');
  private deathRank = byId<HTMLDivElement>('death-rank');
  private deathRecord = byId<HTMLDivElement>('death-record');
  private toasts = new Toasts(byId<HTMLDivElement>('toasts'));
  private damageEl = byId<HTMLDivElement>('damage');
  private boostButton = byId<HTMLButtonElement>('boost-btn');
  private stopIndicator = byId<HTMLButtonElement>('stop-indicator');
  private bonusTimersEl = byId<HTMLDivElement>('bonus-timers');
  private bonusTimerRows = new Map<BonusTimerKind, { row: HTMLElement; value: HTMLElement }>();
  private soundButton = byId<HTMLButtonElement>('sound-btn');
  private musicButton = byId<HTMLButtonElement>('music-btn');
  private menuSoundButton = byId<HTMLButtonElement>('menu-sound');
  private menuMusicButton = byId<HTMLButtonElement>('menu-music');
  private menuSupportButton = byId<HTMLButtonElement>('menu-support');
  private supportPopover = byId<HTMLDivElement>('support-popover');
  private supportCloseButton = byId<HTMLButtonElement>('support-close');
  private bestScoreEl = byId<HTMLElement>('best-score');
  private gamesEl = byId<HTMLElement>('games-count');
  private killsEl = byId<HTMLElement>('kills-count');
  private recordsEl = byId<HTMLOListElement>('records');

  private pendingScore: number | null = null;
  private pendingRank: { rank: number; total: number } | null = null;
  private pendingRealPlayers: number | null = null;
  private pendingLeaderboard: { entries: LeaderboardEntry[]; selfId: number } | null = null;
  private pendingPing: number | null = null;
  private valueTimer: number | null = null;
  private initialValueUntil = 0;

  private ready = false;
  private menuFadeTimer: number | null = null;
  private deathFadeTimer: number | null = null;
  private nameLimitTimer: number | null = null;
  sliderObserver: ResizeObserver | null = null;
  private sliderUpdates: (() => void)[] = [];
  private skin = 0;
  private inGame = false;

  constructor(handlers: UIHandlers) {
    this.handlers = handlers;
    this.serverPopover = new ServerPopover({
      onSelect: (serverId) => handlers.onSelectServer(serverId),
      onOpen: () => {
        this.setSupportOpen(false);
        handlers.onOpenServers();
      },
    });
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
    this.stopIndicator.addEventListener('click', () => this.handlers.onSlow());
    this.soundButton.addEventListener('click', () => this.handlers.onToggleSfx());
    this.menuSoundButton.addEventListener('click', () => this.handlers.onToggleSfx());
    this.musicButton.addEventListener('click', () => this.handlers.onToggleMusic());
    this.menuMusicButton.addEventListener('click', () => this.handlers.onToggleMusic());
    this.menuSupportButton.addEventListener('click', (event) => {
      event.stopPropagation();
      this.setSupportOpen(this.supportPopover.classList.contains('hidden'));
    });
    this.supportCloseButton.addEventListener('click', () => this.setSupportOpen(false));
    this.supportPopover.addEventListener('pointerdown', (event) => event.stopPropagation());
    document.addEventListener('pointerdown', (event) => {
      if (this.supportPopover.classList.contains('hidden')) return;
      const target = event.target;
      if (target instanceof Node && (this.supportPopover.contains(target) || this.menuSupportButton.contains(target))) return;
      this.setSupportOpen(false);
    });
    document.addEventListener('keydown', (event) => {
      if (event.key !== 'Escape' || this.supportPopover.classList.contains('hidden')) return;
      this.setSupportOpen(false);
    });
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
    this.serverPopover.close();
    this.setSupportOpen(false);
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
    this.serverPopover.close();
    this.setSupportOpen(false);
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

  setScore(score: number): void {
    this.pendingScore = score;
    this.queueValueUpdate();
  }

  setRank(rank: number, total: number): void {
    this.pendingRank = { rank, total };
    this.checkRankMilestones(rank, total);
    this.queueValueUpdate();
  }

  private resetRankMilestones(): void {
    this.rankMilestones.reset();
  }

  private checkRankMilestones(rank: number, total: number): void {
    for (const notice of this.rankMilestones.update(rank, total, this.inGame)) {
      this.showToast(notice.message, notice.kind, 5000);
    }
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
    if (this.pendingScore !== null) {
      this.scoreEl.textContent = this.pendingScore.toLocaleString('en-US');
      this.pendingScore = null;
    }
    if (this.pendingRank) {
      const { rank, total } = this.pendingRank;
      this.pendingRank = null;
      this.rankEl.textContent = rank >= 1 && total >= 1 ? `#${rank} / ${total}` : '#- / -';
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
    this.pendingRealPlayers = null;
    this.pendingLeaderboard = null;
    this.pendingPing = null;
    this.initialValueUntil = 0;
  }

  setFinalScore(score: number): void {
    this.scoreEl.textContent = score.toLocaleString('en-US');
  }

  setProfileStats(stats: ProfileStats): void {
    this.bestScoreEl.textContent = stats.bestScore.toLocaleString('en-US');
    this.gamesEl.textContent = stats.games.toLocaleString('en-US');
    this.killsEl.textContent = stats.kills.toLocaleString('en-US');
  }

  setServers(servers: GameServer[], selectedId: string): void {
    this.serverPopover.setServers(servers, selectedId);
  }

  setSelectedServer(serverId: string): void {
    this.serverPopover.setSelected(serverId);
  }

  setServerPing(serverId: string, ms: number | null): void {
    this.serverPopover.setPing(serverId, ms);
  }

  private setSupportOpen(open: boolean): void {
    this.supportPopover.classList.toggle('hidden', !open);
    this.menuSupportButton.setAttribute('aria-expanded', String(open));
    if (open) {
      this.supportCloseButton.focus();
    } else if (this.supportPopover.contains(document.activeElement)) {
      this.menuSupportButton.focus();
    }
  }

  /** The server selector is open: its pings are polled faster. */
  get isServerPopoverOpen(): boolean {
    return this.serverPopover.isOpen;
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
    deathCause: number = DeathCause.None,
    winChance = 0,
  ): void {
    this.deathScore.textContent = score.toLocaleString('en-US');
    const headOn =
      deathCause === DeathCause.HeadOnSmaller ||
      deathCause === DeathCause.HeadOnEqual ||
      deathCause === DeathCause.HeadOnLarger;
    const deathKicker =
      deathCause === DeathCause.Mouth
        ? 'Eaten by a mouth'
        : killerName === 'Boom-shakalaka!'
          ? 'Blown up by a bomb'
          : killerName
            ? headOn
              ? `Hit head to head with ${killerName}`
              : `You crashed into ${killerName}`
            : 'You crashed into the zone';
    this.deathKicker.textContent = deathKicker;
    if (headOn) {
      const chance = winChance > 0 ? Math.min(100, Math.round(winChance)) : 50;
      this.deathReason.textContent = `You had a ${chance}% chance to win — you got unlucky.`;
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
    this.serverPopover.close();
    this.setSupportOpen(false);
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

  private showToast(message: string, kind: ToastKind, duration: number): void {
    this.toasts.show(message, kind, duration);
  }
}
