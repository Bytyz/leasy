export interface SkinDef {
  name: string;
  /** Main body / bead colour. */
  color: number;
  /** Optional alternating band colour; presence makes the skin striped. */
  accent?: number;
  /** Band length in body radii (each colour). */
  bandWidth?: number;
}

export const SKINS: SkinDef[] = [
  { name: 'Coral', color: 0xff4d6d },
  { name: 'Sunset', color: 0xff8a3d },
  { name: 'Honey', color: 0xffd166 },
  { name: 'Lime', color: 0x7bd88f },
  { name: 'Aqua', color: 0x4dd6c8 },
  { name: 'Sky', color: 0x4da3ff },
  { name: 'Indigo', color: 0x8b7bff },
  { name: 'Neon', color: 0xd76bff },
  { name: 'Rose', color: 0xff6bc1 },
  { name: 'Lavender', color: 0x9aa7ff },
  { name: 'Matrix', color: 0x39ff88 },
  { name: 'Ice', color: 0xe8f1ff },
  // Striped / multi-colour segment skins.
  { name: 'Candy Cane', color: 0xff4055, accent: 0xf2f4f8, bandWidth: 2.2 },
  { name: 'Ocean', color: 0x2f8fff, accent: 0xeaf6ff, bandWidth: 2.6 },
  { name: 'Wasp', color: 0xffd84a, accent: 0x1b1824, bandWidth: 1.9 },
  { name: 'Ember', color: 0xff7a2f, accent: 0x2a1710, bandWidth: 1.8 },
  { name: 'Bubblegum', color: 0xff6bc1, accent: 0x4dd6c8, bandWidth: 2.2 },
  { name: 'Vapor', color: 0x9b7bff, accent: 0x5fffe0, bandWidth: 2.0 },
  { name: 'Mint Chip', color: 0x3ddc97, accent: 0xf3f6ef, bandWidth: 2.8 },
  { name: 'Galaxy', color: 0x6b4dff, accent: 0xffe066, bandWidth: 1.7 },
];

export const SKIN_COLORS = SKINS.map((skin) => skin.color);
export const SKIN_NAMES = SKINS.map((skin) => skin.name);

export function skinIndexAt(skin: number): number {
  return ((Math.trunc(skin) % SKINS.length) + SKINS.length) % SKINS.length;
}

export function skinAt(skin: number): SkinDef {
  return SKINS[skinIndexAt(skin)];
}

export const FOOD_COLORS = [
  0x69f0ae, 0x40c4ff, 0xffd740, 0xff8a80,
  0xb388ff, 0x84ffff, 0xff80ab, 0xfff59d,
];

export function cssColor(color: number): string {
  return `#${color.toString(16).padStart(6, '0')}`;
}
