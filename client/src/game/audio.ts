// Any .ogg file dropped into ../assets/music is picked up automatically.
const MUSIC_TRACKS = Object.values(
  import.meta.glob('../assets/music/*.ogg', {
    eager: true,
    query: '?url',
    import: 'default',
  }) as Record<string, string>,
);
const MUSIC_VOLUME = 0.25;
const MUSIC_FADE_MS = 700;

// Tiny sound engine: procedural SFX plus random background OGG music.
export class AudioManager {
  private ctx: AudioContext | null = null;
  private master: GainNode | null = null;
  private boostGain: GainNode | null = null;
  private boostSource: AudioBufferSourceNode | null = null;
  private music: HTMLAudioElement | null = null;
  private musicFadeTimer: number | null = null;
  private lastTrackIndex = -1;
  private boosting = false;
  private lastEat = 0;
  private lastMouthChew = 0;
  private lastMouthAppear = 0;
  private lastMouthDisappear = 0;
  private lastOpponentDeath = 0;
  private backgroundPaused = false;
  private stoppingMusic: HTMLAudioElement | null = null;

  sfxEnabled = true;
  musicEnabled = true;

  constructor() {
    try {
      const legacyMuted = localStorage.getItem('leasy.muted') === '1';
      const sfx = localStorage.getItem('leasy.sfxEnabled');
      const music = localStorage.getItem('leasy.musicEnabled');
      this.sfxEnabled = sfx === null ? !legacyMuted : sfx === '1';
      this.musicEnabled = music === null ? !legacyMuted : music === '1';
    } catch {
      this.sfxEnabled = true;
      this.musicEnabled = true;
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
      master.gain.value = this.sfxEnabled ? 0.5 : 0;
      master.connect(ctx.destination);
      this.ctx = ctx;
      this.master = master;
      this.createBoostLoop();
    } catch {
      // Audio is optional.
    }
  }

  setSfxEnabled(enabled: boolean): void {
    this.sfxEnabled = enabled;
    try {
      localStorage.setItem('leasy.sfxEnabled', enabled ? '1' : '0');
    } catch {
      // ignore
    }
    if (this.master && this.ctx) {
      this.master.gain.setTargetAtTime(enabled ? 0.5 : 0, this.ctx.currentTime, 0.03);
    }
  }

  toggleSfx(): boolean {
    this.setSfxEnabled(!this.sfxEnabled);
    return this.sfxEnabled;
  }

  setMusicEnabled(enabled: boolean): void {
    this.musicEnabled = enabled;
    try {
      localStorage.setItem('leasy.musicEnabled', enabled ? '1' : '0');
    } catch {
      // ignore
    }
    if (this.music) this.music.muted = !enabled;
  }

  toggleMusic(): boolean {
    this.setMusicEnabled(!this.musicEnabled);
    return this.musicEnabled;
  }

  /**
   * Picks a random OGG track and loops it softly during gameplay.
   * An already playing track keeps playing from its current position.
   */
  startMusic(): void {
    if (MUSIC_TRACKS.length === 0 || this.backgroundPaused) return;
    if (this.music && !this.music.paused) return;
    if (this.musicFadeTimer !== null) {
      window.clearInterval(this.musicFadeTimer);
      this.musicFadeTimer = null;
    }
    if (this.music) {
      this.music.pause();
      this.music = null;
    }
    let index = Math.floor(Math.random() * MUSIC_TRACKS.length);
    if (MUSIC_TRACKS.length > 1 && index === this.lastTrackIndex) {
      index = (index + 1 + Math.floor(Math.random() * (MUSIC_TRACKS.length - 1))) % MUSIC_TRACKS.length;
    }
    this.lastTrackIndex = index;
    const track = MUSIC_TRACKS[index]!;
    const el = new Audio(track);
    el.loop = true;
    el.preload = 'auto';
    el.volume = 0;
    el.muted = !this.musicEnabled;
    this.music = el;
    el.addEventListener('error', () => {
      if (this.music === el) this.music = null;
    });
    const playing = el.play();
    if (!playing) return;
    void playing
      .then(() => {
        if (this.music === el) this.fadeMusicIn(el);
      })
      .catch(() => {
        if (this.music === el) this.music = null;
      });
  }

