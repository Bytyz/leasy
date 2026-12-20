// Smoothly follows the authoritative playable-circle radius between 10 Hz
// snapshots. A critically damped spring gives the border a little visual
// inertia and never overshoots; the closed-form step stays stable for any
// frame duration.

export const RADIUS_FOLLOW_OMEGA = 10; // rad/s
const SNAP_DISTANCE = 0.05;
const SNAP_SPEED = 0.5;

export class RadiusSmoother {
  private value: number;
  private velocity = 0;

  constructor(initial: number) {
    this.value = initial;
  }

  get radius(): number {
    return this.value;
  }

  reset(radius: number): void {
    this.value = radius;
    this.velocity = 0;
  }

  /** Advances toward `target` and returns the new displayed radius. */
  step(target: number, dt: number): number {
    if (!Number.isFinite(target) || target <= 0) return this.value;
    if (this.value === target && this.velocity === 0) return this.value;
    const offset = this.value - target;
    if (Math.abs(offset) < SNAP_DISTANCE && Math.abs(this.velocity) < SNAP_SPEED) {
      this.value = target;
      this.velocity = 0;
      return this.value;
    }
    if (!Number.isFinite(dt) || dt <= 0) return this.value;
    const omega = RADIUS_FOLLOW_OMEGA;
    const decay = Math.exp(-omega * dt);
    const b = this.velocity + omega * offset;
    this.value = target + (offset + b * dt) * decay;
    this.velocity = (this.velocity - omega * b * dt) * decay;
    if (this.value <= 0) {
      this.value = target;
      this.velocity = 0;
    }
    return this.value;
  }
}
