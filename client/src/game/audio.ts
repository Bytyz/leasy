// Tiny procedural sound engine: no audio assets, works offline.
export class AudioManager {
  private ctx: AudioContext | null = null;
  private master: GainNode | null = null;
  private boostGain: GainNode | null = null;
  private boostSource: AudioBufferSourceNode | null = null;
  private boosting = false;
  private lastEat = 0;

  muted = false;

  constructor() {
    try {
      this.muted = localStorage.getItem('leasy.muted') === '1';
    } catch {
      this.muted = false;
    }
  }

  ensure(): void {
    if (this.ctx) {
      if (this.ctx.state === 'suspended') void this.ctx.resume();
      return;
    }
    try {
      const Ctor = window.AudioContext;
      const ctx = new Ctor();
      const master = ctx.createGain();
      master.gain.value = this.muted ? 0 : 0.5;
      master.connect(ctx.destination);
      this.ctx = ctx;
      this.master = master;
      this.createBoostLoop();
    } catch {
      // Audio is optional.
    }
  }

  setMuted(muted: boolean): void {
    this.muted = muted;
    try {
      localStorage.setItem('leasy.muted', muted ? '1' : '0');
    } catch {
      // ignore
    }
    if (this.master && this.ctx) {
      this.master.gain.setTargetAtTime(muted ? 0 : 0.5, this.ctx.currentTime, 0.03);
    }
  }

  toggleMuted(): boolean {
    this.setMuted(!this.muted);
    return this.muted;
  }

  click(): void {
    this.blip(320, 0.035, 0.04, 'square');
  }

  eat(): void {
    const now = performance.now();
    if (now - this.lastEat < 45) return;
    this.lastEat = now;
    this.blip(540 + Math.random() * 280, 0.07, 0.09, 'sine');
  }

  death(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const t = this.ctx.currentTime;
    const osc = this.ctx.createOscillator();
    const gain = this.ctx.createGain();
    osc.type = 'sawtooth';
    osc.frequency.setValueAtTime(240, t);
    osc.frequency.exponentialRampToValueAtTime(55, t + 0.55);
    gain.gain.setValueAtTime(0.001, t);
    gain.gain.exponentialRampToValueAtTime(0.14, t + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.6);
    osc.connect(gain);
    gain.connect(this.master);
    osc.start(t);
    osc.stop(t + 0.65);
  }

  setBoosting(active: boolean): void {
    if (active === this.boosting) return;
    this.boosting = active;
    if (!active) {
      if (this.boostGain && this.ctx) {
        this.boostGain.gain.setTargetAtTime(0.0001, this.ctx.currentTime, 0.08);
      }
      return;
    }
    this.ensure();
    if (!this.ctx || !this.boostGain) return;
    if (this.boostSource) {
      try {
        this.boostSource.start();
      } catch {
        // already started
      }
    }
    this.boostGain.gain.setTargetAtTime(0.055, this.ctx.currentTime, 0.06);
  }

  private blip(freq: number, length: number, volume: number, type: OscillatorType): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const t = this.ctx.currentTime;
    const osc = this.ctx.createOscillator();
    const gain = this.ctx.createGain();
    osc.type = type;
    osc.frequency.setValueAtTime(freq, t);
    gain.gain.setValueAtTime(volume, t);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + length);
    osc.connect(gain);
    gain.connect(this.master);
    osc.start(t);
    osc.stop(t + length + 0.02);
  }

  private createBoostLoop(): void {
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const seconds = 1;
    const buffer = ctx.createBuffer(1, ctx.sampleRate * seconds, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < data.length; i++) {
      data[i] = (Math.random() * 2 - 1) * 0.35;
    }
    const source = ctx.createBufferSource();
    source.buffer = buffer;
    source.loop = true;
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.value = 420;
    filter.Q.value = 0.8;
    const gain = ctx.createGain();
    gain.gain.value = 0.0001;
    source.connect(filter);
    filter.connect(gain);
    gain.connect(this.master);
    this.boostSource = source;
    this.boostGain = gain;
    source.start();
  }
}
