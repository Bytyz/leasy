// Short history of the locally predicted head position and heading, used to
// reconcile a snapshot against where the head was one round trip ago. Stored
// in a ring of typed arrays so recording a sample every frame allocates
// nothing.

const HISTORY_WINDOW_MS = 2000;
const HISTORY_MAX = 600;
// One extra slot: a push may briefly exceed HISTORY_MAX before trimming.
const CAPACITY = HISTORY_MAX + 1;

export class HeadHistory {
  private readonly t = new Float64Array(CAPACITY);
  private readonly x = new Float64Array(CAPACITY);
  private readonly y = new Float64Array(CAPACITY);
  private readonly a = new Float64Array(CAPACITY);
  private start = 0;
  private size = 0;
  private readonly out = { x: 0, y: 0, angle: 0 };

  clear(): void {
    this.start = 0;
    this.size = 0;
  }

  /** Drops the history and starts over from a single sample. */
  reset(t: number, x: number, y: number, angle = 0): void {
    this.clear();
    this.append(t, x, y, angle);
  }

  /** Records a sample and drops entries older than the window. */
  record(now: number, x: number, y: number, angle = 0): void {
    this.append(now, x, y, angle);
    const cutoff = now - HISTORY_WINDOW_MS;
    while (this.size > 1 && (this.t[this.start] < cutoff || this.size > HISTORY_MAX)) {
      this.start = (this.start + 1) % CAPACITY;
      this.size--;
    }
  }

  /** Shifts every recorded position (authoritative correction snap). */
  offset(dx: number, dy: number): void {
    for (let k = 0; k < this.size; k++) {
      const i = (this.start + k) % CAPACITY;
      this.x[i] += dx;
      this.y[i] += dy;
    }
  }

  /** Turns every recorded heading (authoritative heading correction). */
  rotate(da: number): void {
    for (let k = 0; k < this.size; k++) {
      this.a[(this.start + k) % CAPACITY] += da;
    }
  }

  /**
   * Head position and heading at `time`, interpolated between samples and
   * clamped to the recorded range. The returned object is reused by the next
   * call. Headings are unwrapped (the predicted angle is continuous), so a
   * plain lerp is correct.
   */
  sampleAt(time: number): { x: number; y: number; angle: number } | null {
    const n = this.size;
    if (n === 0) return null;
    const last = this.index(n - 1);
    const first = this.start;
    const out = this.out;
    if (time >= this.t[last]) {
      out.x = this.x[last];
      out.y = this.y[last];
      out.angle = this.a[last];
      return out;
    }
    if (time <= this.t[first]) {
      out.x = this.x[first];
      out.y = this.y[first];
      out.angle = this.a[first];
      return out;
    }
    let k = n - 1;
    while (k > 0 && this.t[this.index(k - 1)] > time) k--;
    const a = this.index(k - 1);
    const b = this.index(k);
    const span = this.t[b] - this.t[a];
    const u = span > 1e-6 ? (time - this.t[a]) / span : 1;
    out.x = this.x[a] + (this.x[b] - this.x[a]) * u;
    out.y = this.y[a] + (this.y[b] - this.y[a]) * u;
    out.angle = this.a[a] + (this.a[b] - this.a[a]) * u;
    return out;
  }

  private index(k: number): number {
    return (this.start + k) % CAPACITY;
  }

  private append(t: number, x: number, y: number, angle: number): void {
    if (this.size === CAPACITY) {
      // Defensive only: record() trims back to HISTORY_MAX after each append.
      this.start = (this.start + 1) % CAPACITY;
      this.size--;
    }
    const i = (this.start + this.size) % CAPACITY;
    this.t[i] = t;
    this.x[i] = x;
    this.y[i] = y;
    this.a[i] = angle;
    this.size++;
  }
}
