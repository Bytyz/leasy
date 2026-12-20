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
   * restart=true is used at the start of a new round (including respawn) and
   * forces a fresh random selection, avoiding the same track twice in a row.
   */
  startMusic(restart = false): void {
    if (MUSIC_TRACKS.length === 0 || this.backgroundPaused) return;
    if (this.music && !this.music.paused && !restart) return;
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
   * Low wet chomps when a mouth kills someone or chews while idle.
   * Three distinct variants (0..2) vary rhythm, pitch and crunch.
   */
  mouthChew(kind: 'kill' | 'idle' = 'kill', variant?: number): void {
    this.ensure();
    if (!this.ctx || !this.master) return;
    const now = performance.now();
    if (now - this.lastMouthChew < 120) return;
    this.lastMouthChew = now;
    const ctx = this.ctx;
    const master = this.master;
    const t = ctx.currentTime;
    const v = variant === undefined ? Math.floor(Math.random() * 3) : Math.max(0, Math.min(2, Math.trunc(variant)));
    const profiles = [
      { chomps: 3, gap: 0.17, pitchHi: 175, pitchLo: 62, pitchFall: 0.14, pitchStep: 10, noiseHi: 650, noiseLo: 240, noiseMs: 0.1, oscGain: 0.07, noiseGain: 0.055, q: 0.9 },
      { chomps: 4, gap: 0.115, pitchHi: 215, pitchLo: 82, pitchFall: 0.09, pitchStep: 12, noiseHi: 860, noiseLo: 330, noiseMs: 0.075, oscGain: 0.06, noiseGain: 0.06, q: 1.2 },
      { chomps: 2, gap: 0.28, pitchHi: 132, pitchLo: 46, pitchFall: 0.22, pitchStep: 6, noiseHi: 520, noiseLo: 170, noiseMs: 0.17, oscGain: 0.082, noiseGain: 0.058, q: 0.7 },
    ] as const;
    const p = profiles[v]!;
    const chomps = kind === 'idle' ? Math.min(p.chomps, 2) : p.chomps;
    const level = kind === 'idle' ? 0.55 : 1;
    for (let i = 0; i < chomps; i++) {
      const start = t + i * p.gap;
      const duration = p.pitchFall + 0.02;
      // Low thump body of the bite.
      const osc = ctx.createOscillator();
      osc.type = 'triangle';
      osc.frequency.setValueAtTime(p.pitchHi - i * p.pitchStep, start);
      osc.frequency.exponentialRampToValueAtTime(p.pitchLo, start + p.pitchFall);
      const oscGain = ctx.createGain();
      oscGain.gain.setValueAtTime(0.0001, start);
      oscGain.gain.exponentialRampToValueAtTime(p.oscGain * level, start + 0.02);
      oscGain.gain.exponentialRampToValueAtTime(0.0001, start + duration);
      osc.connect(oscGain);
      oscGain.connect(master);
      osc.start(start);
      osc.stop(start + duration + 0.02);

      // Short crunchy teeth noise.
      const len = Math.max(1, Math.floor(ctx.sampleRate * p.noiseMs));
      const buffer = ctx.createBuffer(1, len, ctx.sampleRate);
      const data = buffer.getChannelData(0);
      for (let s = 0; s < len; s++) data[s] = (Math.random() * 2 - 1) * (1 - s / len);
      const noise = ctx.createBufferSource();
      noise.buffer = buffer;
      const filter = ctx.createBiquadFilter();
      filter.type = 'bandpass';
      filter.frequency.setValueAtTime(p.noiseHi + i * 70, start);
      filter.frequency.exponentialRampToValueAtTime(p.noiseLo, start + p.noiseMs * 0.9);
      filter.Q.value = p.q;
      const noiseGain = ctx.createGain();
      noiseGain.gain.setValueAtTime(0.0001, start);
      noiseGain.gain.exponentialRampToValueAtTime(p.noiseGain * level, start + 0.008);
      noiseGain.gain.exponentialRampToValueAtTime(0.0001, start + p.noiseMs);
      noise.connect(filter);
      filter.connect(noiseGain);
      noiseGain.connect(master);
      noise.start(start);
      noise.stop(start + p.noiseMs + 0.02);
    }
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
