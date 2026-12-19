import { Texture } from 'pixi.js';

// Canvas-baked textures shared by the food, orb and emote layers. Every
// function here is called once per color/type at init (food colors that are
// not in FOOD_COLORS are baked lazily on first use).

export const FOOD_TEXTURE_SIZE = 128;
export const FOOD_GLINT_TEXTURE_SIZE = 64;
// 192px canvas gives the emoji room for its soft glow; the orb layer scales
// the sprite so the emoji itself keeps its world size (96px glyph * 15/64).
export const ORB_TEXTURE_SIZE = 192;
const ORB_EMOJI_FONT_PX = 96;
// Reaction PNGs in client/public/emotes: id 0..9 corresponds to keys 1..9,0.
const EMOTE_TEXTURE_FILES = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '0'] as const;

export const ORB_STYLES = [
  {
    ball: ['rgba(255,243,205,0.96)', 'rgba(255,166,92,0.72)', 'rgba(126,40,30,0.7)', 'rgba(38,12,18,0.93)'],
    edge: 'rgba(255,190,110,0.9)',
    glow: 'rgba(255,205,120,0.85)',
    emoji: '💣',
  },
  {
    ball: ['rgba(236,255,214,0.96)', 'rgba(120,238,190,0.72)', 'rgba(20,104,92,0.7)', 'rgba(8,32,38,0.93)'],
    edge: 'rgba(145,255,220,0.9)',
    glow: 'rgba(160,255,225,0.85)',
    emoji: '⚡',
  },
  {
    ball: ['rgba(224,244,255,0.96)', 'rgba(122,176,255,0.72)', 'rgba(34,65,138,0.7)', 'rgba(12,20,48,0.93)'],
    edge: 'rgba(155,205,255,0.9)',
    glow: 'rgba(170,215,255,0.85)',
    emoji: '🐌',
  },
  {
    ball: ['rgba(255,230,250,0.96)', 'rgba(240,140,230,0.72)', 'rgba(104,32,112,0.7)', 'rgba(31,10,38,0.93)'],
    edge: 'rgba(255,170,240,0.9)',
    glow: 'rgba(255,150,230,0.85)',
    emoji: '↺',
  },
  {
    ball: ['rgba(235,242,255,0.96)', 'rgba(158,178,255,0.72)', 'rgba(58,72,152,0.7)', 'rgba(18,22,54,0.93)'],
    edge: 'rgba(190,205,255,0.9)',
    glow: 'rgba(180,198,255,0.85)',
    emoji: '👀',
  },
  {
    ball: ['rgba(240,255,250,0.96)', 'rgba(150,230,225,0.72)', 'rgba(45,110,125,0.7)', 'rgba(12,30,42,0.93)'],
    edge: 'rgba(175,235,240,0.9)',
    glow: 'rgba(160,235,245,0.85)',
    emoji: '🔍',
  },
  {
    ball: ['rgba(255,235,240,0.96)', 'rgba(255,140,170,0.72)', 'rgba(140,35,70,0.7)', 'rgba(42,12,26,0.93)'],
    edge: 'rgba(255,160,190,0.9)',
    glow: 'rgba(255,130,170,0.85)',
    emoji: '🧲',
  },
  {
    ball: ['rgba(255,240,245,0.96)', 'rgba(255,160,190,0.72)', 'rgba(150,45,85,0.7)', 'rgba(45,12,28,0.93)'],
    edge: 'rgba(255,180,205,0.9)',
    glow: 'rgba(255,150,190,0.85)',
    emoji: '🎂',
  },
  {
    ball: ['rgba(245,232,214,0.96)', 'rgba(190,140,90,0.72)', 'rgba(95,60,30,0.7)', 'rgba(30,18,8,0.93)'],
    edge: 'rgba(220,175,120,0.9)',
    glow: 'rgba(205,150,90,0.85)',
    emoji: '💩',
  },
  {
    ball: ['rgba(232,226,255,0.96)', 'rgba(150,125,245,0.72)', 'rgba(62,45,140,0.7)', 'rgba(18,12,42,0.93)'],
    edge: 'rgba(185,165,255,0.9)',
    glow: 'rgba(155,120,255,0.85)',
    emoji: '👁️‍🗨️',
  },
  {
    ball: ['rgba(255,245,220,0.96)', 'rgba(255,195,110,0.72)', 'rgba(150,95,35,0.7)', 'rgba(42,26,10,0.93)'],
    edge: 'rgba(255,215,140,0.9)',
    glow: 'rgba(255,200,110,0.85)',
    emoji: '💫',
  },
] as const;
export const ORB_TYPE_COUNT = ORB_STYLES.length;