  /** Fades the background track out and stops it. */
  stopMusic(): void {
    if (this.musicFadeTimer !== null) {
      window.clearInterval(this.musicFadeTimer);
      this.musicFadeTimer = null;
    }
    const el = this.music;
    this.music = null;
    if (!el) return;
    if (this.backgroundPaused || document.hidden) {
      el.pause();
      return;
    }
    if (this.stoppingMusic && this.stoppingMusic !== el) {
      this.stoppingMusic.pause();
    }
    this.stoppingMusic = el;
    const from = el.volume;
    const start = performance.now();
    const timer = window.setInterval(() => {
      const t = Math.min(1, (performance.now() - start) / 400);
      el.volume = Math.max(0, from * (1 - t));
      if (t >= 1) {
        window.clearInterval(timer);
        el.pause();
        if (this.stoppingMusic === el) this.stoppingMusic = null;
      }
    }, 30);
  }

  /** Immediately silences music/SFX when the tab is hidden or screen turns off. */
  pauseForBackground(): void {
    if (this.backgroundPaused) return;
    this.backgroundPaused = true;
    if (this.musicFadeTimer !== null) {
      window.clearInterval(this.musicFadeTimer);
      this.musicFadeTimer = null;
    }
    if (this.music) this.music.pause();
    if (this.stoppingMusic) {
      this.stoppingMusic.pause();
      this.stoppingMusic = null;
    }
    if (this.ctx && this.ctx.state === 'running') void this.ctx.suspend();
  }

  /** Resumes the paused background track when returning to the tab. */
  resumeFromBackground(): void {
    if (!this.backgroundPaused) return;
    this.backgroundPaused = false;
    if (this.ctx && this.ctx.state === 'suspended') void this.ctx.resume();
    const el = this.music;
    if (!el || !el.paused) return;
    el.volume = 0;
    const playing = el.play();
    if (!playing) return;
    void playing
      .then(() => {
        if (this.music === el && !this.backgroundPaused) this.fadeMusicIn(el);
      })
      .catch(() => {
        if (this.music === el) this.music = null;
      });
  }

  private fadeMusicIn(el: HTMLAudioElement): void {
    const start = performance.now();
    this.musicFadeTimer = window.setInterval(() => {
      if (this.music !== el) {
        if (this.musicFadeTimer !== null) window.clearInterval(this.musicFadeTimer);
        this.musicFadeTimer = null;
        return;
      }
      const t = Math.min(1, (performance.now() - start) / MUSIC_FADE_MS);
      el.volume = MUSIC_VOLUME * t;
      if (t >= 1 && this.musicFadeTimer !== null) {
        window.clearInterval(this.musicFadeTimer);
        this.musicFadeTimer = null;
      }
    }, 30);
  }

  click(): void {
    this.blip(320, 0.035, 0.04, 'square');
  }

  /** Deep low thump + noisy blast for a bomb orb explosion. */
  explosion(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;

    // Low pressure wave.
    const low = ctx.createOscillator();
    low.type = 'sine';
    low.frequency.setValueAtTime(105, t);
    low.frequency.exponentialRampToValueAtTime(32, t + 0.5);
    const lowGain = ctx.createGain();
    lowGain.gain.setValueAtTime(0.0001, t);
    lowGain.gain.exponentialRampToValueAtTime(0.24, t + 0.02);
    lowGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.62);
    low.connect(lowGain);
    lowGain.connect(this.master);
    low.start(t);
    low.stop(t + 0.66);

