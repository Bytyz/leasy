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
	delete(a.snakes, 500)
	delete(a.snakes, 501)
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

func TestBombExplosionKillsNeighbourHeadsOnlyAndUsesDeathReason(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn1, conn2, conn3, conn4, conn5 := &fakeConn{}, &fakeConn{}, &fakeConn{}, &fakeConn{}, &fakeConn{}
	joinPlayer(a, 1, 0, conn1)
	joinPlayer(a, 2, 0, conn2)
	joinPlayer(a, 3, 0, conn3)
	joinPlayer(a, 4, 0, conn4)
	joinPlayer(a, 5, 0, conn5)
	s1, s2, s3, s4, s5 := a.snakes[1], a.snakes[2], a.snakes[3], a.snakes[4], a.snakes[5]
	a.tick = 100
	s1.Mass, s2.Mass, s3.Mass, s4.Mass, s5.Mass = 100, 30, 30, 30, 30
	s1.Head, s2.Head, s3.Head = Vec2{X: 0, Y: 0}, Vec2{X: 60, Y: 0}, Vec2{X: 150, Y: 0}
	// s4 has its head far outside the blast, but its body crosses the centre:
	// only heads count for the blast.
	s4.Head = Vec2{X: 300, Y: 0}
	s4.Segments = []Vec2{{X: 300, Y: 0}, {X: 40, Y: 0}}
	// s5 has its head inside the blast but is spawn-protected.
	s5.Head = Vec2{X: 60, Y: 0}
	for _, s := range []*Snake{s1, s2, s3, s5} {
		s.ProtectUntil = 0
		s.Segments = []Vec2{s.Head}
	}
	s4.ProtectUntil = 0
	s5.ProtectUntil = a.tick + 100
	a.segGrid.reset()
	for _, s := range []*Snake{s1, s2, s3, s4, s5} {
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
	if a.bombVictims[4] {
		t.Fatal("body-only snake inside the blast radius was killed; only heads count")
	}
	if a.bombVictims[5] {
		t.Fatal("spawn-protected head inside the blast radius was killed")
	}
	if a.deaths[1] != 0 || a.deaths[2] != 0 {
		t.Fatalf("bomb death killers = %d/%d, want 0", a.deaths[1], a.deaths[2])
	}
	if _, dead := a.deaths[4]; dead {
		t.Fatal("body-only snake has a collision death")
	}
	if _, dead := a.deaths[5]; dead {
		t.Fatal("protected snake has a collision death")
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

func TestBombDoesNotExplodeUntilArmDelayEnds(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	s.Segments = []Vec2{s.Head}
	a.tick = 100
	a.segGrid.reset()
	a.indexSnake(s)

	armTicks := uint64(math.Round(orbSpawnArmSeconds * float64(cfg.TickRate)))
	a.orbs = []*Orb{{
		ID: 1, Pos: s.Head, Type: OrbTypeBomb, Alive: true,
		ArmTick: a.tick + armTicks,
	}}
	a.detectOrbHits()
	if !a.orbs[0].Alive || len(a.deaths) != 0 {
		t.Fatalf("bomb exploded during arming: alive=%v deaths=%v", a.orbs[0].Alive, a.deaths)
	}
	a.tick += armTicks - 1
	a.detectOrbHits()
	if !a.orbs[0].Alive || len(a.deaths) != 0 {
		t.Fatal("bomb exploded one tick before arming ended")
	}
	a.tick++
	a.detectOrbHits()
	if a.orbs[0].Alive || len(a.deaths) == 0 || !a.bombVictims[1] {
		t.Fatalf("bomb did not explode after arming: alive=%v deaths=%v victims=%v", a.orbs[0].Alive, a.deaths, a.bombVictims)
	}

	// Every freshly spawned orb type gets the same 5-second arm delay.
	b := NewArena(cfg, nil)
	b.tick = 50
	for i := 0; i < orbTypeCount; i++ {
		b.spawnOrb()
	}
	if len(b.orbs) != orbTypeCount {
		t.Fatalf("spawned orbs = %d, want %d", len(b.orbs), orbTypeCount)
	}
	for _, o := range b.orbs {
		if o.ArmTick != b.tick+armTicks {
			t.Fatalf("spawned orb type %d ArmTick = %d, want %d", o.Type, o.ArmTick, b.tick+armTicks)
		}
	}
}

func TestBonusOrbIsNotCollectibleDuringArmDelay(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	s.Segments = []Vec2{s.Head}
	a.tick = 100
	armTicks := uint64(math.Round(orbSpawnArmSeconds * float64(cfg.TickRate)))
	a.orbs = []*Orb{{
		ID: 10, Pos: s.Head, Type: OrbTypeSpeed, Alive: true,
		ArmTick: a.tick + armTicks,
	}}
	a.segGrid.reset()
	a.rebuildOrder()
	a.indexSnake(s)
	clear(a.deaths)
	a.detectOrbHits()
	if !a.orbs[0].Alive || s.SpeedBonusKind != 0 {
		t.Fatal("speed orb was collected during arm delay")
	}
	a.tick += armTicks - 1
	a.detectOrbHits()
	if !a.orbs[0].Alive || s.SpeedBonusKind != 0 {
		t.Fatal("speed orb was collected one tick before arming ended")
	}
	a.tick++
	a.detectOrbHits()
	if a.orbs[0].Alive || s.SpeedBonusKind != orbSpeedBonusKindUp {
		t.Fatal("speed orb was not collected after arm delay")
	}
}

func TestOrbCollectsOnHeadTouchOnly(t *testing.T) {
	// mass 0 keeps the start mass; 20000 would give an uncapped radius of
	// ~155, which server and client cap at maxBodyRadius.
	for _, mass := range []float64{0, 20000} {
		a := NewArena(testConfig(), nil)
		joinPlayer(a, 1, 0, &fakeConn{})
		s := a.snakes[1]
		if mass > 0 {
			s.Mass = mass
		}
		a.tick = 100
		s.ProtectUntil = 0
		s.Head = Vec2{X: 0, Y: 0}
		s.Angle = 0
		s.Segments = []Vec2{s.Head}
		a.segGrid.reset()
		a.indexSnake(s)

		headR := s.Radius(a.cfg)
		if mass > 0 && headR != maxBodyRadius {
			t.Fatalf("big snake radius = %v, want cap %v", headR, maxBodyRadius)
		}
		orbR := orbRadiusForType(OrbTypeSpeed)
		// Just inside the head + orb touch distance (edge to edge): collected.
		touch := Vec2{X: headR + orbR - 0.05, Y: 0}
		a.orbs = []*Orb{{ID: 20, Pos: touch, Type: OrbTypeSpeed, Alive: true}}
		a.detectOrbHits()
		if a.orbs[0].Alive || s.SpeedBonusKind != orbSpeedBonusKindUp {
			t.Fatalf("radius %.1f: orb at head touch was not collected: alive=%v kind=%d", headR, a.orbs[0].Alive, s.SpeedBonusKind)
		}

		// Just outside the touch distance: not collected.
		s.SpeedBonusKind = 0
		s.SpeedBonusUntil = 0
		miss := Vec2{X: headR + orbR + 0.5, Y: 0}
		a.orbs = []*Orb{{ID: 21, Pos: miss, Type: OrbTypeSlow, Alive: true}}
		a.detectOrbHits()
		if !a.orbs[0].Alive || s.SpeedBonusKind != 0 {
			t.Fatalf("radius %.1f: orb outside head touch was collected: alive=%v kind=%d", headR, a.orbs[0].Alive, s.SpeedBonusKind)
		}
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

func TestInvisibilityOrbGivesTenSecondsAndRefreshes(t *testing.T) {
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

	hasSelfFlag := func(snap decodedSnapshot, flag uint64) (found, set bool) {
		for _, sn := range snap.snakes {
			if sn.flags&protocol.FlagSelf != 0 {
				found = true
				set = sn.flags&flag != 0
			}
		}
		return found, set
	}

	a.orbs = []*Orb{{ID: 60, Pos: s.Head, Type: OrbTypeInvis, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("invisibility orb stayed alive after collection")
	}
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbInvisSeconds)
	if s.InvisUntil != wantUntil {
		t.Fatalf("invisibility until = %d, want %d", s.InvisUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.invisRemaining)-float64(orbInvisSeconds)) > 1e-3 {
		t.Fatalf("snapshot invisRemaining = %v, want %d", snap.invisRemaining, orbInvisSeconds)
	}
	if found, set := hasSelfFlag(snap, protocol.FlagInvisible); !found || !set {
		t.Fatalf("snapshot self invisible flag found=%v set=%v, want true", found, set)
	}

	// Picking up another invisibility orb resets the timer to the full 10s.
	a.tick += uint64(a.cfg.TickRate * 4)
	a.orbs = []*Orb{{ID: 61, Pos: s.Head, Type: OrbTypeInvis, Alive: true}}
	a.detectOrbHits()
	wantUntil = a.tick + uint64(a.cfg.TickRate*orbInvisSeconds)
	if s.InvisUntil != wantUntil {
		t.Fatalf("refreshed invisibility until = %d, want %d", s.InvisUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.invisRemaining)-float64(orbInvisSeconds)) > 1e-3 {
		t.Fatalf("snapshot invisRemaining after refresh = %v, want %d", snap.invisRemaining, orbInvisSeconds)
	}

	// After the timer expires the flag and remaining time clear.
	a.tick = s.InvisUntil
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.invisRemaining != 0 {
		t.Fatalf("expired invisRemaining = %v, want 0", snap.invisRemaining)
	}
	if found, set := hasSelfFlag(snap, protocol.FlagInvisible); !found || set {
		t.Fatalf("snapshot self invisible flag after expiry found=%v set=%v, want false", found, set)
	}
}

func TestZoomOrbGivesZoomBonusForTenSecondsAndRefreshes(t *testing.T) {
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

	normalView := a.viewRadiusForSnake(s)
	if normalView >= a.cfg.ViewRadius {
		t.Fatalf("start view radius = %v, want less than max %v", normalView, a.cfg.ViewRadius)
	}
	a.orbs = []*Orb{{ID: 70, Pos: s.Head, Type: OrbTypeZoom, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("zoom orb stayed alive after collection")
	}
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbZoomSeconds)
	if s.ZoomUntil != wantUntil {
		t.Fatalf("zoom until = %d, want %d", s.ZoomUntil, wantUntil)
	}
	// The zoom bonus zooms the camera out, so the server sends a wider area
	// right away (S3).
	if got := a.viewRadiusForSnake(s); got <= normalView {
		t.Fatalf("zoomed view radius = %v, want wider than %v", got, normalView)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.zoomRemaining)-float64(orbZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot zoomRemaining = %v, want %d", snap.zoomRemaining, orbZoomSeconds)
	}

	// Picking up another zoom orb resets the timer to the full 10s.
	a.tick += uint64(a.cfg.TickRate * 4)
	a.orbs = []*Orb{{ID: 71, Pos: s.Head, Type: OrbTypeZoom, Alive: true}}
	a.detectOrbHits()
	wantUntil = a.tick + uint64(a.cfg.TickRate*orbZoomSeconds)
	if s.ZoomUntil != wantUntil {
		t.Fatalf("refreshed zoom until = %d, want %d", s.ZoomUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.zoomRemaining)-float64(orbZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot zoomRemaining after refresh = %v, want %d", snap.zoomRemaining, orbZoomSeconds)
	}

	// After expiry the view radius returns to the mass-based radius and the
	// snapshot timer clears.
	// After expiry the radius follows the client camera back in: still wide
	// right after the bonus ends, back to normal once the camera settled.
	a.updateViewFactors(1.0 / float64(a.cfg.TickRate))
	a.tick = s.ZoomUntil
	if got := a.viewRadiusForSnake(s); got <= normalView {
		t.Fatalf("view radius right after expiry = %v, want still wider than %v", got, normalView)
	}
	for i := 0; i < a.cfg.TickRate*4; i++ {
		a.updateViewFactors(1.0 / float64(a.cfg.TickRate))
	}
	if got := a.viewRadiusForSnake(s); math.Abs(got-normalView) > 1 {
		t.Fatalf("settled view radius = %v, want %v", got, normalView)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.zoomRemaining != 0 {
		t.Fatalf("expired zoomRemaining = %v, want 0", snap.zoomRemaining)
	}
}

func TestAntiZoomOrbGivesNarrowTimedBonusAndRefreshes(t *testing.T) {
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

	a.orbs = []*Orb{{ID: 72, Pos: s.Head, Type: OrbTypeAntiZoom, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("anti-zoom orb stayed alive after collection")
	}
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbAntiZoomSeconds)
	if s.AntiZoomUntil != wantUntil {
		t.Fatalf("anti-zoom until = %d, want %d", s.AntiZoomUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.antiZoomRemaining)-float64(orbAntiZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot antiZoomRemaining = %v, want %d", snap.antiZoomRemaining, orbAntiZoomSeconds)
	}

	a.tick += uint64(a.cfg.TickRate * 4)
	a.orbs = []*Orb{{ID: 73, Pos: s.Head, Type: OrbTypeAntiZoom, Alive: true}}
	a.detectOrbHits()
	wantUntil = a.tick + uint64(a.cfg.TickRate*orbAntiZoomSeconds)
	if s.AntiZoomUntil != wantUntil {
		t.Fatalf("refreshed anti-zoom until = %d, want %d", s.AntiZoomUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.antiZoomRemaining)-float64(orbAntiZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot antiZoomRemaining after refresh = %v, want %d", snap.antiZoomRemaining, orbAntiZoomSeconds)
	}

	a.tick = s.AntiZoomUntil
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.antiZoomRemaining != 0 {
		t.Fatalf("expired antiZoomRemaining = %v, want 0", snap.antiZoomRemaining)
	}
}

func TestZoomAndAntiZoomOrbsReplaceEachOther(t *testing.T) {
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

	// Zoom active, then anti-zoom collected: zoom clears, anti-zoom starts
	// fresh for the full duration (and gets a countdown).
	a.orbs = []*Orb{{ID: 76, Pos: s.Head, Type: OrbTypeZoom, Alive: true}}
	a.detectOrbHits()
	if s.ZoomUntil == 0 {
		t.Fatal("zoom was not activated")
	}
	a.tick += uint64(a.cfg.TickRate * 3)
	a.orbs = []*Orb{{ID: 77, Pos: s.Head, Type: OrbTypeAntiZoom, Alive: true}}
	a.detectOrbHits()
	wantAnti := a.tick + uint64(a.cfg.TickRate*orbAntiZoomSeconds)
	if s.ZoomUntil != 0 || s.AntiZoomUntil != wantAnti {
		t.Fatalf("opposite pickup left zoom=%d anti=%d, want zoom=0 anti=%d", s.ZoomUntil, s.AntiZoomUntil, wantAnti)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if snap.zoomRemaining != 0 {
		t.Fatalf("snapshot after replacement zoom=%v, want 0", snap.zoomRemaining)
	}
	if math.Abs(float64(snap.antiZoomRemaining)-float64(orbAntiZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot after replacement anti=%v, want %d", snap.antiZoomRemaining, orbAntiZoomSeconds)
	}

	// Anti-zoom active, then zoom collected: anti-zoom clears, zoom starts
	// fresh and its countdown appears instead.
	a.tick += uint64(a.cfg.TickRate * 2)
	a.orbs = []*Orb{{ID: 78, Pos: s.Head, Type: OrbTypeAntiZoom, Alive: true}}
	a.detectOrbHits()
	if s.AntiZoomUntil == 0 {
		t.Fatal("anti-zoom was not activated")
	}
	a.tick += uint64(a.cfg.TickRate * 2)
	a.orbs = []*Orb{{ID: 79, Pos: s.Head, Type: OrbTypeZoom, Alive: true}}
	a.detectOrbHits()
	wantZoom := a.tick + uint64(a.cfg.TickRate*orbZoomSeconds)
	if s.AntiZoomUntil != 0 || s.ZoomUntil != wantZoom {
		t.Fatalf("reverse opposite pickup left zoom=%d anti=%d, want zoom=%d anti=0", s.ZoomUntil, s.AntiZoomUntil, wantZoom)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.antiZoomRemaining != 0 {
		t.Fatalf("snapshot after reverse replacement anti=%v, want 0", snap.antiZoomRemaining)
	}
	if math.Abs(float64(snap.zoomRemaining)-float64(orbZoomSeconds)) > 1e-3 {
		t.Fatalf("snapshot after reverse replacement zoom=%v, want %d", snap.zoomRemaining, orbZoomSeconds)
	}
}

func TestInvertOrbSwapsControlsForTenSecondsAndRefreshes(t *testing.T) {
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

	a.orbs = []*Orb{{ID: 74, Pos: s.Head, Type: OrbTypeInvert, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("invert orb stayed alive after collection")
	}
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbInvertSeconds)
	if s.InvertUntil != wantUntil {
		t.Fatalf("invert until = %d, want %d", s.InvertUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.invertRemaining)-float64(orbInvertSeconds)) > 1e-3 {
		t.Fatalf("snapshot invertRemaining = %v, want %d", snap.invertRemaining, orbInvertSeconds)
	}

	a.tick += uint64(a.cfg.TickRate * 4)
	a.orbs = []*Orb{{ID: 75, Pos: s.Head, Type: OrbTypeInvert, Alive: true}}
	a.detectOrbHits()
	wantUntil = a.tick + uint64(a.cfg.TickRate*orbInvertSeconds)
	if s.InvertUntil != wantUntil {
		t.Fatalf("refreshed invert until = %d, want %d", s.InvertUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.invertRemaining)-float64(orbInvertSeconds)) > 1e-3 {
		t.Fatalf("snapshot invertRemaining after refresh = %v, want %d", snap.invertRemaining, orbInvertSeconds)
	}

	a.tick = s.InvertUntil
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.invertRemaining != 0 {
		t.Fatalf("expired invertRemaining = %v, want 0", snap.invertRemaining)
	}
}

func TestMagnetOrbPullsFoodWithinRadiusForTenSecondsAndRefreshes(t *testing.T) {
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

	a.orbs = []*Orb{{ID: 80, Pos: s.Head, Type: OrbTypeMagnet, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive {
		t.Fatal("magnet orb stayed alive after collection")
	}
	wantUntil := a.tick + uint64(a.cfg.TickRate*orbMagnetSeconds)
	if s.MagnetUntil != wantUntil {
		t.Fatalf("magnet until = %d, want %d", s.MagnetUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if math.Abs(float64(snap.magnetRemaining)-float64(orbMagnetSeconds)) > 1e-3 {
		t.Fatalf("snapshot magnetRemaining = %v, want %d", snap.magnetRemaining, orbMagnetSeconds)
	}

	near := a.spawnFood(Vec2{X: orbMagnetRadius - 10, Y: 0}, 1.0, 0, FoodAmbient)
	outside := a.spawnFood(Vec2{X: orbMagnetRadius + 20, Y: 0}, 1.0, 0, FoodAmbient)
	massBefore := s.Mass
	a.eatFood()
	if near.Alive {
		t.Fatal("food inside magnet radius was not consumed")
	}
	if !outside.Alive {
		t.Fatal("food outside magnet radius was consumed")
	}
	if s.Mass < massBefore+0.99 {
		t.Fatalf("magnet food mass gain = %v, want ~1", s.Mass-massBefore)
	}

	// Picking up another magnet resets the timer to the full 10s.
	a.tick += uint64(a.cfg.TickRate * 4)
	a.orbs = []*Orb{{ID: 81, Pos: s.Head, Type: OrbTypeMagnet, Alive: true}}
	a.detectOrbHits()
	wantUntil = a.tick + uint64(a.cfg.TickRate*orbMagnetSeconds)
	if s.MagnetUntil != wantUntil {
		t.Fatalf("refreshed magnet until = %d, want %d", s.MagnetUntil, wantUntil)
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if math.Abs(float64(snap.magnetRemaining)-float64(orbMagnetSeconds)) > 1e-3 {
		t.Fatalf("snapshot magnetRemaining after refresh = %v, want %d", snap.magnetRemaining, orbMagnetSeconds)
	}

	// After expiry food just outside normal reach is no longer consumed and
	// the snapshot timer clears.
	a.tick = s.MagnetUntil
	farAfter := a.spawnFood(Vec2{X: 250, Y: 0}, 1.0, 0, FoodAmbient)
	a.eatFood()
	if !farAfter.Alive {
		t.Fatal("expired magnet still consumed distant food")
	}
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	if snap.magnetRemaining != 0 {
		t.Fatalf("expired magnetRemaining = %v, want 0", snap.magnetRemaining)
	}
}

func TestMagnetFlagAdvertisedOnRemoteSnapshotAndClearsOnExpiry(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	self := a.snakes[1]
	self.ProtectUntil = 0
	other := a.newSnake(2, "Other", 4, true, Vec2{X: self.Head.X + 250, Y: self.Head.Y + 40}, 0, 90)
	a.addSnake(other)
	a.updateRanks()
	a.tick = 100
	a.applyOrbMagnet(other)
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	found := false
	for _, sn := range snap.snakes {
		if sn.name == "Other" {
			found = true
			if sn.flags&protocol.FlagMagnet == 0 {
				t.Fatal("remote snake with active magnet is missing FlagMagnet")
			}
		}
	}
	if !found {
		t.Fatal("remote snake missing from snapshot")
	}
	a.tick = other.MagnetUntil
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	for _, sn := range snap.snakes {
		if sn.name == "Other" && sn.flags&protocol.FlagMagnet != 0 {
			t.Fatal("expired remote magnet still sets FlagMagnet")
		}
	}
}

func TestOrbSpawnTypesAreBalancedAcrossAllEleven(t *testing.T) {
	a := NewArena(testConfig(), nil)
	const total = 110
	for i := 0; i < total; i++ {
		a.spawnOrb()
	}
	counts := map[uint8]int{}
	for _, o := range a.orbs {
		if o.Type >= orbTypeCount {
			t.Fatalf("orb type = %d, want < %d", o.Type, orbTypeCount)
		}
		counts[o.Type]++
		if r := math.Hypot(o.Pos.X, o.Pos.Y); r > a.arenaRadius+1e-6 {
			t.Fatalf("orb spawned outside arena: r=%v limit=%v", r, a.arenaRadius)
		}
	}
	for typ := uint8(0); typ < orbTypeCount; typ++ {
		if counts[typ] != total/orbTypeCount {
			t.Fatalf("orb type %d count = %d, want %d (all counts %v)", typ, counts[typ], total/orbTypeCount, counts)
		}
	}
}

func TestCollectedOrbRespawnsAndKeepsTypesBalanced(t *testing.T) {
	a := NewArena(testConfig(), nil)
	for i := uint32(1); i <= orbTypeCount; i++ {
		joinPlayer(a, i, 0, &fakeConn{})
	}
	target := a.targetOrbCount()
	for i := 0; i < 4 && len(a.orbs) < target; i++ {
		a.updateOrbs(0)
	}
	if len(a.orbs) != target {
		t.Fatalf("orbs = %d, want %d", len(a.orbs), target)
	}
	counts := func() map[uint8]int {
		m := map[uint8]int{}
		for _, o := range a.orbs {
			if o != nil && o.Alive {
				m[o.Type]++
			}
		}
		for typ := uint8(0); typ < orbTypeCount; typ++ {
			if m[typ] != 1 {
				t.Fatalf("type %d count = %d, want 1 (all %v)", typ, m[typ], m)
			}
		}
		return m
	}
	counts()
	collectedType := a.orbs[0].Type
	a.orbs[0].Alive = false
	a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	if len(a.orbs) != target {
		t.Fatalf("orbs after collection = %d, want %d", len(a.orbs), target)
	}
	if got := counts(); got[collectedType] != 1 {
		t.Fatalf("collected type %d was not respawned in balance: %v", collectedType, got)
	}
}

func TestOrbTargetDropDoesNotDeleteLiveOrbs(t *testing.T) {
	a := NewArena(testConfig(), nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	a.bots[500] = &Bot{ID: 500}
	a.snakes[500] = a.newSnake(500, "bot", 0, true, Vec2{X: 400, Y: 0}, 0, 30)
	a.orbs = []*Orb{
		{ID: 1, Pos: Vec2{X: -120, Y: 0}, Type: OrbTypeMagnet, Alive: true},
		{ID: 2, Pos: Vec2{X: 180, Y: 0}, Type: OrbTypeBomb, Alive: true},
	}
	if target := a.targetOrbCount(); target != 2 {
		t.Fatalf("target orbs = %d, want 2", target)
	}

	// A bot dying drops the target from 2 to 1; the visible magnet must stay.
	delete(a.snakes, 500)
	a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	if target := a.targetOrbCount(); target != 1 {
		t.Fatalf("target after bot removal = %d, want 1", target)
	}
	if len(a.orbs) != 2 || !a.orbs[0].Alive || a.orbs[0].ID != 1 || a.orbs[0].Type != OrbTypeMagnet {
		t.Fatalf("orbs after target drop = %+v, want both live orbs preserved", a.orbs)
	}

	// Excess orbs resolve naturally on collection: no new orb spawns until
	// the alive count is back below the current target.
	a.orbs[1].Alive = false
	a.updateOrbs(1.0 / float64(a.cfg.TickRate))
	if len(a.orbs) != 1 || !a.orbs[0].Alive || a.orbs[0].Type != OrbTypeMagnet {
		t.Fatalf("orbs after collecting excess = %+v, want the magnet preserved", a.orbs)
	}
}

func TestReverseOnCurvedBodyFollowsTailTangentWithoutKink(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Angle = 0
	s.TargetAngle = 0
	s.Head = Vec2{X: 0, Y: 0}
	// Curved body: old heading is +x (0), but the tail points down-right.
	s.Segments = []Vec2{
		{X: 0, Y: 0},
		{X: 0, Y: 20},
		{X: 0, Y: 40},
		{X: 10, Y: 55},
		{X: 25, Y: 60},
	}
	s.BodyLen = 0
	for i := 1; i < len(s.Segments); i++ {
		s.BodyLen += math.Hypot(s.Segments[i].X-s.Segments[i-1].X, s.Segments[i].Y-s.Segments[i-1].Y)
	}
	s.TrailLen = s.BodyLen
	s.Trail = []Vec2{
		{X: 25, Y: 60},
		{X: 10, Y: 55},
		{X: 0, Y: 40},
		{X: 0, Y: 20},
		{X: 0, Y: 0},
	}
	s.Speed = a.cfg.BaseSpeed
	a.segGrid.reset()
	a.indexSnake(s)

	wantAngle := math.Atan2(5, 15)
	a.orbs = []*Orb{{ID: 55, Pos: s.Head, Type: OrbTypeReverse, Alive: true}}
	a.detectOrbHits()
	if math.Abs(angleDelta(s.ReverseAngle, wantAngle)) > 1e-6 {
		t.Fatalf("reverse angle = %v, want tail outward angle %v (not old+pi %v)", s.ReverseAngle, wantAngle, math.Pi)
	}
	var revAngle float64
	for _, msg := range conn.msgs {
		if len(msg) > 0 && msg[0] == protocol.MsgOrbReverse {
			r := &protocol.Reader{B: msg, Off: 1}
			r.U16()
			r.F32()
			r.F32()
			revAngle = float64(r.F32())
			break
		}
	}
	if math.Abs(angleDelta(revAngle, wantAngle)) > 1e-3 {
		t.Fatalf("orbReverse angle = %v, want %v", revAngle, wantAngle)
	}

	a.tick = s.ReverseStopUntil
	a.moveSnake(s, 1.0/30.0)
	if s.Head.X <= 25 || s.Head.Y <= 60 {
		t.Fatalf("head after curved reverse = %+v, want moving outward from old tail along tail tangent", s.Head)
	}
	moveAngle := math.Atan2(s.Head.Y-60, s.Head.X-25)
	if math.Abs(angleDelta(moveAngle, wantAngle)) > 0.08 {
		t.Fatalf("post-reverse move angle = %v, want %v (kink)", moveAngle, wantAngle)
	}
	if len(s.Segments) >= 3 {
		neck := math.Atan2(s.Segments[0].Y-s.Segments[1].Y, s.Segments[0].X-s.Segments[1].X)
		if math.Abs(angleDelta(neck, wantAngle)) > 0.25 {
			t.Fatalf("neck direction after reverse = %v, want %v (kink in body)", neck, wantAngle)
		}
	}
	if p.InputAngle != s.TargetAngle && math.Abs(angleDelta(p.InputAngle, wantAngle)) > 1e-6 {
		t.Fatalf("player input angle after reverse = %v, want %v", p.InputAngle, wantAngle)
	}
}

func TestReverseOrbSwapsHeadAndTailAndReverses(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Angle = 0
	s.TargetAngle = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Segments = []Vec2{
		{X: 0, Y: 0},
		{X: -20, Y: 0},
		{X: -40, Y: 0},
		{X: -60, Y: 0},
	}
	s.BodyLen = 60
	s.Trail = []Vec2{{X: -60, Y: 0}, {X: -40, Y: 0}, {X: -20, Y: 0}, {X: 0, Y: 0}}
	s.TrailLen = 60
	s.Speed = a.cfg.BaseSpeed
	a.segGrid.reset()
	a.indexSnake(s)

	a.orbs = []*Orb{{ID: 50, Pos: s.Head, Type: OrbTypeReverse, Alive: true}}
	a.detectOrbHits()

	if a.orbs[0].Alive {
		t.Fatal("reverse orb stayed alive after collection")
	}
	// Animation starts: the snake stays in its old pose until the timer ends.
	if !s.ReversePending || s.ReverseStopUntil != a.tick+uint64(a.cfg.TickRate) || math.Abs(s.ReverseAngle-math.Pi) > 1e-6 {
		t.Fatalf("reverse pending=%v stop=%d angle=%v, want pending until %d angle pi", s.ReversePending, s.ReverseStopUntil, s.ReverseAngle, a.tick+uint64(a.cfg.TickRate))
	}
	if s.Head != (Vec2{}) {
		t.Fatalf("head moved before animation completed: %+v", s.Head)
	}
	var rev *protocol.Reader
	for _, msg := range conn.msgs {
		if len(msg) > 0 && msg[0] == protocol.MsgOrbReverse {
			rev = &protocol.Reader{B: msg, Off: 1}
			if got := rev.U16(); got != 1 {
				t.Fatalf("orbReverse snake id = %d, want 1", got)
			}
			x, y, ang, freeze := rev.F32(), rev.F32(), rev.F32(), rev.F32()
			if math.Abs(float64(x)-(-60)) > 1e-3 || math.Abs(float64(y)) > 1e-3 || math.Abs(angleDelta(float64(ang), math.Pi)) > 1e-3 {
				t.Fatalf("orbReverse payload = (%v,%v,%v), want target (-60,0,pi)", x, y, ang)
			}
			if math.Abs(float64(freeze)-1.0) > 1e-6 {
				t.Fatalf("orbReverse freeze = %v, want 1.0", freeze)
			}
			break
		}
	}
	if rev == nil {
		t.Fatal("reverse event was not sent to the player")
	}

	// While animating, the head stays put; when the timer ends the head/tail
	// swap completes and the next movement tick carries the snake opposite.
	a.moveSnake(s, 1.0/30.0)
	if s.Head != (Vec2{}) {
		t.Fatalf("animating reverse head moved to %+v, want (0,0)", s.Head)
	}
	a.tick = s.ReverseStopUntil
	s.TargetAngle = s.Angle
	a.moveSnake(s, 1.0/30.0)
	if s.Head.X >= -60 {
		t.Fatalf("head after reverse move = %+v, want moving opposite from -60", s.Head)
	}
	if s.Segments[0] != s.Head || s.Segments[len(s.Segments)-1] != (Vec2{}) {
		t.Fatalf("segments after reverse = %+v, want head at old tail and tail at old head", s.Segments)
	}
	if math.Abs(angleDelta(s.Angle, math.Pi)) > 1e-6 {
		t.Fatalf("angle after reverse = %v, want %v (opposite)", s.Angle, math.Pi)
	}
	if len(s.Trail) < 5 || s.Trail[0] != (Vec2{}) ||
		math.Hypot(s.Trail[3].X-(-60), s.Trail[3].Y) > 1e-6 {
		t.Fatalf("trail after reverse = %+v, want old head -> old tail -> new movement", s.Trail)
	}
	if s.TrailLen < 65.5 || s.TrailLen > 66.5 {
		t.Fatalf("trail length after reverse + one move = %v, want ~66", s.TrailLen)
	}
	if s.ReversePending {
		t.Fatal("reverse should be complete after animation")
	}
	if math.Abs(angleDelta(p.InputAngle, s.Angle)) > 1e-6 {
		t.Fatalf("player input angle = %v, want reversed angle %v", p.InputAngle, s.Angle)
	}
}

func TestSnakeMassAndLengthAreCapped(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "giant", 0, false, Vec2{}, 0, maxSnakeMass+1234)
	if s.Mass != maxSnakeMass {
		t.Fatalf("new snake mass = %v, want cap %v", s.Mass, maxSnakeMass)
	}
	if s.Score() != uint32(maxSnakeLength) {
		t.Fatalf("capped score/length = %d, want %v", s.Score(), uint32(maxSnakeLength))
	}
	// Food is still consumed at the cap but never raises mass above the cap.
	s.Mass = maxSnakeMass - 5
	f := a.spawnFood(Vec2{X: 10, Y: 0}, 50, 0, FoodCorpse)
	if f == nil || !a.consumeFood(s, f) || s.Mass != maxSnakeMass {
		t.Fatalf("food near cap: mass = %v, want %v", s.Mass, maxSnakeMass)
	}
	f2 := a.spawnFood(Vec2{X: 20, Y: 0}, 50, 0, FoodCorpse)
	if f2 == nil || !a.consumeFood(s, f2) || s.Mass != maxSnakeMass {
		t.Fatalf("food at cap: mass = %v, want %v", s.Mass, maxSnakeMass)
	}
	// Cake also clamps to the cap; near the cap it only adds the remainder.
	s.Mass = maxSnakeMass - 10
	a.applyOrbCake(s)
	if s.Mass != maxSnakeMass {
		t.Fatalf("cake near cap: mass = %v, want %v", s.Mass, maxSnakeMass)
	}
	a.applyOrbCake(s)
	if s.Mass != maxSnakeMass {
		t.Fatalf("cake at cap: mass = %v, want %v", s.Mass, maxSnakeMass)
	}
}

func TestOrbPickupNoticeSentToHumanCollector(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	a.tick = 100
	s.ProtectUntil = 0
	s.Head = Vec2{X: 0, Y: 0}
	s.Angle = 0
	s.Segments = []Vec2{s.Head}
	a.segGrid.reset()
	a.indexSnake(s)

	a.orbs = []*Orb{{ID: 95, Pos: s.Head, Type: OrbTypeCake, Alive: true}}
	a.detectOrbHits()
	found := false
	for _, m := range conn.msgs {
		if len(m) > 2 && m[0] == protocol.MsgOrbPickup {
			found = true
			r := &protocol.Reader{B: m, Off: 1}
			if typ := r.U8(); typ != OrbTypeCake {
				t.Fatalf("orb pickup type = %d, want %d", typ, OrbTypeCake)
			}
			if delta := r.SignedVarint(); delta != 300 {
				t.Fatalf("cake pickup delta = %d, want 300", delta)
			}
		}
	}
	if !found {
		t.Fatal("collector did not receive OrbPickup message")
	}
}

func TestCakeAndPoopPickupScoreDelta(t *testing.T) {
	cases := []struct {
		typ  uint8
		mass float64
		want int32
	}{
		{OrbTypeCake, 30, 300},
		{OrbTypeCake, 4950, 1000},
		{OrbTypeCake, 5000, 1000},
		{OrbTypePoop, 30, -100},
		{OrbTypePoop, 600, -1000},
		{OrbTypePoop, 20, 0},
	}
	for _, tc := range cases {
		a := NewArena(testConfig(), nil)
		conn := &fakeConn{}
		joinPlayer(a, 1, 0, conn)
		s := a.snakes[1]
		a.tick = 100
		s.ProtectUntil = 0
		s.Head = Vec2{X: 0, Y: 0}
		s.Angle = 0
		s.Segments = []Vec2{s.Head}
		s.Mass = tc.mass
		a.segGrid.reset()
		a.indexSnake(s)
		a.orbs = []*Orb{{ID: 95, Pos: s.Head, Type: tc.typ, Alive: true}}
		a.detectOrbHits()
		got := int32(999999)
		for _, m := range conn.msgs {
			if len(m) > 2 && m[0] == protocol.MsgOrbPickup {
				r := &protocol.Reader{B: m, Off: 1}
				r.U8()
				got = r.SignedVarint()
			}
		}
		if got != tc.want {
			t.Fatalf("type %d mass %v: pickup delta = %d, want %d", tc.typ, tc.mass, got, tc.want)
		}
	}
}

func TestCakeAndPoopOrbsChangeLengthWithCapsAndFloor(t *testing.T) {
	cases := []struct {
		typ  uint8
		mass float64
		want float64
	}{
		// Cake: double mass/length, add at most 1000 length (100 mass).
		{OrbTypeCake, 30, 60},
		{OrbTypeCake, 100, 200},
		{OrbTypeCake, 250, 350},
		{OrbTypeCake, 600, 700},
		{OrbTypeCake, 4950, 5000},
		{OrbTypeCake, 5000, 5000},
		// Poop: halve mass/length, remove at most 1000 length (100 mass),
		// never drop below 20 mass.
		{OrbTypePoop, 30, 20},
		{OrbTypePoop, 50, 25},
		{OrbTypePoop, 100, 50},
		{OrbTypePoop, 150, 75},
		{OrbTypePoop, 250, 150},
		{OrbTypePoop, 600, 500},
	}
	for _, tc := range cases {
		a := NewArena(testConfig(), nil)
		s := &Snake{Mass: tc.mass}
		switch tc.typ {
		case OrbTypeCake:
			a.applyOrbCake(s)
		case OrbTypePoop:
			a.applyOrbPoop(s)
		}
		if math.Abs(s.Mass-tc.want) > 1e-9 {
			t.Fatalf("type %d mass %v -> %v, want %v", tc.typ, tc.mass, s.Mass, tc.want)
		}
	}

	// Verify both new orb types are wired into head-touch collection.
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

	s.Mass = 30
	a.orbs = []*Orb{{ID: 91, Pos: s.Head, Type: OrbTypeCake, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive || math.Abs(s.Mass-60) > 1e-9 {
		t.Fatalf("cake pickup alive=%v mass=%v, want false / 60", a.orbs[0].Alive, s.Mass)
	}
	a.orbs = []*Orb{{ID: 92, Pos: s.Head, Type: OrbTypePoop, Alive: true}}
	a.detectOrbHits()
	if a.orbs[0].Alive || math.Abs(s.Mass-30) > 1e-9 {
		t.Fatalf("poop pickup alive=%v mass=%v, want false / 30", a.orbs[0].Alive, s.Mass)
	}
}

func lastDeathReason(conn *fakeConn) string {
	for i := len(conn.msgs) - 1; i >= 0; i-- {
		m := conn.msgs[i]
		if len(m) == 0 || m[0] != protocol.MsgDeath {
			continue
		}
		r := &protocol.Reader{B: m, Off: 1}
		r.U16() // victim
		r.U16() // killer
		r.U32() // score
		r.U32() // best
		r.U8()  // newRecord
		return r.Str()
	}
	return ""
}

func TestInvertMirrorsSteeringOnServerAndKeepsCourseAtBoundaries(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	s.ProtectUntil = 0
	p.InputAngle = 0.3
	a.step()
	if math.Abs(s.TargetAngle-0.3) > 1e-9 {
		t.Fatalf("target before inversion = %v, want 0.3", s.TargetAngle)
	}

	// Pickup: the stored input is re-anchored, so the course is kept.
	a.applyOrbInvert(s)
	a.step()
	if math.Abs(s.TargetAngle-0.3) > 1e-9 {
		t.Fatalf("target right after pickup = %v, want 0.3 (course kept)", s.TargetAngle)
	}
	// A new input is mirrored by the server, whatever the client does.
	p.InputAngle = 0.5
	a.step()
	if want := math.Pi - 0.5; math.Abs(s.TargetAngle-want) > 1e-9 {
		t.Fatalf("inverted target = %v, want %v", s.TargetAngle, want)
	}
	// Refreshing an active inversion does not re-anchor again.
	a.applyOrbInvert(s)
	a.step()
	if want := math.Pi - 0.5; math.Abs(s.TargetAngle-want) > 1e-9 {
		t.Fatalf("target after refresh = %v, want %v", s.TargetAngle, want)
	}

	// Expiry: re-anchored again, the course is kept and inputs are direct.
	a.tick = s.InvertUntil - 1
	a.step()
	if want := math.Pi - 0.5; math.Abs(s.TargetAngle-want) > 1e-9 {
		t.Fatalf("target at expiry = %v, want %v (course kept)", s.TargetAngle, want)
	}
	if s.InvertUntil != 0 {
		t.Fatalf("InvertUntil = %d after expiry, want 0", s.InvertUntil)
	}
	p.InputAngle = 1.2
	a.step()
	if math.Abs(s.TargetAngle-1.2) > 1e-9 {
		t.Fatalf("target after expiry = %v, want 1.2", s.TargetAngle)
	}
}

func TestInvertExpiryAcceptsPostInversionInputOnBoundaryTick(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	s.ProtectUntil = 0
	p.InputAngle = 0.9
	a.applyOrbInvert(s)
	a.step()
	// normalizeAngle keeps negative tiny differences near 2pi.
	if want := 0.9; math.Abs(s.TargetAngle-want) > 1e-6 {
		t.Fatalf("target after pickup = %v, want %v (course kept)", s.TargetAngle, want)
	}

	// On the expiry tick the client mirrors its pointer back and sends the
	// post-inversion raw input. Expiry must re-anchor the old stored input
	// before applying this new one; otherwise it is mirrored twice and the
	// snake steers the opposite way.
	p.Input.Store(1, QuantizeInputAngle(0.9), false)
	a.tick = s.InvertUntil - 1
	a.step()
	if s.InvertUntil != 0 {
		t.Fatalf("InvertUntil = %d after expiry, want 0", s.InvertUntil)
	}
	if math.Abs(s.TargetAngle-p.InputAngle) > 1e-6 {
		t.Fatalf("target at expiry = %v, want post-inversion input %v", s.TargetAngle, p.InputAngle)
	}
}

// S18: the reverse view grows by the body reach, not to the global maximum.
func TestReverseViewRadiusCoversBodyOnly(t *testing.T) {
	a := NewArena(testConfig(), nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	normal := a.viewRadiusForSnake(s)
	a.startReverse(s)
	got := a.viewRadiusForSnake(s)
	reach := 0.0
	for _, seg := range s.Segments {
		reach = math.Max(reach, math.Sqrt(dist2(s.Head, seg)))
	}
	if want := math.Min(a.cfg.ViewRadius, normal+reach); got != want || got >= a.cfg.ViewRadius {
		t.Fatalf("reverse view radius %v, want %v (< %v)", got, want, a.cfg.ViewRadius)
	}
}
