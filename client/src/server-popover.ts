// Server selector: the menu button with the selected server's ping and the
// popover listing every online server. Offline servers are hidden.

import type { GameServer } from './servers';

export function serverPingText(ms: number | null | undefined): string {
  if (ms === undefined) return '- ms';
  if (ms === null) return 'offline';
  return `${Math.round(ms)} ms`;
}

export function serverPingBad(ms: number | null | undefined): boolean {
  return ms === null || (typeof ms === 'number' && ms > 150);
}

export interface ServerPopoverHandlers {
  onSelect(serverId: string): void;
  /** The popover was opened (refresh the pings). */
  onOpen(): void;
}

function byId<T extends HTMLElement>(id: string): T {
  const element = document.getElementById(id);
  if (!element) throw new Error(`missing element #${id}`);
  return element as T;
}

export class ServerPopover {
  private button = byId<HTMLButtonElement>('server-button');
  private pingEl = byId<HTMLSpanElement>('server-ping');
  private popover = byId<HTMLDivElement>('server-popover');
  private list = byId<HTMLDivElement>('server-list');
  private servers: GameServer[] = [];
  private selectedId = '';
  private pings = new Map<string, number | null>();
  private open = false;

  private readonly handlers: ServerPopoverHandlers;

  constructor(handlers: ServerPopoverHandlers) {
    this.handlers = handlers;
    this.button.addEventListener('click', (event) => {
      event.stopPropagation();
      const next = !this.open;
      this.setOpen(next);
      if (next) this.handlers.onOpen();
    });
    document.addEventListener('pointerdown', (event) => {
      if (!this.open) return;
      const target = event.target;
      if (target instanceof Node && (this.popover.contains(target) || this.button.contains(target))) return;
      this.setOpen(false);
    });
    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape' && this.open) {
        this.setOpen(false);
        this.button.focus();
      }
    });
    window.addEventListener('resize', () => {
      if (this.open) this.position();
    });
  }

  get isOpen(): boolean {
    return this.open;
  }

  close(): void {
    this.setOpen(false);
  }

  setServers(servers: GameServer[], selectedId: string): void {
    this.servers = servers;
    this.selectedId = selectedId;
    this.render();
    this.updateButton();
  }

  setSelected(serverId: string): void {
    if (!this.servers.some((server) => server.id === serverId)) return;
    this.selectedId = serverId;
    for (const row of this.list.querySelectorAll<HTMLButtonElement>('.server-option')) {
      const selected = row.dataset.serverId === serverId;
      row.classList.toggle('selected', selected);
      row.setAttribute('aria-checked', String(selected));
    }
    this.updateButton();
  }

  setPing(serverId: string, ms: number | null): void {
    const previous = this.pings.get(serverId);
    this.pings.set(serverId, ms);
    if ((previous === null) !== (ms === null)) {
      this.render();
    } else {
      for (const row of this.list.querySelectorAll<HTMLButtonElement>('.server-option')) {
        if (row.dataset.serverId !== serverId) continue;
        const ping = row.querySelector<HTMLElement>('.server-option-ping');
        if (ping) this.applyPing(ping, ms);
      }
    }
    if (serverId === this.selectedId) this.updateButton();
  }

  private render(): void {
    const fragment = document.createDocumentFragment();
    let shown = 0;
    for (const server of this.servers) {
      const pingValue = this.pings.get(server.id);
      // Offline servers are hidden from the selector completely.
      if (pingValue === null) continue;
      shown++;
      const selected = server.id === this.selectedId;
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
        this.setOpen(false);
        this.handlers.onSelect(server.id);
      });
      fragment.appendChild(row);
    }
    if (shown === 0) {
      const empty = document.createElement('div');
      empty.className = 'server-empty';
      empty.textContent = 'No servers online';
      fragment.appendChild(empty);
    }
    this.list.replaceChildren(fragment);
  }

  private applyPing(element: HTMLElement, ms: number | null | undefined): void {
    element.textContent = serverPingText(ms);
    element.classList.toggle('bad', serverPingBad(ms));
    element.classList.toggle('offline', ms === null);
  }

  private updateButton(): void {
    const value = this.pings.get(this.selectedId);
    const label = serverPingText(value);
    this.pingEl.textContent = label;
    this.button.classList.toggle('bad', serverPingBad(value));
    this.button.classList.toggle('offline', value === null);
    const server = this.servers.find((candidate) => candidate.id === this.selectedId);
    const aria = server ? `Select server. ${server.name}, ${label}` : 'Select server';
    this.button.setAttribute('aria-label', aria);
    this.button.title = server ? `${server.name} · ${label}` : 'Select server';
  }

  private setOpen(open: boolean): void {
    if (open === this.open) return;
    this.open = open;
    this.button.setAttribute('aria-expanded', String(open));
    if (open) {
      this.popover.classList.remove('hidden');
      this.position();
    } else {
      this.popover.classList.add('hidden');
    }
  }

  private position(): void {
    const rect = this.button.getBoundingClientRect();
    const popover = this.popover;
    const margin = 12;
    const height = popover.offsetHeight;
    let top = rect.bottom + 10;
    if (top + height > window.innerHeight - margin) {
      const above = rect.top - height - 10;
      top = above >= margin ? above : Math.max(margin, window.innerHeight - height - margin);
    }
    popover.style.top = `${Math.round(top)}px`;
  }
}