    // Filtered noise burst.
    const noise = ctx.createBufferSource();
    const len = Math.max(1, Math.floor(ctx.sampleRate * 0.5));
    const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < len; i++) data[i] = Math.random() * 2 - 1;
    noise.buffer = buffer;
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(1400, t);
    filter.frequency.exponentialRampToValueAtTime(130, t + 0.5);
    filter.Q.value = 0.8;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.19, t + 0.012);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.52);
    noise.connect(filter);
    filter.connect(noiseGain);
    noiseGain.connect(this.master);
    noise.start(t);
    noise.stop(t + 0.55);

    // Short bright crack on top.
    const crack = ctx.createOscillator();
    crack.type = 'triangle';
    crack.frequency.setValueAtTime(900, t);
    crack.frequency.exponentialRampToValueAtTime(180, t + 0.1);
    const crackGain = ctx.createGain();
    crackGain.gain.setValueAtTime(0.0001, t);
    crackGain.gain.exponentialRampToValueAtTime(0.09, t + 0.008);
    crackGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.13);
    crack.connect(crackGain);
    crackGain.connect(this.master);
    crack.start(t);
    crack.stop(t + 0.15);
  }

  eat(): void {
    const now = performance.now();
    if (now - this.lastEat < 45) return;
    this.lastEat = now;
    this.blip(540 + Math.random() * 280, 0.07, 0.09, 'sine');
  }

  /** Low growl + airy swell when an active mouth grows in nearby (~1s). */
  mouthAppear(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const now = performance.now();
    if (now - this.lastMouthAppear < 140) return;
    this.lastMouthAppear = now;
    const ctx = this.ctx;
    const master = this.master;
    const t = ctx.currentTime;

    const osc = ctx.createOscillator();
    osc.type = 'sawtooth';
    osc.frequency.setValueAtTime(68, t);
    osc.frequency.exponentialRampToValueAtTime(132, t + 0.76);
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(260, t);
    filter.frequency.exponentialRampToValueAtTime(780, t + 0.64);
    filter.Q.value = 1.2;
    const oscGain = ctx.createGain();
    oscGain.gain.setValueAtTime(0.0001, t);
    oscGain.gain.exponentialRampToValueAtTime(0.085, t + 0.12);
    oscGain.gain.exponentialRampToValueAtTime(0.02, t + 0.6);
    oscGain.gain.exponentialRampToValueAtTime(0.0001, t + 1.0);
    osc.connect(filter);
    filter.connect(oscGain);
    oscGain.connect(master);
    osc.start(t);
    osc.stop(t + 1.04);

    const len = Math.max(1, Math.floor(ctx.sampleRate * 0.72));
    const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < len; i++) data[i] = (Math.random() * 2 - 1) * (1 - i / len);
    const noise = ctx.createBufferSource();
    noise.buffer = buffer;
    const noiseFilter = ctx.createBiquadFilter();
    noiseFilter.type = 'bandpass';
    noiseFilter.frequency.setValueAtTime(280, t);
    noiseFilter.frequency.exponentialRampToValueAtTime(720, t + 0.6);
    noiseFilter.Q.value = 0.8;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.04, t + 0.16);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.78);
    noise.connect(noiseFilter);
    noiseFilter.connect(noiseGain);
    noiseGain.connect(master);
    noise.start(t);
    noise.stop(t + 0.8);
  }

  /**
   * Wet chomps when a mouth kills someone or chews while idle. Three variants
   * differ in rhythm, squelch filter sweep and crunch texture.
   */
  mouthChew(kind: 'kill' | 'idle' = 'kill', variant?: number): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const now = performance.now();
    if (now - this.lastMouthChew < 120) return;
    this.lastMouthChew = now;
    const v =
      variant === undefined ? 0 : Math.max(0, Math.min(2, Math.trunc(variant)));
    const buffer = this.createChewBuffer(v);
    if (!buffer) return;
    const source = this.ctx.createBufferSource();
    source.buffer = buffer;
    const gain = this.ctx.createGain();
    gain.gain.value = kind === 'idle' ? 0.38 : 0.85;
    source.connect(gain);
    gain.connect(this.master);
    source.start(this.ctx.currentTime);
  }

  /** Procedural wet/crunchy chewing buffers (0.7–1.0 s) built sample-by-sample. */
  private createChewBuffer(variant: number): AudioBuffer | null {
    const ctx = this.ctx;
    if (!ctx) return null;
    const sr = ctx.sampleRate;
    const presets = [
      { // 0: slow soft — 3 unhurried wet chomps without high-frequency clicks
        duration: 0.96,
        starts: [0.04, 0.3, 0.56],
        chompDur: 0.23,
        attack: 0.022,
        decayShape: 0.5,
        squelchHz: 20,
        wetFrom: 340,
        wetTo: 170,
        wetQ: 3.2,
        wetLevel: 0.82,
        crunchMin: 0,
        crunchMax: 0,
        crunchSpread: 0,
        grainMin: 0.006,
        grainMax: 0.018,
        crunchFreq: 1700,
        crunchQ: 0.75,
        crunchLevel: 0,
        thudFrom: 78,
        thudTo: 52,
        thudDecay: 0.065,
        thudLevel: 0.24,
        peak: 0.7,
      },
      { // 1: original fast wet chewing, softened — 4 quick bites
        duration: 0.74,
        starts: [0.025, 0.16, 0.29, 0.42],
        chompDur: 0.14,
        attack: 0.011,
        decayShape: 0.4,
        squelchHz: 34,
        wetFrom: 370,
        wetTo: 185,
        wetQ: 4.5,
        wetLevel: 0.78,
        crunchMin: 2,
        crunchMax: 4,
        crunchSpread: 0.055,
        grainMin: 0.005,
        grainMax: 0.014,
        crunchFreq: 2100,
        crunchQ: 0.8,
        crunchLevel: 0.3,
        thudFrom: 84,
        thudTo: 60,
        thudDecay: 0.036,
        thudLevel: 0.24,
        peak: 0.7,
      },
      { // 2: soft quick nibbles — 5 gentle wet chews
        duration: 0.72,
        starts: [0.025, 0.135, 0.245, 0.355, 0.465],
        chompDur: 0.115,
        attack: 0.01,
        decayShape: 0.38,
        squelchHz: 36,
        wetFrom: 330,
        wetTo: 180,
        wetQ: 4.2,
        wetLevel: 0.76,
        crunchMin: 2,
        crunchMax: 3,
        crunchSpread: 0.045,
        grainMin: 0.005,
        grainMax: 0.012,
        crunchFreq: 1850,
        crunchQ: 0.75,
        crunchLevel: 0.28,
        thudFrom: 78,
        thudTo: 54,
        thudDecay: 0.03,
        thudLevel: 0.22,
        peak: 0.68,
      },
    ] as const;
    const p = presets[variant] ?? presets[0];
    const len = Math.ceil(p.duration * sr);
    const buffer = ctx.createBuffer(1, len, sr);
    const out = buffer.getChannelData(0);

    const chomps = p.starts.map((start, i) => ({
      start,
      dur: p.chompDur * (0.9 + Math.random() * 0.2),
      phase: Math.random() * Math.PI * 2,
      amp: (i === p.starts.length - 1 ? 1.1 : 1) * (0.88 + Math.random() * 0.18),
    }));
    const grains: { start: number; dur: number; amp: number }[] = [];
    for (const chomp of chomps) {
      const count = p.crunchMin + Math.floor(Math.random() * (p.crunchMax - p.crunchMin + 1));
      for (let j = 0; j < count; j++) {
        grains.push({
          start: chomp.start + Math.random() * p.crunchSpread,
          dur: p.grainMin + Math.random() * (p.grainMax - p.grainMin),
          amp: 0.45 + Math.random() * 0.55,
        });
      }
    }
    grains.sort((a, b) => a.start - b.start);

    let lowWet = 0;
    let bandWet = 0;
    let lowCrunch = 0;
    let bandCrunch = 0;
    let thudPhase = 0;
    let peak = 0;
    const dampWet = 1 / p.wetQ;
    const dampCrunch = 1 / p.crunchQ;
    for (let i = 0; i < len; i++) {
      const t = i / sr;
      const noise = Math.random() * 2 - 1;
      let wetEnv = 0;
      let thudEnv = 0;
      let wetFreq = p.wetFrom;
      for (const chomp of chomps) {
        const tau = t - chomp.start;
        if (tau < 0 || tau >= chomp.dur) continue;
        const u = tau / chomp.dur;
        const wet =
          Math.min(1, tau / p.attack) *
          Math.exp(-tau / (chomp.dur * p.decayShape)) *
          (0.62 + 0.38 * Math.sin(tau * p.squelchHz * Math.PI * 2 + chomp.phase)) *
          chomp.amp;
        if (wet > wetEnv) {
          wetEnv = wet;
          wetFreq = p.wetFrom + (p.wetTo - p.wetFrom) * u;
        }
        const th =
          (1 - Math.exp(-tau / 0.004)) * Math.exp(-tau / p.thudDecay) * chomp.amp;
        if (th > thudEnv) thudEnv = th;
      }
      let crunchEnv = 0;
      for (const grain of grains) {
        if (t < grain.start) break;
        const u = (t - grain.start) / grain.dur;
        if (u < 0 || u >= 1) continue;
        const env = Math.pow(1 - u, 2.2) * grain.amp;
        if (env > crunchEnv) crunchEnv = env;
      }

      const fWet = 2 * Math.sin(Math.PI * Math.min(sr * 0.45, wetFreq) / sr);
      lowWet += fWet * bandWet;
      const highWet = noise - lowWet - dampWet * bandWet;
      bandWet += fWet * highWet;

      const fcCrunch = Math.min(sr * 0.45, p.crunchFreq);
      const fCrunch = 2 * Math.sin((Math.PI * fcCrunch) / sr);
      lowCrunch += fCrunch * bandCrunch;
      const highCrunch = noise - lowCrunch - dampCrunch * bandCrunch;
      bandCrunch += fCrunch * highCrunch;

      const thudFreq = p.thudFrom + (p.thudTo - p.thudFrom) * Math.min(1, t / p.duration);
      thudPhase += (Math.PI * 2 * thudFreq) / sr;
      let sample =
        bandWet * wetEnv * p.wetLevel +
        highCrunch * crunchEnv * p.crunchLevel +
        Math.sin(thudPhase) * thudEnv * p.thudLevel;

      let fade = 1;
      if (t < 0.003) fade = t / 0.003;
      const remain = p.duration - t;
      if (remain < 0.025) fade *= Math.max(0, remain / 0.025);
      sample *= fade;
      out[i] = sample;
      const mag = Math.abs(sample);
      if (mag > peak) peak = mag;
    }
    if (peak > 0) {
      const scale = p.peak / peak;
      for (let i = 0; i < len; i++) out[i] *= scale;
    }
    return buffer;
  }

  /** Bright rising chime when a positive bonus orb is collected. */
  positiveBonus(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const notes = [783.99, 1046.5, 1318.51];
    notes.forEach((freq, index) => {
      const start = t + index * 0.055;
      const osc = ctx.createOscillator();
      osc.type = 'triangle';
      osc.frequency.setValueAtTime(freq, start);
      const gain = ctx.createGain();
      gain.gain.setValueAtTime(0.0001, start);
      gain.gain.exponentialRampToValueAtTime(0.085, start + 0.012);
      gain.gain.exponentialRampToValueAtTime(0.0001, start + 0.2);
      osc.connect(gain);
      gain.connect(this.master!);
      osc.start(start);
      osc.stop(start + 0.22);
    });
  }

  /** Long sinking saw/sub drop when a negative bonus orb is collected (~0.7s). */
  negativeBonus(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const osc = ctx.createOscillator();
    osc.type = 'sawtooth';
    osc.frequency.setValueAtTime(220, t);
    osc.frequency.exponentialRampToValueAtTime(60, t + 0.65);
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(1000, t);
    filter.frequency.exponentialRampToValueAtTime(220, t + 0.65);
    filter.Q.value = 1;
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(0.0001, t);
    gain.gain.exponentialRampToValueAtTime(0.075, t + 0.025);
    gain.gain.exponentialRampToValueAtTime(0.05, t + 0.36);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.7);
    osc.connect(filter);
    filter.connect(gain);
    gain.connect(this.master);
    osc.start(t);
    osc.stop(t + 0.72);

    const sub = ctx.createOscillator();
    sub.type = 'sine';
    sub.frequency.setValueAtTime(110, t);
    sub.frequency.exponentialRampToValueAtTime(35, t + 0.55);
    const subGain = ctx.createGain();
    subGain.gain.setValueAtTime(0.0001, t);
    subGain.gain.exponentialRampToValueAtTime(0.085, t + 0.03);
    subGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.6);
    sub.connect(subGain);
    subGain.connect(this.master);
    sub.start(t);
    sub.stop(t + 0.62);
  }

  /** Rising chirp + airy whoosh when boost is engaged (~0.55s). */
  boostPress(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const osc = ctx.createOscillator();
    osc.type = 'triangle';
    osc.frequency.setValueAtTime(190, t);
    osc.frequency.exponentialRampToValueAtTime(620, t + 0.3);
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(0.0001, t);
    gain.gain.exponentialRampToValueAtTime(0.12, t + 0.04);
    gain.gain.exponentialRampToValueAtTime(0.045, t + 0.24);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.56);
    osc.connect(gain);
    gain.connect(this.master);
    osc.start(t);
    osc.stop(t + 0.6);

    const noise = ctx.createBufferSource();
    const len = Math.max(1, Math.floor(ctx.sampleRate * 0.42));
    const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < len; i++) data[i] = Math.random() * 2 - 1;
    noise.buffer = buffer;
    const filter = ctx.createBiquadFilter();
    filter.type = 'bandpass';
    filter.frequency.setValueAtTime(480, t);
    filter.frequency.exponentialRampToValueAtTime(1450, t + 0.38);
    filter.Q.value = 0.9;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.055, t + 0.04);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.46);
    noise.connect(filter);
    filter.connect(noiseGain);
    noiseGain.connect(this.master);
    noise.start(t);
    noise.stop(t + 0.5);
  }

  /** Soft descending tone when the slow ability is pressed (~0.65s). */
  slowPress(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const osc = ctx.createOscillator();
    osc.type = 'triangle';
    osc.frequency.setValueAtTime(460, t);
    osc.frequency.exponentialRampToValueAtTime(130, t + 0.6);
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(1000, t);
    filter.frequency.exponentialRampToValueAtTime(300, t + 0.6);
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(0.0001, t);
    gain.gain.exponentialRampToValueAtTime(0.11, t + 0.03);
    gain.gain.exponentialRampToValueAtTime(0.04, t + 0.35);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.66);
    osc.connect(filter);
    filter.connect(gain);
    gain.connect(this.master);
    osc.start(t);
    osc.stop(t + 0.7);
  }

  /**
   * Short synthesized pop when a rival dies nearby. Closeness 0..1 lets the
   * sound get quieter toward the edge of the screen.
   */
  opponentDeath(closeness = 0): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const now = performance.now();
    if (now - this.lastOpponentDeath < 90) return;
    this.lastOpponentDeath = now;
    const level = 0.55 + 0.45 * Math.max(0, Math.min(1, closeness));
    const ctx = this.ctx;
    const t = ctx.currentTime;

    const tone = ctx.createOscillator();
    tone.type = 'triangle';
    tone.frequency.setValueAtTime(520 + Math.random() * 70, t);
    tone.frequency.exponentialRampToValueAtTime(185, t + 0.22);
    const toneGain = ctx.createGain();
    toneGain.gain.setValueAtTime(0.0001, t);
    toneGain.gain.exponentialRampToValueAtTime(0.075 * level, t + 0.012);
    toneGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.32);
    tone.connect(toneGain);
    toneGain.connect(this.master);
    tone.start(t);
    tone.stop(t + 0.34);

    const low = ctx.createOscillator();
    low.type = 'sine';
    low.frequency.setValueAtTime(150, t);
    low.frequency.exponentialRampToValueAtTime(58, t + 0.2);
    const lowGain = ctx.createGain();
    lowGain.gain.setValueAtTime(0.0001, t);
    lowGain.gain.exponentialRampToValueAtTime(0.055 * level, t + 0.018);
    lowGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.26);
    low.connect(lowGain);
    lowGain.connect(this.master);
    low.start(t);
    low.stop(t + 0.28);

    const noise = ctx.createBufferSource();
    const len = Math.max(1, Math.floor(ctx.sampleRate * 0.12));
    const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < len; i++) data[i] = Math.random() * 2 - 1;
    noise.buffer = buffer;
    const filter = ctx.createBiquadFilter();
    filter.type = 'bandpass';
    filter.frequency.setValueAtTime(900, t);
    filter.frequency.exponentialRampToValueAtTime(380, t + 0.1);
    filter.Q.value = 1.1;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.03 * level, t + 0.008);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 0.13);
    noise.connect(filter);
    filter.connect(noiseGain);
    noiseGain.connect(this.master);
    noise.start(t);
    noise.stop(t + 0.15);
  }

  /** A mouth disappearing uses the fifth sound - the player death sound. */
  mouthDisappear(): void {
    const now = performance.now();
    if (now - this.lastMouthDisappear < 250) return;
    this.lastMouthDisappear = now;
    this.death();
  }

  death(): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const ctx = this.ctx;
    const t = ctx.currentTime;
    const bus = ctx.createGain();
    bus.gain.value = 1;
    bus.connect(this.master);

    // Soft descending body tone (sine instead of a harsh saw), ~3s total.
    const tone = ctx.createOscillator();
    tone.type = 'sine';
    tone.frequency.setValueAtTime(205, t);
    tone.frequency.exponentialRampToValueAtTime(76, t + 2.5);
    const toneGain = ctx.createGain();
    toneGain.gain.setValueAtTime(0.0001, t);
    toneGain.gain.exponentialRampToValueAtTime(0.09, t + 0.28);
    toneGain.gain.exponentialRampToValueAtTime(0.05, t + 1.0);
    toneGain.gain.exponentialRampToValueAtTime(0.0001, t + 2.8);
    tone.connect(toneGain);
    toneGain.connect(bus);
    tone.start(t);
    tone.stop(t + 3.0);

    // Mellow filtered harmonic for a little warmth.
    const harmonic = ctx.createOscillator();
    harmonic.type = 'triangle';
    harmonic.frequency.setValueAtTime(322, t);
    harmonic.frequency.exponentialRampToValueAtTime(124, t + 2.5);
    const filter = ctx.createBiquadFilter();
    filter.type = 'lowpass';
    filter.frequency.setValueAtTime(760, t);
    filter.frequency.exponentialRampToValueAtTime(190, t + 2.6);
    filter.Q.value = 0.6;
    const harmonicGain = ctx.createGain();
    harmonicGain.gain.setValueAtTime(0.0001, t);
    harmonicGain.gain.exponentialRampToValueAtTime(0.026, t + 0.36);
    harmonicGain.gain.exponentialRampToValueAtTime(0.0001, t + 2.6);
    harmonic.connect(filter);
    filter.connect(harmonicGain);
    harmonicGain.connect(bus);
    harmonic.start(t);
    harmonic.stop(t + 2.8);

    // Gentle low-passed air swell behind the tone.
    const noise = ctx.createBufferSource();
    const noiseLen = Math.floor(ctx.sampleRate * 2.7);
    const buffer = ctx.createBuffer(1, noiseLen, ctx.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < noiseLen; i++) data[i] = Math.random() * 2 - 1;
    noise.buffer = buffer;
    const noiseFilter = ctx.createBiquadFilter();
    noiseFilter.type = 'lowpass';
    noiseFilter.frequency.setValueAtTime(620, t);
    noiseFilter.frequency.exponentialRampToValueAtTime(170, t + 2.4);
    noiseFilter.Q.value = 0.7;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t);
    noiseGain.gain.exponentialRampToValueAtTime(0.032, t + 0.4);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t + 2.7);
    noise.connect(noiseFilter);
    noiseFilter.connect(noiseGain);
    noiseGain.connect(bus);
    noise.start(t);
    noise.stop(t + 2.8);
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
    this.boostPress();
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
