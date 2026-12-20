package game

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"leasy/server/internal/protocol"
)

// Gameplay constants and formulas the browser client duplicates. The Go side
// writes protocol/fixtures/constants.json and client/tests/constants.test.ts
// checks client/src/net/constants.ts (and the skin palette) against it.
//
// Regenerate: UPDATE_FIXTURES=1 go test ./internal/game -run SharedConstants

type sharedSkin struct {
	Color  uint32 `json:"color"`
	Accent uint32 `json:"accent,omitempty"`
}

type sharedSample struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

type sharedConstants struct {
	MaxBodyRadius     float64        `json:"maxBodyRadius"`
	OrbRadius         float64        `json:"orbRadius"`
	OrbSpeedMax       float64        `json:"orbSpeedMax"`
	OrbMagnetRadius   float64        `json:"orbMagnetRadius"`
	TurnResponse      float64        `json:"turnResponse"`
	TurnMaxAccel      float64        `json:"turnMaxAccel"`
	TailGrowRate      float64        `json:"tailGrowRate"`
	TailShrinkRate    float64        `json:"tailShrinkRate"`
	TailGrowMaxSpeed  float64        `json:"tailGrowMaxSpeed"`
	SpeedResponseRate float64        `json:"speedResponseRate"`
	EatMouthFactor    float64        `json:"eatMouthFactor"`
	MinFoodColorLuma  float64        `json:"minFoodColorLuma"`
	ViewHalfDiag      float64        `json:"viewHalfDiag"`
	CameraZoomRate    float64        `json:"cameraZoomRate"`
	RadiusBase        float64        `json:"radiusBase"`
	RadiusScale       float64        `json:"radiusScale"`
	SnakeRadius       []sharedSample `json:"snakeRadius"`
	FoodRadius        []sharedSample `json:"foodRadius"`
	Skins             []sharedSkin   `json:"skins"`
	// Orb bonus durations in seconds, orb type ids and death causes: the
	// client's timers, pickup effects and death screen key off them.
	OrbDurations map[string]float64 `json:"orbDurations"`
	OrbTypes     map[string]int     `json:"orbTypes"`
	DeathCauses  map[string]int     `json:"deathCauses"`
}

func buildSharedConstants() sharedConstants {
	cfg := DefaultConfig()
	c := sharedConstants{
		MaxBodyRadius:     maxBodyRadius,
		OrbRadius:         orbRadius,
		OrbSpeedMax:       orbSpeedMax,
		OrbMagnetRadius:   orbMagnetRadius,
		TurnResponse:      playerTurnResponse,
		TurnMaxAccel:      playerTurnMaxAccel,
		TailGrowRate:      tailGrowRate,
		TailShrinkRate:    tailShrinkRate,
		TailGrowMaxSpeed:  tailGrowMaxSpeed,
		SpeedResponseRate: speedResponseRate,
		EatMouthFactor:    eatMouthFactor,
		MinFoodColorLuma:  minFoodColorLuma,
		ViewHalfDiag:      viewHalfDiag,
		CameraZoomRate:    cameraZoomRate,
		RadiusBase:        cfg.RadiusBase,
		RadiusScale:       cfg.RadiusScale,
		OrbDurations: map[string]float64{
			"speed":         orbSpeedBonusSeconds,
			"invis":         orbInvisSeconds,
			"zoom":          orbZoomSeconds,
			"antiZoom":      orbAntiZoomSeconds,
			"invert":        orbInvertSeconds,
			"magnet":        orbMagnetSeconds,
			"reverseFreeze": orbReverseFreezeSecs,
		},
		OrbTypes: map[string]int{
			"bomb": int(OrbTypeBomb), "speed": int(OrbTypeSpeed), "slow": int(OrbTypeSlow),
			"reverse": int(OrbTypeReverse), "invis": int(OrbTypeInvis), "zoom": int(OrbTypeZoom),
			"magnet": int(OrbTypeMagnet), "cake": int(OrbTypeCake), "poop": int(OrbTypePoop),
			"antiZoom": int(OrbTypeAntiZoom), "invert": int(OrbTypeInvert),
		},
		DeathCauses: map[string]int{
			"none":          int(protocol.DeathCauseNone),
			"headOnSmaller": int(protocol.DeathCauseHeadOnSmaller),
			"headOnEqual":   int(protocol.DeathCauseHeadOnEqual),
			"mouth":         int(protocol.DeathCauseMouth),
		},
	}
	for _, m := range []float64{-5, 0, 10, 30, 250, 1000, 5000, 40000} {
		c.SnakeRadius = append(c.SnakeRadius, sharedSample{m, round6(radiusForMass(cfg, m))})
	}
	for _, v := range []float64{0, 0.05, 0.1, 0.5, 1, 3, 5, 10} {
		c.FoodRadius = append(c.FoodRadius, sharedSample{v, round6(foodRadiusForValue(v))})
	}
	for _, p := range skinPalettes {
		s := sharedSkin{Color: p.color}
		if p.striped {
			s.Accent = p.accent
		}
		c.Skins = append(c.Skins, s)
	}
	return c
}

func TestSharedConstants(t *testing.T) {
	path := filepath.Join("..", "..", "..", "protocol", "fixtures", "constants.json")
	raw, _ := json.MarshalIndent(buildSharedConstants(), "", "  ")
	raw = append(raw, '\n')
	if os.Getenv("UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing constants fixture (run with UPDATE_FIXTURES=1): %v", err)
	}
	if !bytes.Equal(committed, raw) {
		t.Fatal("shared constants changed: regenerate (UPDATE_FIXTURES=1) and update client/src/net/constants.ts")
	}
}
