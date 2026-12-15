package game

import (
	"math"
	"testing"
)

func TestGrowthSmoothsTailWithoutBackwardsExtrapolation(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "grow", 0, false, Vec2{}, 0, 30)
	for i := 0; i < 60; i++ {
		a.moveSnake(s, 1.0/30.0)
	}
	bodyBefore := s.BodyLen
	tailBefore := s.Segments[len(s.Segments)-1]
	headBefore := s.Head

	// A huge mass gain must grow the body gradually, not jump to the new
	// target length in one tick.
	s.Mass = 400
	a.moveSnake(s, 1.0/30.0)
	gain := s.BodyLen - bodyBefore
	if gain <= 0 {
		t.Fatalf("body did not start growing: before=%v after=%v", bodyBefore, s.BodyLen)
	}
	if gain > tailGrowMaxSpeed/30.0+1e-6 {
		t.Fatalf("one-tick growth = %v, want <= %v", gain, tailGrowMaxSpeed/30.0)
	}
	target := a.bodyLengthForMass(s.Mass)
	if math.Abs(s.BodyLen-target) < 1 {
		t.Fatalf("body snapped to target %v", target)
	}
	tailAfter := s.Segments[len(s.Segments)-1]
	moved := math.Hypot(tailAfter.X-tailBefore.X, tailAfter.Y-tailBefore.Y)
	if moved > tailGrowMaxSpeed/30.0+1e-6 {
		t.Fatalf("tail jumped %v in one tick (head moved %v)", moved, math.Hypot(s.Head.X-headBefore.X, s.Head.Y-headBefore.Y))
	}

	// With almost no stored trail, the tail must stay anchored at the oldest
	// known trail point instead of being extrapolated straight behind it.
	a2 := NewArena(testConfig(), nil)
	s2 := a2.newSnake(2, "short", 0, false, Vec2{X: 100, Y: 0}, 0, 30)
	s2.Trail = []Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}}
	s2.Mass = 400
	a2.moveSnake(s2, 1.0/30.0)
	oldest := s2.Trail[0]
	if s2.Segments[len(s2.Segments)-1] != oldest {
		t.Fatalf("tail = %+v, want pinned at oldest trail point %+v", s2.Segments[len(s2.Segments)-1], oldest)
	}
	for i := 1; i < len(s2.Segments); i++ {
		p := s2.Segments[i]
		if p.X < oldest.X-1e-9 || p.Y < oldest.Y-1e-9 {
			t.Fatalf("segment %d = %+v extrapolated past oldest trail point %+v", i, p, oldest)
		}
	}
}

func TestBotTurnAndBoostAreSmoothed(t *testing.T) {
	vel := 0.0
	ang := 0.0
	dt := 1.0 / 30.0
	for i := 0; i < 6; i++ {
		ang = turnTowardBot(ang, math.Pi, &vel, 6.5, dt)
	}
	raw := 6.5 * dt * 6
	turned := math.Abs(angleDelta(0, ang))
	if turned <= 0 {
		t.Fatal("bot did not start turning")
	}
	if turned >= raw {
		t.Fatalf("bot turned at full rate immediately (%v >= %v)", turned, raw)
	}
	if math.Abs(vel) > 6.5+1e-9 {
		t.Fatalf("bot turn velocity = %v exceeds max", vel)
	}
	for i := 0; i < 90; i++ {
		ang = turnTowardBot(ang, math.Pi, &vel, 6.5, dt)
	}
	if math.Abs(angleDelta(ang, math.Pi)) > 0.05 {
		t.Fatalf("bot did not converge to target heading: %v", ang)
	}

	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 100)
	b := &Bot{ID: 1, HasWant: true, WantAngle: math.Pi, WantBoost: true}
	a.tick = 100
	a.applyBotControl(b, s, dt)
	if step := math.Abs(angleDelta(0, s.TargetAngle)); step > botSteerMaxRate*dt+1e-9 {
		t.Fatalf("target angle jumped by %v in one tick", step)
	}
	if !s.Boost {
		t.Fatal("boost request was not applied")
	}
	// A flipped boost request is held for a while to avoid speed flicker.
	b.WantBoost = false
	a.tick++
	a.applyBotControl(b, s, dt)
	if !s.Boost {
		t.Fatal("boost flipped off immediately despite hold window")
	}
	a.tick = b.BoostLockUntil
	a.applyBotControl(b, s, dt)
	if s.Boost {
		t.Fatal("boost stayed on after hold window and false request")
	}
}
