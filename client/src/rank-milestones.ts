// Rank milestone toasts ("Top 10!", "Top 3!", "You are #1!") for one life.
//
// Pure state machine: the UI feeds it every rank it shows and displays the
// notices it returns. The first rank of a life is only the baseline, so
// spawning into the top 10 of a tiny arena fires nothing; "#1" is announced
// once per life.

export type RankNoticeKind = 'rank' | 'top1';

export interface RankNotice {
  message: string;
  kind: RankNoticeKind;
}

export class RankMilestones {
  private ready = false;
  private last = 0;
  private top1Announced = false;

  /** Forget the current life (menu, death, respawn). */
  reset(): void {
    this.ready = false;
    this.last = 0;
    this.top1Announced = false;
  }

  /** Notices to show for a new rank; inGame false resets the state. */
  update(rank: number, total: number, inGame: boolean): RankNotice[] {
    if (!inGame || rank < 1 || total < 1) {
      if (!inGame) this.reset();
      return [];
    }
    if (!this.ready) {
      this.ready = true;
      this.last = rank;
      this.top1Announced = rank === 1;
      return [];
    }
    const prev = this.last;
    this.last = rank;
    const out: RankNotice[] = [];
    if (prev > 10 && rank <= 10) out.push({ message: `Top 10! You are #${rank}`, kind: 'rank' });
    if (prev > 3 && rank <= 3) out.push({ message: `Top 3! You are #${rank}`, kind: 'rank' });
    if (prev > 1 && rank === 1 && !this.top1Announced) {
      this.top1Announced = true;
      out.push({ message: 'You are #1!', kind: 'top1' });
    }
    return out;
  }
}
