// Client-side state of the ten-second control-inversion debuff.
//
// The server mirrors steering and re-anchors its stored input at both
// boundaries. The client must mirror its pointer at the same boundaries, but
// only when a live snake is actually inverted. Keeping the state in one small
// class makes the death/respawn/reconnect transitions testable without Pixi or
// the DOM.

import { ORB_INVERT_SECONDS } from '../net/constants.ts';

// Checked against orbInvertSeconds by tests/constants.test.ts.
export { ORB_INVERT_SECONDS };

export class ControlInversion {
  private until = 0;
  /** Last inversion state reported to the input owner. */
  private reported = false;

  get reportedActive(): boolean {
    return this.reported;
  }

  /** True while the local deadline is in the future. */
  active(now: number): boolean {
    return now < this.until;
  }

  /** Remaining seconds at `now`, clamped at 0. */
  remaining(now: number): number {
    return Math.max(0, (this.until - now) / 1000);
  }

  /**
   * Starts the timer on pickup. Refreshing an already active inversion does
   * not re-anchor again; the next snapshot extends the deadline.
   */
  pickup(now: number, roundTripMs: number): void {
    if (this.active(now)) return;
    this.until = now + ORB_INVERT_SECONDS * 1000 - roundTripMs / 2;
  }

  /** Syncs the deadline from a snapshot's remaining seconds. */
  syncFromSnapshot(now: number, remainingSeconds: number, roundTripMs: number): void {
    this.until =
      remainingSeconds > 0 ? now + remainingSeconds * 1000 - roundTripMs / 2 : 0;
  }

  /**
   * Clears the deadline for a fresh welcome/reset. `reported` is intentionally
   * kept until the first live snapshot decides whether a resumed snake is
   * still inverted, so reconnecting mid-inversion does not mirror twice.
   */
  resetForWelcome(): void {
    this.until = 0;
  }

  /**
   * Ends inversion for a dead/removed snake (death, menu, respawn). Returns
   * true when the input owner must mirror its pointer back to raw input.
   */
  end(): boolean {
    this.until = 0;
    if (!this.reported) return false;
    this.reported = false;
    return true;
  }

  /**
   * Advances the reported boundary state for a live snake. Returns the new
   * active state when `onControlInvert` must fire, or null otherwise. Frames
   * without a live predicted snake (before the first snapshot of a reconnect,
   * or while dead) never change the reported state on their own.
   */
  poll(now: number, live: boolean): boolean | null {
    if (!live) return null;
    const current = this.active(now);
    if (current === this.reported) return null;
    this.reported = current;
    return current;
  }
}
