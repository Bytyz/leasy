package game

import (
	"math"
	"testing"
)

func TestSpinMetricsRecognizeTightLoop(t *testing.T) {
	const (
		omega = 4.0
		dt    = 1.0 / spinSampleHz
		count = int(spinWindowSeconds * spinSampleHz)
	)
	for _, loopRadius := range []float64{45, 90, 150} {
		circle := make([]spinSample, count)
		for i := 0; i < count; i++ {
			angle := omega * float64(i) * dt
			circle[i] = spinSample{
				pos:   Vec2{X: loopRadius * math.Cos(angle), Y: loopRadius * math.Sin(angle)},
				angle: normalizeAngle(angle),
			}
		}
		metrics := spinMetricsFor(circle, radiusForMass(testConfig(), testConfig().StartMass))
		if !metrics.spinning() {
			t.Fatalf("circle r=%.0f not detected as spinning: %+v", loopRadius, metrics)
		}
	}

	// A wide slow circle (like a boosted snake) still counts as spinning.
	wide := make([]spinSample, count)
	const wideOmega = 2.0
	for i := range wide {
		angle := wideOmega * float64(i) * dt
		wide[i] = spinSample{
			pos:   Vec2{X: 160 * math.Cos(angle), Y: 160 * math.Sin(angle)},
			angle: normalizeAngle(angle),
		}
	}
	if got := spinMetricsFor(wide, 13); !got.spinning() {
		t.Fatalf("wide circle not detected as spinning: %+v", got)
	}

	straight := make([]spinSample, count)
	for i := range straight {
		x := 180 * float64(i) * dt
		straight[i] = spinSample{pos: Vec2{X: x, Y: 0}, angle: 0}
	}
	if got := spinMetricsFor(straight, 13); got.spinning() {
		t.Fatalf("straight movement detected as spinning: %+v", got)
	}

	zigzag := make([]spinSample, count)
	for i := range zigzag {
		angle := math.Sin(float64(i)*0.9) * 1.2
		x := 180 * float64(i) * dt
		zigzag[i] = spinSample{
			pos:   Vec2{X: x, Y: 80 * math.Sin(float64(i)*0.9)},
			angle: normalizeAngle(angle),
		}
	}
	if got := spinMetricsFor(zigzag, 13); got.spinning() {
		t.Fatalf("zigzag detected as spinning: %+v", got)
	}
}

func TestSpinnerMouthRelocatesToSpinnerAfterFiveSeconds(t *testing.T) {
	cfg := testConfig()
	cfg.TickRate = 30
	cfg.Bots = 0
	cfg.ArenaRadius = 16000
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	a.arenaRadius = cfg.ArenaRadius
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	a.rebuildOrder()
	a.mouths = []*Mouth{{
		ID: 1, Pos: Vec2{X: 5000, Y: 0},
		State: mouthStateActive, Until: 100000,
	}}

	advance := func(until int) {
		t.Helper()
		for i := int(a.tick) + 1; i <= until; i++ {
			a.tick = uint64(i)
			angle := 4.0 * float64(i) / float64(cfg.TickRate)
			s.Angle = normalizeAngle(angle)
			s.Head = Vec2{X: 45 * math.Cos(angle), Y: 45 * math.Sin(angle)}
			a.updateSpinTracking()
			a.updateMouths()
		}
	}
	advance(cfg.TickRate * 4)
	if a.mouths[0].Pos != (Vec2{X: 5000, Y: 0}) || a.mouths[0].State != mouthStateActive {
		t.Fatalf("mouth moved before 5s of spinning: %+v", a.mouths[0])
	}
	advance(cfg.TickRate * 6)
	m := a.mouths[0]
	if m.State != mouthStateWarning {
		t.Fatalf("spinner mouth state = %d, want warning", m.State)
	}
	if dist := math.Hypot(m.Pos.X, m.Pos.Y); math.Abs(dist-45) > 1 {
		t.Fatalf("spinner mouth at distance %.1f from loop center, want on the loop (~45)", dist)
	}
	if warningTicks := m.Until - m.PhaseTick; warningTicks != uint64(cfg.TickRate*mouthWarningSeconds) {
		t.Fatalf("spinner mouth warning ticks = %d, want %d", warningTicks, cfg.TickRate*mouthWarningSeconds)
	}
	// The relocated mouth then lives the ordinary 15..30 second active life.
	advance(int(m.Until))
	m = a.mouths[0]
	if m.State != mouthStateActive {
		t.Fatalf("spinner mouth state after warning = %d, want active", m.State)
	}
	lifeTicks := m.Until - a.tick
	if lifeTicks < uint64(cfg.TickRate*mouthLifeMinSeconds) ||
		lifeTicks > uint64(cfg.TickRate*mouthLifeMaxSeconds) {
		t.Fatalf("spinner mouth active life = %d ticks, want %d..%d",
			lifeTicks, cfg.TickRate*mouthLifeMinSeconds, cfg.TickRate*mouthLifeMaxSeconds)
	}
}

func TestSpinnerMouthSkipsFakeMouths(t *testing.T) {
	cfg := testConfig()
	cfg.TickRate = 30
	cfg.Bots = 0
	cfg.ArenaRadius = 16000
	a := NewArena(cfg, nil)
	a.arenaRadius = cfg.ArenaRadius
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	s.Head = Vec2{}
	a.rebuildOrder()
	a.tick = 150
	s.spinActive = true
	s.spinSince = 0
	fakePos := Vec2{X: 100, Y: 0}
	fake := &Mouth{ID: 1, Pos: fakePos, State: mouthStateWarning, Until: a.tick + 150, Fake: true}
	real := &Mouth{ID: 2, Pos: Vec2{X: 5000, Y: 0}, State: mouthStateActive, Until: 100000}
	a.mouths = []*Mouth{fake, real}
	a.ensureSpinnerMouths()
	if a.mouths[0].ID != 1 || a.mouths[0].Pos != fakePos || a.mouths[0].State != mouthStateWarning {
		t.Fatalf("fake mouth changed: %+v", a.mouths[0])
	}
	if a.mouths[1].ID == 2 || a.mouths[1].Pos != s.Head || a.mouths[1].State != mouthStateWarning {
		t.Fatalf("real mouth was not relocated to spinner: %+v", a.mouths[1])
	}
}

func TestSpinnerMouthNotRelocatedWhenMouthNearby(t *testing.T) {
	cfg := testConfig()
	cfg.TickRate = 30
	cfg.Bots = 0
	a := NewArena(cfg, nil)
	a.arenaRadius = cfg.ArenaRadius
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	a.rebuildOrder()
	nearPos := Vec2{X: 300, Y: 0}
	a.mouths = []*Mouth{{
		ID: 1, Pos: nearPos,
		State: mouthStateActive, Until: 100000,
	}}
	for i := 1; i <= cfg.TickRate*6; i++ {
		a.tick = uint64(i)
		angle := 4.0 * float64(i) / float64(cfg.TickRate)
		s.Angle = normalizeAngle(angle)
		s.Head = Vec2{X: 45 * math.Cos(angle), Y: 45 * math.Sin(angle)}
		a.updateSpinTracking()
		a.updateMouths()
	}
	if a.mouths[0].Pos != nearPos || a.mouths[0].State != mouthStateActive {
		t.Fatalf("nearby mouth was relocated for spinner: %+v", a.mouths[0])
	}
}
