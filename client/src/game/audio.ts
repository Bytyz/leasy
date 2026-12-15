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
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const bus = ctx.createGain();
    bus.gain.value = 1;
    bus.connect(this.master);

    // Soft descending body tone (sine instead of a harsh saw).
    const tone = ctx.createOscillator();
    tone.type = 'sine';
    tone.frequency.setValueAtTime(205, t);
    tone.frequency.exponentialRampToValueAtTime(76, t + 1.25);
    const toneGain = ctx.createGain();
    toneGain.gain.setValueAtTime(0.0001, t);
    toneGain.gain.exponentialRampToValueAtTime(0.09, t + 0.14);
    toneGain.gain.exponentialRampToValueAtTime(0.05, t + 0.5);
    toneGain.gain.exponentialRampToValueAtTime(0.0001, t + 1.4);
    tone.connect(toneGain);
    toneGain.connect(bus);
    tone.start(t);
    tone.stop(t + 1.5);

    // Mellow filtered harmonic for a little warmth.
    const harmonic = ctx.createOscillator();
    harmonic.type = 'triangle';
    harmonic.frequency.setValueAtTime(322, t);
    harmonic.frequency.exponentialRampToValueAtTime(124, t + 1.25);
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(760, t);
    filter.frequency.exponentialRampToValueAtTime(190, t + 1.3);
    filter.Q.value = 0.6;
    const harmonicGain = ctx.createGain();
    harmonicGain.gain.setValueAtTime(0.0001, t);
    harmonicGain.gain.exponentialRampToValueAtTime(0.026, t + 0.18);
    harmonicGain.gain.exponentialRampToValueAtTime(0.0001, t + 1.3);
    harmonic.connect(filter);
    filter.connect(harmonicGain);
    harmonicGain.connect(bus);
    harmonic.start(t);
    harmonic.stop(t + 1.4);

    // Gentle low-passed air swell behind the tone.
    const noise = ctx.createBufferSource();
    const noiseLen = Math.floor(ctx.sampleRate * 1.35);
    const buffer = ctx.createBuffer(1, noiseLen, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < noiseLen; i++) data[i] = Math.random() * 2 - 1;
    noise.buffer = buffer;
    const noiseFilter = ctx.createBiquadFilter();
    noiseFilter.type = 'lowpass';
    noiseFilter.frequency.setValueAtTime(620, t);
    noiseFilter.frequency.exponentialRampToValueAtTime(170, t + 1.2);
    noiseFilter.Q.value = 0.7;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.032, t + 0.2);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 1.35);
    noise.connect(noiseFilter);
    noiseFilter.connect(noiseGain);
    noiseGain.connect(bus);
    noise.start(t);
    noise.stop(t + 1.4);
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