export function createFoodTexture(color: number): Texture {
  const size = FOOD_TEXTURE_SIZE;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  const cr = (color >> 16) & 0xff;
  const cg = (color >> 8) & 0xff;
  const cb = color & 0xff;
  const lighten = (amount: number) =>
    `rgb(${Math.round(cr + (255 - cr) * amount)},${Math.round(cg + (255 - cg) * amount)},${Math.round(cb + (255 - cb) * amount)})`;
  const darken = (amount: number) =>
    `rgb(${Math.round(cr * (1 - amount))},${Math.round(cg * (1 - amount))},${Math.round(cb * (1 - amount))})`;

  if (ctx) {
    const half = size / 2;
    const R = half;
    // Dark blue outline disc: defines the outer edge of every pellet and
    // keeps all inner color/glow strictly inside it.
    const outline = ctx.createRadialGradient(half, half, 0, half, half, R);
    outline.addColorStop(0, 'rgba(9,25,56,1)');
    outline.addColorStop(0.96, 'rgba(9,25,56,1)');
    outline.addColorStop(0.985, 'rgba(9,25,56,0.85)');
    outline.addColorStop(1, 'rgba(9,25,56,0)');
    ctx.fillStyle = outline;
    ctx.fillRect(0, 0, size, size);

    // Slither-style glossy bead: shaded sphere lit from the top-left with a
    // bright specular spot and a darker lower-right rim. The pellet's
    // opaque core stays unblurred past 50% of the radius; only the outer rim
    // feathers softly into the dark blue outline.
    const pellet = document.createElement('canvas');
    pellet.width = size;
    pellet.height = size;
    const pctx = pellet.getContext('2d');
    if (pctx) {
      const sphereR = R * 0.9;
      const sx = half - R * 0.2;
      const sy = half - R * 0.22;
      pctx.save();
      pctx.beginPath();
      pctx.arc(half, half, sphereR, 0, Math.PI * 2);
      pctx.clip();
      const sphere = pctx.createRadialGradient(sx, sy, R * 0.04, half + R * 0.04, half + R * 0.06, R * 1.08);
      sphere.addColorStop(0, lighten(0.72));
      sphere.addColorStop(0.3, lighten(0.26));
      sphere.addColorStop(0.6, `rgb(${cr},${cg},${cb})`);
      sphere.addColorStop(0.85, darken(0.28));
      sphere.addColorStop(1, darken(0.5));
      pctx.fillStyle = sphere;
      pctx.fillRect(0, 0, size, size);

      // Glossy top-left highlight + faint bounce light on the lower right.
      const gx = half - R * 0.32;
      const gy = half - R * 0.36;
      const spec = pctx.createRadialGradient(gx, gy, 0, gx, gy, R * 0.34);
      spec.addColorStop(0, 'rgba(255,255,255,0.8)');
      spec.addColorStop(0.35, 'rgba(255,255,255,0.3)');
      spec.addColorStop(1, 'rgba(255,255,255,0)');
      pctx.fillStyle = spec;
      pctx.fillRect(0, 0, size, size);

      const bx = half + R * 0.34;
      const by = half + R * 0.36;
      const bounce = pctx.createRadialGradient(bx, by, 0, bx, by, R * 0.32);
      bounce.addColorStop(0, 'rgba(255,255,255,0.12)');
      bounce.addColorStop(1, 'rgba(255,255,255,0)');
      pctx.fillStyle = bounce;
      pctx.fillRect(0, 0, size, size);
      pctx.restore();

      // Feather the outer colored rim into the outline (destination-in).
      pctx.globalCompositeOperation = 'destination-in';
      const mask = pctx.createRadialGradient(half, half, 0, half, half, sphereR);
      mask.addColorStop(0, 'rgba(0,0,0,1)');
      mask.addColorStop(0.78, 'rgba(0,0,0,1)');
      mask.addColorStop(0.9, 'rgba(0,0,0,0.72)');
      mask.addColorStop(0.97, 'rgba(0,0,0,0.28)');
      mask.addColorStop(1, 'rgba(0,0,0,0)');
      pctx.fillStyle = mask;
      pctx.fillRect(0, 0, size, size);
      ctx.drawImage(pellet, 0, 0);
    }
  }
  return Texture.from(canvas);
}

