// Keeps the render loop alive when a frame throws.
//
// Pixi's ticker requests the next animation frame only after the current one
// returned, so a single exception used to freeze the picture for good while
// the game went on underneath.

/** Consecutive failed frames (about a second) after which onStuck is called. */
export const STUCK_FRAMES = 60;
const MAX_LOGGED = 5;

export class FrameGuard {
  private failures = 0;
  private logged = 0;
  private readonly onStuck: () => void;
  private readonly log: (error: unknown) => void;

  constructor(onStuck: () => void, log: (error: unknown) => void = (e) => console.error('frame failed', e)) {
    this.onStuck = onStuck;
    this.log = log;
  }

  /** Runs every step even if an earlier one throws. */
  run(...steps: (() => void)[]): void {
    let failed = false;
    for (const step of steps) {
      try {
        step();
      } catch (error) {
        failed = true;
        if (this.logged < MAX_LOGGED) {
          this.logged++;
          this.log(error);
        }
      }
    }
    if (!failed) {
      this.failures = 0;
      return;
    }
    this.failures++;
    if (this.failures === STUCK_FRAMES) {
      this.failures = 0;
      this.onStuck();
    }
  }
}
