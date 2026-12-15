package game

// Skin colours mirrored from client/src/game/config.ts. Food dropped by a
// snake (boost crumbs and corpse pellets) is encoded as 2*skin + part, where
// part 0 is the primary colour and part 1 the striped accent colour.
type skinPaletteDef struct {
	color   uint32
	accent  uint32
	striped bool
}

var skinPalettes = [SkinCount]skinPaletteDef{
	{color: 0xff4d6d}, // Coral
	{color: 0xff8a3d}, // Sunset
	{color: 0xffd166}, // Honey
	{color: 0x7bd88f}, // Lime
	{color: 0x4dd6c8}, // Aqua
	{color: 0x4da3ff}, // Sky
	{color: 0x8b7bff}, // Indigo
	{color: 0xd76bff}, // Neon
	{color: 0xff6bc1}, // Rose
	{color: 0x9aa7ff}, // Lavender
	{color: 0x39ff88}, // Matrix
	{color: 0xe8f1ff}, // Ice
	{color: 0xff4055, accent: 0xf2f4f8, striped: true}, // Candy Cane
	{color: 0x2f8fff, accent: 0xeaf6ff, striped: true}, // Ocean
	{color: 0xffd84a, accent: 0x1b1824, striped: true}, // Wasp
	{color: 0xff7a2f, accent: 0x2a1710, striped: true}, // Ember
	{color: 0xff6bc1, accent: 0x4dd6c8, striped: true}, // Bubblegum
	{color: 0x9b7bff, accent: 0x5fffe0, striped: true}, // Vapor
	{color: 0x3ddc97, accent: 0xf3f6ef, striped: true}, // Mint Chip
	{color: 0x6b4dff, accent: 0xffe066, striped: true}, // Galaxy
}

// Keep in sync with MIN_CORPSE_LUMA in client/src/game/config.ts.
const minFoodColorLuma = 70.0

func foodColorLuma(color uint32) float64 {
	r := float64((color >> 16) & 0xff)
	g := float64((color >> 8) & 0xff)
	b := float64(color & 0xff)
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// skinFoodPartMask returns which parts of a skin's palette may be dropped as
// food: bit 0 = primary colour, bit 1 = accent colour. Very dark colours
// (black / dark blue accents) are excluded.
func skinFoodPartMask(skin uint8) uint8 {
	p := skinPalettes[int(skin%SkinCount)]
	var mask uint8
	if foodColorLuma(p.color) >= minFoodColorLuma {
		mask |= 1
	}
	if p.striped && foodColorLuma(p.accent) >= minFoodColorLuma {
		mask |= 2
	}
	if mask == 0 {
		mask = 1
	}
	return mask
}

// randomSkinFoodColor picks one of the bright palette colours for a pellet
// encoded as 2*skin + part. Multi-colour skins therefore leave a random mix
// of their bright colours, while dark colours are never emitted.
func (a *Arena) randomSkinFoodColor(skin uint8) uint8 {
	base := uint8(skin%SkinCount) * 2
	switch skinFoodPartMask(skin) {
	case 3:
		return base + uint8(a.rng.Intn(2))
	default:
		return base
	}
}
