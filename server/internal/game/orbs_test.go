package game

import (
	"math"
	"testing"

	"leasy/server/internal/protocol"
)

func TestOrbTargetCountAndSpawning(t *testing.T) {
	a := NewArena(testConfig(), nil)
	if got := a.targetOrbCount(); got != 0 {
		t.Fatalf("target orbs with no humans = %d, want 0", got)
	}
	conn1, conn2, conn3 := &fakeConn{}, &fakeConn{}, &fakeConn{}
	joinPlayer(a, 1, 0, conn1)
	if got := a.targetOrbCount(); got != 1 {
		t.Fatalf("target orbs with 1 human = %d, want 1", got)
	}
	joinPlayer(a, 2, 0, conn2)
	joinPlayer(a, 3, 0, conn3)
	if got := a.targetOrbCount(); got != 3 {
		t.Fatalf("target orbs with 3 snakes = %d, want 3", got)
	}
	// Every alive snake, including bots, adds one orb.
	a.bots[500] = &Bot{ID: 500}
	a.snakes[500] = a.newSnake(500, "bot", 0, true, Vec2{X: 400, Y: 0}, 0, 30)
	if got := a.targetOrbCount(); got != 4 {
		t.Fatalf("target orbs with 3 humans + 1 bot = %d, want 4", got)
	}
	a.bots[501] = &Bot{ID: 501}
	a.snakes[501] = a.newSnake(501, "bot2", 0, true, Vec2{X: 800, Y: 0}, 0, 30)
	if got := a.targetOrbCount(); got != 5 {
		t.Fatalf("target orbs with 3 humans + 2 bots = %d, want 5", got)
	}
	a.orbs = nil
	a.snakes[500] = nil
	a.snakes[501] = nil
	a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	if len(a.orbs) != 3 {
		t.Fatalf("spawned orbs = %d, want 3", len(a.orbs))
	}
	for _, o := range a.orbs {
		if !o.Alive || o.Type >= orbTypeCount {
			t.Fatalf("unexpected orb: %+v", o)
		}
		speed := math.Hypot(o.Vel.X, o.Vel.Y)
		if speed < orbSpeedMin-1e-6 || speed > orbSpeedMax+1e-6 {
			t.Fatalf("orb speed = %v, want %v..%v", speed, orbSpeedMin, orbSpeedMax)
		}
	}
	// Orbs stay inside the playable circle while moving and bouncing.
	for i := 0; i < 600; i++ {
		a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	}
	limit := a.arenaRadius + 1e-6
	for _, o := range a.orbs {
		if d := math.Hypot(o.Pos.X, o.Pos.Y); d > limit {
			t.Fatalf("orb escaped arena: dist=%v limit=%v", d, limit)
		}
	}
}

func TestBombExplosionKillsNeighbourAndUsesDeathReason(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn1, conn2, conn3 := &fakeConn{}, &fakeConn{}, &fakeConn{}
	joinPlayer(a, 1, 0, conn1)
	joinPlayer(a, 2, 0, conn2)
	joinPlayer(a, 3, 0, conn3)
	s1, s2, s3 := a.snakes[1], a.snakes[2], a.snakes[3]
	a.tick = 100
	s1.Mass, s2.Mass, s3.Mass = 100, 30, 30
	s1.Head, s2.Head, s3.Head = Vec2{X: 0, Y: 0}, Vec2{X: 60, Y: 0}, Vec2{X: 150, Y: 0}
	for _, s := range []*Snake{s1, s2, s3} {
		s.ProtectUntil = 0
		s.Segments = []Vec2{s.Head}
	}
	a.segGrid.reset()
	for _, s := range []*Snake{s1, s2, s3} {
		a.indexSnake(s)
	}
	a.orbs = []*Orb{{ID: 1, Pos: s1.Head, Type: OrbTypeBomb, Alive: true}}
	a.detectOrbHits()

	if a.orbs[0].Alive {
		t.Fatal("bomb orb stayed alive after hitting a head")
	}
	if !a.bombVictims[1] || !a.bombVictims[2] {
		t.Fatalf("bomb victims = %v, want hit snake and nearby neighbour", a.bombVictims)
	}
	if a.bombVictims[3] {
		t.Fatal("distant snake was caught by the blast")
	}
	if a.deaths[1] != 0 || a.deaths[2] != 0 {
		t.Fatalf("bomb death killers = %d/%d, want 0", a.deaths[1], a.deaths[2])
	}

	a.applyDeaths()
	if reason := lastDeathReason(conn1); reason != bombDeathReason {
		t.Fatalf("bomb victim death reason = %q, want %q", reason, bombDeathReason)
	}
	if reason := lastDeathReason(conn2); reason != bombDeathReason {
		t.Fatalf("neighbour death reason = %q, want %q", reason, bombDeathReason)
	}
	if lastDeathReason(conn3) != "" {
		t.Fatal("distant snake received a death message")
	}
	foundBoom := false
	for _, m := range conn3.msgs {
		if len(m) > 0 && m[0] == protocol.MsgOrbBoom {
			foundBoom = true
		}
	}
	if !foundBoom {
		t.Fatal("nearby viewer did not receive orbBoom message")
	}
}

