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
	// PlayerMotion is a human snake's head driven by the real moveSnake:
	// the client's tick predictor must reproduce it (protocol v23 replays
	// unacknowledged ticks with it).
	PlayerMotion sharedMotion `json:"playerMotion"`
	// PlayerMotionDrain boosts at low mass until the boost runs out.
	PlayerMotionDrain sharedMotion `json:"playerMotionDrain"`
	// Boost drain curve above the minimum boost mass (snake.go).
	BoostDrainMidMass       float64 `json:"boostDrainMidMass"`
	BoostDrainHighMass      float64 `json:"boostDrainHighMass"`
	BoostDrainMidRate       float64 `json:"boostDrainMidRate"`
	BoostDrainMinRate       float64 `json:"boostDrainMinRate"`
	BoostDrainMaxMassPerSec float64 `json:"boostDrainMaxMassPerSec"`
}

type sharedMotionState struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Angle   float64 `json:"angle"`
	TurnVel float64 `json:"turnVel"`
	Speed   float64 `json:"speed"`
	Mass    float64 `json:"mass"`
}

type sharedMotionTick struct {
	Steer       float64           `json:"steer"`
	Boost       bool              `json:"boost,omitempty"` // requested, not necessarily active
	Slowed      bool              `json:"slowed,omitempty"`
	SpeedFactor float64           `json:"speedFactor"`
	After       sharedMotionState `json:"after"`
}

type sharedMotion struct {
	TickRate   int                `json:"tickRate"`
	BaseSpeed  float64            `json:"baseSpeed"`
	BoostSpeed float64            `json:"boostSpeed"`
	TurnRate   float64            `json:"turnRate"`
	MinBoost   float64            `json:"minBoostMass"`
	BoostDrain float64            `json:"boostDrain"`
	Start      sharedMotionState  `json:"start"`
	Ticks      []sharedMotionTick `json:"ticks"`
}

// buildPlayerMotion steps one human snake through sharp turns, boost, the
// RMB slow and a speed bonus with the server's own moveSnake.
func buildPlayerMotion(mass float64, boost func(i int) bool) sharedMotion {
	cfg := DefaultConfig()
	a := NewArena(cfg, nil)
	s := a.newSnake(1, "m", 0, false, Vec2{X: 100, Y: -50}, 0.3, mass)
	s.Mass = mass // newSnake raises it to the start mass
	dt := 1.0 / float64(cfg.TickRate)
	state := func() sharedMotionState {
		return sharedMotionState{s.Head.X, s.Head.Y, s.Angle, s.TurnVel, s.Speed, s.Mass}
	}
	m := sharedMotion{
		TickRate: cfg.TickRate, BaseSpeed: cfg.BaseSpeed, BoostSpeed: cfg.BoostSpeed, TurnRate: cfg.TurnRate,
		MinBoost: cfg.MinBoostMass, BoostDrain: cfg.BoostDrain,
		Start: state(),
	}
	a.tick = 1000
	s.StopUntil = 1075 // slowed through tick 1075
	s.SpeedBonusUntil, s.SpeedBonusKind = 1100, orbSpeedBonusKindUp
	for i := 0; i < 120; i++ {
		a.tick++
		steer := 0.3
		switch {
		case i >= 10 && i < 30:
			steer = 3.0 // sharp turn
		case i >= 30 && i < 50:
			steer = 5.5 // and back across zero
		case i >= 50:
			steer = 0.3 + float64(i%17)*0.4
		}
		s.TargetAngle = steer
		s.Boost = boost(i)
		a.moveSnake(s, dt)
		m.Ticks = append(m.Ticks, sharedMotionTick{
			Steer: steer, Boost: s.Boost, Slowed: a.snakeSlowed(s),
			SpeedFactor: a.snakeSpeedFactor(s), After: state(),
		})
	}
	return m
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

		BoostDrainMidMass:       boostDrainMidMass,
		BoostDrainHighMass:      boostDrainHighMass,
		BoostDrainMidRate:       boostDrainMidRate,
		BoostDrainMinRate:       boostDrainMinRate,
		BoostDrainMaxMassPerSec: boostDrainMaxMassPerSec,
		RadiusBase:              cfg.RadiusBase,
		RadiusScale:             cfg.RadiusScale,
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
			"headOnLarger":  int(protocol.DeathCauseHeadOnLarger),
		},
	}
	c.PlayerMotion = buildPlayerMotion(200, func(i int) bool { return i >= 20 && i < 60 || i >= 95 })
	c.PlayerMotionDrain = buildPlayerMotion(cfg.MinBoostMass+1.5, func(int) bool { return true })
	last := c.PlayerMotionDrain.Ticks[len(c.PlayerMotionDrain.Ticks)-1]
	if last.After.Mass != cfg.MinBoostMass {
		panic("the drain fixture must run out of boost mass")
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
