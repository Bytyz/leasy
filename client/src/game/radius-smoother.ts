// Smoothly follows the authoritative playable-circle radius between 10 Hz
// snapshots. The latest snapshot gives both position and an estimated radial
// velocity (feed-forward); a critically damped spring only corrects the
// residual. This keeps the border and hazard tint gliding at a steady speed
// instead of pulsing with every snapshot arrival, and stays stable for any
// frame duration.

export const RADIUS_FOLLOW_OMEGA = 8; // rad/s: residual correction stiffness
// Smoothing of the snapshot-to-snapshot radius velocity estimate.
const TARGET_VELOCITY_TAU = 0.12; // seconds
// Extrapolate at most this far past the latest snapshot if packets are late.
const EXTRAPOLATION_LIMIT = 0.25; // seconds
// The server zone moves at most ArenaRadius/60 per second (267 u/s at the
// default 16000). Larger snapshot-to-snapshot changes are instant snaps (the
// start-up warm-up, a queued join wave): feeding them forward as a velocity
// would extrapolate far past the new radius, so only the spring eases them.
export const MAX_TARGET_VELOCITY = 600; // units per second
const SNAP_DISTANCE = 0.05;
const SNAP_SPEED = 0.5;

export class RadiusSmoother {
  private value: number;
  private velocity = 0;
  private target: number;
  private targetVelocity = 0;
  /** Local clock time of the latest snapshot (seconds); 0 until first setTarget. */
  private lastTargetTime = 0;

  constructor(initial: number) {
    this.value = initial;
    this.target = initial;
  }

  get radius(): number {
    return this.value;
  }

  reset(radius: number): void {
    this.value = radius;
    this.velocity = 0;
    this.target = radius;
    this.targetVelocity = 0;
    this.lastTargetTime = 0;
  }

  /**
   * Records an authoritative radius from a snapshot. Call on every snapshot
   * (even when the value is unchanged) so a stopped zone also stops moving.
   * `now` is a monotonic local clock in milliseconds.
   */
  setTarget(target: number, now: number): void {
    if (!Number.isFinite(target) || target <= 0 || !Number.isFinite(now)) return;
    if (this.lastTargetTime > 0) {
      const span = (now - this.lastTargetTime) / 1000;
      if (span > 1e-4) {
        const rawVelocity = Math.max(
          -MAX_TARGET_VELOCITY,
          Math.min(MAX_TARGET_VELOCITY, (target - this.target) / span),
        );
        const blend = 1 - Math.exp(-span / TARGET_VELOCITY_TAU);
        this.targetVelocity += (rawVelocity - this.targetVelocity) * blend;
      }
    }
    this.target = target;
    this.lastTargetTime = now;
  }

  /** Advances the display toward the estimated radius and returns it. */
  step(dt: number, now: number): number {
    if (!Number.isFinite(dt) || dt <= 0) return this.value;
    let age =
      this.lastTargetTime > 0 && Number.isFinite(now)
        ? Math.max(0, (now - this.lastTargetTime) / 1000)
        : 0;
    if (age > EXTRAPOLATION_LIMIT) {
      // Snapshots stopped (death/disconnect): stop extrapolating and ease
      // back to the last authoritative radius instead of drifting forever.
      this.targetVelocity = 0;
      age = 0;
    }
    const u = this.targetVelocity;
    const reference = this.target + u * age;
    if (
      Math.abs(u) < 1e-3 &&
      Math.abs(this.value - this.target) < SNAP_DISTANCE &&
      Math.abs(this.velocity) < SNAP_SPEED
    ) {
      this.value = this.target;
      this.velocity = 0;
      return this.value;
    }
    const omega = RADIUS_FOLLOW_OMEGA;
    const decay = Math.exp(-omega * dt);
    const error = this.value - reference;
    const relVelocity = this.velocity - u;
    const b = relVelocity + omega * error;
    this.value = reference + u * dt + (error + b * dt) * decay;
    this.velocity = u + (relVelocity - omega * b * dt) * decay;
    if (this.value <= 0) {
      this.value = this.target;
      this.velocity = 0;
      this.targetVelocity = 0;
    }
    return this.value;
  }
}