/** Additive soft halo drawn over each pellet for the twinkle pulse. */
export function createFoodGlintTexture(): Texture {
  const size = FOOD_GLINT_TEXTURE_SIZE;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    const half = size / 2;
    const halo = ctx.createRadialGradient(half, half, 0, half, half, half);
    halo.addColorStop(0, 'rgba(255,255,255,0.65)');
    halo.addColorStop(0.32, 'rgba(255,255,255,0.38)');
    halo.addColorStop(0.62, 'rgba(255,255,255,0.16)');
    halo.addColorStop(0.85, 'rgba(255,255,255,0.04)');
    halo.addColorStop(1, 'rgba(255,255,255,0)');
    ctx.fillStyle = halo;
    ctx.fillRect(0, 0, size, size);
  }
  return Texture.from(canvas);
}

export function createOrbTexture(type: number): Texture {
  const style = ORB_STYLES[type] ?? ORB_STYLES[0];
  const size = ORB_TEXTURE_SIZE;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    const c = size / 2;
    ctx.save();
    ctx.clearRect(0, 0, size, size);
    // Only the picture flies — no coloured circle/ball behind it. Bomb keeps
    // its baked glow (exception); speed/slow use the pulsing glow sprite.
    ctx.globalAlpha = 1;
    ctx.fillStyle = '#ffffff';
    if (type === 0) {
      ctx.shadowColor = style.glow;
      ctx.shadowBlur = Math.round(ORB_EMOJI_FONT_PX * 0.21);
    }
    ctx.font = `${type === 2 ? Math.round(ORB_EMOJI_FONT_PX * 0.8) : ORB_EMOJI_FONT_PX}px "Segoe UI Emoji","Apple Color Emoji","Noto Color Emoji",sans-serif`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(style.emoji, c, c + 4);
    ctx.restore();
  }
  return Texture.from(canvas);
}

export function createOrbGlowTexture(type: number): Texture {
  const style = ORB_STYLES[type] ?? ORB_STYLES[0];
  const size = ORB_TEXTURE_SIZE;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    const c = size / 2;
    const glowColor = (alpha: number) => style.glow.replace(/[\d.]+\)$/, `${alpha})`);
    // Soft circular halo with no emoji silhouette: just a lamp-like glow
    // behind the picture (its brightness flickers in animateOrbs).
    const halo = ctx.createRadialGradient(c, c, 0, c, c, c);
    halo.addColorStop(0, glowColor(0.95));
    halo.addColorStop(0.24, glowColor(0.72));
    halo.addColorStop(0.48, glowColor(0.34));
    halo.addColorStop(0.72, glowColor(0.1));
    halo.addColorStop(1, glowColor(0));
    ctx.fillStyle = halo;
    ctx.fillRect(0, 0, size, size);
  }
  return Texture.from(canvas);
}

export async function loadEmoteTextures(): Promise<Texture[]> {
  const load = async (key: string): Promise<Texture> => {
    try {
      const img = new Image();
      img.src = `/emotes/${key}.png`;
      await img.decode();
      return Texture.from(img);
    } catch {
      // Fallback if a PNG is missing so emotes still work as plain digits.
      const canvas = document.createElement('canvas');
      canvas.width = 72;
      canvas.height = 72;
      const ctx = canvas.getContext('2d');
      if (ctx) {
        ctx.fillStyle = '#ffffff';
        ctx.font = 'bold 52px sans-serif';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillText(key, 36, 38);
      }
      return Texture.from(canvas);
    }
  };
  return Promise.all(EMOTE_TEXTURE_FILES.map((key) => load(key)));
}
