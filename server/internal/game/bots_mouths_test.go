package game

import (
	"math"
	"math/rand"
	"testing"
)

func TestNearestMouthThreatDetectsWarningAndActive(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, a.cfg.StartMass)

	for _, state := range []uint8{mouthStateWarning, mouthStateActive} {
		a.mouths = []*Mouth{{ID: 1, Pos: Vec2{X: 150, Y: 0}, State: state}}
		threat, ok := a.nearestMouthThreat(s, 150, 50)
		if !ok || math.Abs(threat.X-150) > 1e-9 || math.Abs(threat.Y) > 1e-9 {
			t.Fatalf("state %d: threat = %+v ok=%v, want mouth at (150,0)", state, threat, ok)
		}
	}

	// A mouth well behind the look-ahead path is not a threat.
	a.mouths = []*Mouth{{ID: 2, Pos: Vec2{X: -300, Y: 0}, State: mouthStateActive}}
	if threat, ok := a.nearestMouthThreat(s, 80, 50); ok {
		t.Fatalf("behind mouth reported as threat: %+v", threat)
	}
}

func TestOrdinaryBotsCanMissOrAvoidMouthThreat(t *testing.T) {
	for _, d := range []BotDifficulty{BotMedium, BotSmart, BotPro} {
		if chance := botMouthAvoidChance(d); chance <= 0 || chance >= 1 {
			t.Fatalf("%s mouth avoidance chance = %v, want 0..1 (can still die)", d, chance)
		}
	}
	if chance := botMouthAvoidChance(BotSuper); chance != 1 {
		t.Fatalf("super mouth avoidance chance = %v, want 1", chance)
	}

	findSeed := func(d BotDifficulty, notice bool) int64 {
		for seed := int64(0); seed < 10000; seed++ {
			r := rand.New(rand.NewSource(seed))
			if (r.Float64() < botMouthAvoidChance(d)) == notice {
				return seed
			}
		}
		t.Fatalf("no seed for %s notice=%v", d, notice)
		return 0
	}

	setup := func(seed int64, d BotDifficulty) (*Arena, *Bot, *Snake) {
		a := NewArena(testConfig(), nil)
		a.mouths = []*Mouth{{ID: 1, Pos: Vec2{X: 140, Y: 0}, State: mouthStateActive}}
		s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, a.cfg.StartMass)
		b := &Bot{ID: 1, Difficulty: d}
		a.rng = rand.New(rand.NewSource(seed))
		return a, b, s
	}

	const lookAhead, margin = 150.0, 50.0
	missA, missB, missS := setup(findSeed(BotMedium, false), BotMedium)
	if missA.botTryAvoidMouth(missB, missS, lookAhead, margin, smartEscapeOffsets[:]) {
		t.Fatal("ordinary bot avoided mouth despite losing its notice roll (no dying chance)")
	}

	hitA, hitB, hitS := setup(findSeed(BotMedium, true), BotMedium)
	if !hitA.botTryAvoidMouth(hitB, hitS, lookAhead, margin, smartEscapeOffsets[:]) {
		t.Fatal("bot that noticed the mouth did not try to avoid it")
	}
	if !hitB.HasWant || hitB.WantBoost {
		t.Fatalf("avoidance want: has=%v boost=%v, want aimed escape without boost", hitB.HasWant, hitB.WantBoost)
	}
	if math.Cos(hitB.WantAngle) >= -0.2 {
		t.Fatalf("avoidance angle cos=%v, want steering away from mouth at +X", math.Cos(hitB.WantAngle))
	}
}

func TestSuperBotPlannerAvoidsMouths(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "Super", 0, true, Vec2{}, 0, a.cfg.StartMass)
	s.Speed = a.cfg.BaseSpeed
	a.mouths = []*Mouth{{ID: 1, Pos: Vec2{X: 180, Y: 0}, State: mouthStateWarning}}

	a.collectSuperObstacles(s)
	found := false
	for _, ob := range a.superDynamic {
		if math.Abs(ob.x-180) < 1e-9 && math.Abs(ob.y) < 1e-9 {
			found = true
		}
	}
	if !found {
		t.Fatal("super planner did not collect mouth obstacle")
	}
	if straight := a.evalSuperPath(s, 0, a.cfg.BaseSpeed); !straight.collision {
		t.Fatal("straight super-bot path into mouth was not flagged as collision")
	}

	b := &Bot{ID: 1, Difficulty: BotSuper}
	a.superSteer(b, s, 0, false)
	if !b.HasWant {
		t.Fatal("super bot did not produce steering after mouth avoidance")
	}
	if math.Abs(angleDelta(b.WantAngle, 0)) < 0.15 {
		t.Fatalf("super bot kept heading %v toward mouth", b.WantAngle)
	}
	a.collectSuperObstacles(s)
	if ev := a.evalSuperPath(s, b.WantAngle, a.cfg.BaseSpeed); ev.collision {
		t.Fatalf("super bot chose colliding path %v", b.WantAngle)
	}
}
