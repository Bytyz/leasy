// On-screen toast notices. Kill and rank notices stack so simultaneous
// events stay visible together; a generic message replaces the previous
// non-stacked one. At most five toasts are shown.

export type ToastKind = '' | 'info' | 'kill' | 'rank' | 'top1';

const MAX_TOASTS = 5;

export function isStackedToast(kind: ToastKind): boolean {
  return kind === 'kill' || kind === 'rank' || kind === 'top1';
}

export class Toasts {
  constructor(private readonly root: HTMLElement) {}

  show(message: string, kind: ToastKind, durationMs: number): void {
    if (!isStackedToast(kind)) {
      for (const el of Array.from(this.root.children)) {
        if (!el.classList.contains('kill') && !el.classList.contains('rank') && !el.classList.contains('top1')) {
          el.remove();
        }
      }
    }
    const el = document.createElement('div');
    el.className = 'toast';
    if (kind) el.classList.add(kind);
    el.textContent = message;
    this.root.appendChild(el);
    while (this.root.children.length > MAX_TOASTS) {
      this.root.firstElementChild?.remove();
    }
    window.setTimeout(() => el.remove(), durationMs);
  }
}