func TestOrbCollectsOnHeadTouchOnly(t *testing.T) {
	a := NewArena(testConfig(), nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.Segments = []Vec2{s.Head}
	a.segGrid.reset()
	a.indexSnake(s)

	headR := s.Radius(a.cfg)
	orbR := orbRadiusForType(OrbTypeSpeed)
	// Just inside the head + orb touch distance: collected.
	touch := Vec2{X: headR + orbR - 0.05, Y: 0}
	a.orbs = []*Orb{{ID: 20, Pos: touch, Type: OrbTypeSpeed, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive || s.SpeedBonusKind != orbSpeedBonusKindUp {
		t.Fatalf("orb at exact head touch was not collected: alive=%v kind=%d", a.orbs[0].Alive, s.SpeedBonusKind)
	}

	// Just outside the touch distance: not collected.
	s.SpeedBonusKind = 0
	s.SpeedBonusUntil = 0
	miss := Vec2{X: headR + orbR + 0.5, Y: 0}
	a.orbs = []*Orb{{ID: 21, Pos: miss, Type: OrbTypeSlow, Alive: true}}
	a.detectOrbHits()
	if !a.orbs[0].Alive || s.SpeedBonusKind != 0 {
		t.Fatalf("orb outside head touch was collected: alive=%v kind=%d", a.orbs[0].Alive, s.SpeedBonusKind)
	}
}

func TestOrbCollectsOnBigSnakeHeadTouchOnly(t *testing.T) {
	a := NewArena(testConfig(), nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.Mass = 20000 // uncapped radius would be ~155; server/client cap it at 80
	a.tick = 100
	s.ProtectUntil = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.Segments = []Vec2{s.Head}
	a.segGrid.reset()
	a.indexSnake(s)

	headR := s.Radius(a.cfg)
	if headR != maxBodyRadius {
		t.Fatalf("big snake radius = %v, want cap %v", headR, maxBodyRadius)
	}
	orbR := orbRadiusForType(OrbTypeSpeed)
	// Touching the head circumference (edge to edge) collects the orb.
	touch := Vec2{X: headR + orbR - 0.05, Y: 0}
	a.orbs = []*Orb{{ID: 40, Pos: touch, Type: OrbTypeSpeed, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive || s.SpeedBonusKind != orbSpeedBonusKindUp {
		t.Fatalf("big snake orb at head circumference was not collected: alive=%v kind=%d", a.orbs[0].Alive, s.SpeedBonusKind)
	}

	// Just beyond the circumference is not collected.
	s.SpeedBonusKind = 0
	s.SpeedBonusUntil = 0
	miss := Vec2{X: headR + orbR + 0.5, Y: 0}
	a.orbs = []*Orb{{ID: 41, Pos: miss, Type: OrbTypeSlow, Alive: true}}
	a.detectOrbHits()
	if !a.orbs[0].Alive || s.SpeedBonusKind != 0 {
		t.Fatalf("big snake orb beyond head circumference was collected: alive=%v kind=%d", a.orbs[0].Alive, s.SpeedBonusKind)
	}
}

func TestOrbSpeedSlowBonusesAndRespawn(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.TargetAngle = 0
	s.Segments = []Vec2{s.Head}
	s.Speed = a.cfg.BaseSpeed
	a.segGrid.reset()
	a.indexSnake(s)

	// Speed orb: +20% of base speed for 10 seconds.
	a.orbs = []*Orb{{ID: 10, Pos: s.Head, Type: OrbTypeSpeed, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("speed orb stayed alive after collection")
	}
	if s.SpeedBonusKind != orbSpeedBonusKindUp || s.SpeedBonusUntil != a.tick+uint64(a.cfg.TickRate*orbSpeedBonusSeconds) {
		t.Fatalf("speed bonus = kind %d until %d", s.SpeedBonusKind, s.SpeedBonusUntil)
	}
	if got := a.snakeSpeedFactor(s); math.Abs(got-1.2) > 1e-9 {
		t.Fatalf("speed factor = %v, want 1.2", got)
	}
	for i := 0; i < 120; i++ {
		a.moveSnake(s, 1.0/float64(a.cfg.TickRate))
	}
	wantFast := a.cfg.BaseSpeed + 0.2*a.cfg.BaseSpeed
	if math.Abs(s.Speed-wantFast) > 1 {
		t.Fatalf("bonused speed = %v, want ~%v", s.Speed, wantFast)
	}

	// Slow orb: -20% of base speed for 10 seconds, replacing the old effect.
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.Segments = []Vec2{s.Head}
	s.Speed = a.cfg.BaseSpeed
	a.segGrid.reset()
	a.indexSnake(s)
	a.orbs = []*Orb{{ID: 11, Pos: s.Head, Type: OrbTypeSlow, Alive: true}}
	a.detectOrbHits()
	if s.SpeedBonusKind != orbSpeedBonusKindDown || s.SpeedBonusUntil != a.tick+uint64(a.cfg.TickRate*orbSpeedBonusSeconds) {
		t.Fatalf("slow bonus = kind %d until %d", s.SpeedBonusKind, s.SpeedBonusUntil)
	}
	if got := a.snakeSpeedFactor(s); math.Abs(got-0.8) > 1e-9 {
		t.Fatalf("slow factor = %v, want 0.8", got)
	}
	for i := 0; i < 120; i++ {
		a.moveSnake(s, 1.0/float64(a.cfg.TickRate))
	}
	wantSlow := a.cfg.BaseSpeed - 0.2*a.cfg.BaseSpeed
	if math.Abs(s.Speed-wantSlow) > 1 {
		t.Fatalf("slowed speed = %v, want ~%v", s.Speed, wantSlow)
	}
	// After 10 seconds the modifier expires.
	a.tick = s.SpeedBonusUntil
	if got := a.snakeSpeedFactor(s); got != 1 {
		t.Fatalf("speed factor after expiry = %v, want 1", got)
	}
	a.tick -= uint64(a.cfg.TickRate * orbSpeedBonusSeconds)

	// A collected orb is replaced by a fresh orb with a valid random type.
	a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	if len(a.orbs) != 1 || !a.orbs[0].Alive || a.orbs[0].Type >= orbTypeCount {
		t.Fatalf("respawned orbs = %+v, want one valid random orb", a.orbs)
	}
}

func TestOrbSpeedBonusRefreshResetsTimerToMax(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.Segments = []Vec2{s.Head}
	a.segGrid.reset()
	a.indexSnake(s)

	a.orbs = []*Orb{{ID: 30, Pos: s.Head, Type: OrbTypeSpeed, Alive: true}}
	a.detectOrbHits()
	if s.SpeedBonusKind != orbSpeedBonusKindUp {
		t.Fatalf("first pickup kind = %d, want %d", s.SpeedBonusKind, orbSpeedBonusKindUp)
	}
	a.tick += uint64(a.cfg.TickRate * 4)
	if got := a.snakeSpeedFactor(s); math.Abs(got-1.2) > 1e-9 {
		t.Fatalf("speed factor before refresh = %v, want 1.2", got)
	}

	// Picking up the same bonus again restores the full 10-second duration.
	a.orbs = []*Orb{{ID: 31, Pos: s.Head, Type: OrbTypeSpeed, Alive: true}}
	a.detectOrbHits()
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbSpeedBonusSeconds)
	if s.SpeedBonusKind != orbSpeedBonusKindUp || s.SpeedBonusUntil != wantUntil {
		t.Fatalf("refreshed speed bonus = kind %d until %d, want %d/%d", s.SpeedBonusKind, s.SpeedBonusUntil, orbSpeedBonusKindUp, wantUntil)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.bonusRemaining)-float64(orbSpeedBonusSeconds)) > 1e-3 {
		t.Fatalf("snapshot bonusRemaining after refresh = %v, want %d", snap.bonusRemaining, orbSpeedBonusSeconds)
	}
	a.tick += uint64(a.cfg.TickRate * 4)
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.bonusRemaining)-float64(orbSpeedBonusSeconds-4)) > 1e-3 {
		t.Fatalf("snapshot bonusRemaining after 4s = %v, want %d", snap.bonusRemaining, orbSpeedBonusSeconds-4)
	}
}

func TestOrbSpawnTypesAreRandomAcrossAllThree(t *testing.T) {
	a := NewArena(testConfig(), nil)
	seen := map[uint8]bool{}
	for i := 0; i < 60; i++ {
		a.spawnOrb()
	}
	for _, o := range a.orbs {
		if o.Type >= orbTypeCount {
			t.Fatalf("orb type = %d, want < %d", o.Type, orbTypeCount)
		}
		seen[o.Type] = true
	}
	for _, typ := range []uint8{OrbTypeBomb, OrbTypeSpeed, OrbTypeSlow} {
		if !seen[typ] {
			t.Fatalf("random spawn never produced orb type %d: %v", typ, seen)
		}
	}
}

func lastDeathReason(conn *fakeConn) string {
	for i := len(conn.msgs) - 1; i >= 0; i-- {
		m := conn.msgs[i]
		if len(m) == 0 || m[0] != protocol.MsgDeath {
			continue
		}
		r := &protocol.Reader{B: m, Off: 1}
		r.U32() // victim
		r.U32() // killer
		r.U32() // score
		r.U32() // best
		r.U8()  // newRecord
		return r.Str()
	}
	return ""
}
