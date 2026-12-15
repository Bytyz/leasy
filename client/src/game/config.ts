export const SKIN_COLORS = [
  0xff4d6d, 0xff8a3d, 0xffd166, 0x7bd88f, 0x4dd6c8, 0x4da3ff,
  0x8b7bff, 0xd76bff, 0xff6bc1, 0x9aa7ff, 0x39ff88, 0xe8f1ff,
];

export const FOOD_COLORS = [
  0x69f0ae, 0x40c4ff, 0xffd740, 0xff8a80,
  0xb388ff, 0x84ffff, 0xff80ab, 0xfff59d,
];

export const SKIN_NAMES = [
  'Coral', 'Sunset', 'Honey', 'Lime', 'Aqua', 'Sky',
  'Indigo', 'Neon', 'Rose', 'Lavender', 'Matrix', 'Ice',
];

export function cssColor(color: number): string {
  return `#${color.toString(16).padStart(6, '0')}`;
}
