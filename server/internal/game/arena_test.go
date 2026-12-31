package game

import (
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"testing"

	"leasy/server/internal/protocol"
)

func init() {
	// Tests address snakes by their small internal IDs on the wire too.
	netIDPreferOwner = true
}

func testConfig() Config {
	c := DefaultConfig()
	c.MaxPlayers = 100
	c.Bots = 0
	c.ArenaRadius = 16000
	c.Seed = 42
	return c
}

func TestConfigValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	c := DefaultConfig()
	c.TickRate = 0
	if err := c.Validate(); err == nil {
		t.Fatal("expected error")
	}
}

func TestTurnTowardPlayerConverges(t *testing.T) {
	vel := 0.0
	ang := 0.0
	for i := 0; i < 90; i++ {
		ang = turnTowardPlayer(ang, -0.2, &vel, 6.5, 1.0/30)
	}
	if math.Abs(angleDelta(ang, -0.2)) > 1e-3 {
		t.Fatalf("heading = %v, want -0.2", ang)
	}
}

type fakeConn struct {
	closed bool
	sent   int
	msgs   [][]byte
}

func (c *fakeConn) TrySend(msg []byte) bool {
	c.sent++
	c.msgs = append(c.msgs, append([]byte(nil), msg...))
	return true
}
func (c *fakeConn) Close() { c.closed = true }

type zoneTestConn struct{}

func (zoneTestConn) TrySend([]byte) bool { return true }
func (zoneTestConn) Close()              {}

func TestArenaRadiusExpandsWithPlayerCountsInOneSession(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.MaxPlayers = 1000
	cfg.Bots = 0
	cfg.ArenaRadius = 16000
	cfg.TickRate = 10
	cfg.SnapshotRate = 1
	cfg.Seed = 4242
	a := NewArena(cfg, nil)
	// Measure the normal growth path, not the start-up snap.
	a.tick = uint64(arenaWarmupSeconds * cfg.TickRate)

	stages := []struct {
		players int
		want    float64
	}{
		{10, 2000},
		{50, 4000},
		{100, 6000},
		{300, 16000 * (0.5 + 0.7*150.0/850.0)},
		{500, 16000 * (0.5 + 0.7*350.0/850.0)},
		{1000, 19200},
	}
	conn := &zoneTestConn{}
	var nextID uint32
	prevTarget := 1000.0
	for _, stage := range stages {
		for nextID < uint32(stage.players) {
			nextID++
			a.handleJoin(Event{
				Type:  EventJoin,
				ID:    nextID,
				Name:  "p",
				Skin:  uint8(nextID % SkinCount),
				Conn:  conn,
				Input: &InputSlot{},
			})
		}
		// The test measures zone sizing only; keep every joined snake alive.
		for _, s := range a.snakes {
			s.ProtectUntil = math.MaxUint64
		}
		if got := a.aliveSnakeCount(); got != stage.players {
			t.Fatalf("%d joined: alive snakes = %d", stage.players, got)
		}
		if got := a.targetArenaRadius(); math.Abs(got-stage.want) > 1e-6 {
			t.Fatalf("%d players target = %.4f, want %.4f", stage.players, got, stage.want)
		}
		expectedSeconds := (stage.want - prevTarget) / (cfg.ArenaRadius * arenaGrowRatePerSec)
		maxTicks := int(math.Ceil((expectedSeconds+arenaRadiusInertiaSeconds)*float64(cfg.TickRate))) + 3
		ticks := 0
		for math.Abs(a.arenaRadius-stage.want) > 1e-6 && ticks < maxTicks {
			a.step()
			ticks++
		}
		if math.Abs(a.arenaRadius-stage.want) > 1e-3 {
			t.Fatalf("%d players radius = %.4f after %d ticks, want %.4f", stage.players, a.arenaRadius, ticks, stage.want)
		}
		elapsed := float64(ticks) / float64(cfg.TickRate)
		t.Logf("players=%d snakes=%d radius=%.2f target=%.2f growth=%.2fs expected=%.2fs",
			stage.players, a.aliveSnakeCount(), a.arenaRadius, stage.want, elapsed, expectedSeconds)
		if elapsed > expectedSeconds+arenaRadiusInertiaSeconds+2.0/float64(cfg.TickRate) {
			t.Fatalf("%d players grew in %.2fs, want <= %.2fs", stage.players, elapsed, expectedSeconds+arenaRadiusInertiaSeconds+2.0/float64(cfg.TickRate))
		}
		prevTarget = stage.want
	}
}

func TestArenaRadiusScaling(t *testing.T) {
	c := testConfig()
	c.MaxPlayers = 1000
	c.Bots = 0
	c.ArenaRadius = 16000
	a := NewArena(c, nil)

	if math.Abs(a.arenaRadius-1000) > 1e-9 {
		t.Fatalf("initial radius = %v, want 1000", a.arenaRadius)
	}
	a.aliveHumans = a.aliveHumanCount()
	if got := a.targetArenaRadius(); math.Abs(got-1000) > 1e-9 {
		t.Fatalf("empty target = %v, want 1000", got)
	}
	if a.foodTarget != a.foodTargetForRadius(a.arenaRadius, 0) {
		t.Fatalf("food target = %d, want %d", a.foodTarget, a.foodTargetForRadius(a.arenaRadius, 0))
	}

	setSnakes := func(n int) {
		clear(a.snakes)
		for i := 1; i <= n; i++ {
			id := uint32(i)
			a.snakes[id] = &Snake{ID: id}
		}
	}
	for _, tc := range []struct {
		snakes int
		want   float64
	}{
		{0, 1000},
		{1, 1000},
		{2, 1000},
		{10, 2000},
		{50, 4000},
		{150, 8000},
		{575, 13600},
		{1000, 19200},
		{1001, 19200},
	} {
		setSnakes(tc.snakes)
		if tc.snakes > 0 {
			// A removed snake must not inflate the count.
			removedID := uint32(tc.snakes + 1)
			a.snakes[removedID] = &Snake{ID: removedID}
			a.removeSnake(removedID)
		}
		if got := a.aliveSnakeCount(); got != tc.snakes {
			t.Fatalf("aliveSnakeCount at %d = %d", tc.snakes, got)
		}
		if got := a.targetArenaRadius(); math.Abs(got-tc.want) > 1e-9 {
			t.Fatalf("%d snakes target = %v, want %v", tc.snakes, got, tc.want)
		}
		if tc.snakes > 0 && tc.snakes < 1000 {
			delete(a.snakes, uint32(tc.snakes+1))
		}
	}
	delete(a.snakes, 1001)
	delete(a.snakes, 1002)

	// Growth ramps up over 2 s: at 1/60 of the configured radius per second
	// the speed reaches 266.67/s and the first second covers 66.67 units.
	setSnakes(150)
	a.tick = uint64(arenaWarmupSeconds * a.cfg.TickRate) // past the start-up snap
	a.arenaRadius = 1000
	a.arenaRadiusVel = 0
	a.updateArenaRadius(1.0)
	if math.Abs(a.arenaRadius-1066.6666666666667) > 1e-6 {
		t.Fatalf("radius after growth = %v, want 1066.6667", a.arenaRadius)
	}
	if math.Abs(a.arenaRadiusVel-133.33333333333334) > 1e-6 {
		t.Fatalf("radius velocity after growth = %v, want 133.3333", a.arenaRadiusVel)
	}
	for i := 0; i < 60 && math.Abs(a.arenaRadius-8000) > 1e-9; i++ {
		a.updateArenaRadius(1.0)
	}
	if math.Abs(a.arenaRadius-8000) > 1e-9 {
		t.Fatalf("radius at 150 snakes = %v, want 8000", a.arenaRadius)
	}
	if a.arenaRadiusVel != 0 {
		t.Fatalf("radius velocity at target = %v, want 0", a.arenaRadiusVel)
	}

	// Shrink is capped by 1/5 * BaseSpeed (36 units/s) and eased in over
	// 2 s: the first second covers 9 units.
	setSnakes(2)
	a.arenaRadiusVel = 0
	a.updateArenaRadius(1.0)
	if math.Abs(a.arenaRadius-7991) > 1e-6 {
		t.Fatalf("radius after shrink = %v, want 7991", a.arenaRadius)
	}
	if math.Abs(a.arenaRadiusVel+18) > 1e-6 {
		t.Fatalf("radius velocity after shrink = %v, want -18", a.arenaRadiusVel)
	}
	for i := 0; i < 700 && math.Abs(a.arenaRadius-1000) > 1e-9; i++ {
		a.updateArenaRadius(1.0)
	}
	if math.Abs(a.arenaRadius-1000) > 1e-9 {
		t.Fatalf("radius after full shrink = %v, want 1000", a.arenaRadius)
	}

	// Bots count toward the map size together with humans.
	botCfg := testConfig()
	botCfg.MaxPlayers = 1000
	botCfg.ArenaRadius = 16000
	botCfg.Bots = 10
	ba := NewArena(botCfg, nil)
	if got := ba.aliveSnakeCount(); got != 10 {
		t.Fatalf("bot arena snakes = %d, want 10", got)
	}
	if got := ba.targetArenaRadius(); math.Abs(got-2000) > 1e-9 {
		t.Fatalf("10 bots target = %v, want 2000", got)
	}
	joinPlayer(ba, 1, 0, &fakeConn{})
	if got := ba.aliveSnakeCount(); got != 11 {
		t.Fatalf("bots + human snakes = %d, want 11", got)
	}
	if got := ba.targetArenaRadius(); math.Abs(got-2050) > 1e-9 {
		t.Fatalf("10 bots + human target = %v, want 2050", got)
	}
}

func TestArenaRadiusMovesWithSmoothedInertia(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 1000
	cfg.Bots = 0
	cfg.ArenaRadius = 16000
	a := NewArena(cfg, nil)
	setSnakes := func(n int) {
		clear(a.snakes)
		for i := 1; i <= n; i++ {
			id := uint32(i)
			a.snakes[id] = &Snake{ID: id}
		}
	}
	const dt = arenaRadiusStepSeconds
	// Past the start-up snap.
	a.tick = uint64(arenaWarmupSeconds * cfg.TickRate)
	setSnakes(150) // target 8000
	a.arenaRadius = 1000
	a.arenaRadiusVel = 0
	a.updateArenaRadius(dt)
	firstStep := a.arenaRadius - 1000
	const fullSpeed = 16000 * arenaGrowRatePerSec
	const maxStep = fullSpeed * dt
	if firstStep <= 0 || firstStep >= maxStep/4 {
		t.Fatalf("first growth step = %v, want positive and well below full-speed step %v", firstStep, maxStep)
	}
	prevVel := a.arenaRadiusVel
	for i := 0; i < 60; i++ {
		before := a.arenaRadius
		a.updateArenaRadius(dt)
		delta := a.arenaRadius - before
		if delta <= 0 || delta > maxStep+1e-9 {
			t.Fatalf("growth step %d = %v, want (0, %v]", i, delta, maxStep)
		}
		if a.arenaRadius > 8000+1e-9 {
			t.Fatalf("growth overshot target: radius=%v", a.arenaRadius)
		}
	}
	if a.arenaRadiusVel <= prevVel {
		t.Fatalf("growth velocity did not ramp up: %v -> %v", prevVel, a.arenaRadiusVel)
	}
	for i := 0; i < 3000 && math.Abs(a.arenaRadius-8000) > 1e-9; i++ {
		a.updateArenaRadius(dt)
	}
	if math.Abs(a.arenaRadius-8000) > 1e-9 || a.arenaRadiusVel != 0 {
		t.Fatalf("growth did not settle at target: radius=%v vel=%v", a.arenaRadius, a.arenaRadiusVel)
	}

	// Reversing the target keeps the old velocity for a moment: the zone
	// decelerates smoothly instead of reversing in one tick.
	setSnakes(150)
	a.arenaRadius = 4000
	a.arenaRadiusVel = 0
	for i := 0; i < 130; i++ { // >2 s: at full growth speed
		a.updateArenaRadius(dt)
	}
	if math.Abs(a.arenaRadiusVel-fullSpeed) > 1e-6 {
		t.Fatalf("growth velocity before reversal = %v, want %v", a.arenaRadiusVel, fullSpeed)
	}
	setSnakes(2) // target 1000, below the current radius
	before := a.arenaRadius
	a.updateArenaRadius(dt)
	if a.arenaRadius <= before {
		t.Fatalf("zone stopped instantly on reversal: radius %v -> %v", before, a.arenaRadius)
	}
	if a.arenaRadiusVel <= 0 || a.arenaRadiusVel >= fullSpeed {
		t.Fatalf("reversal velocity = %v, want positive but below %v", a.arenaRadiusVel, fullSpeed)
	}
	for i := 0; i < 200 && a.arenaRadiusVel >= 0; i++ {
		a.updateArenaRadius(dt)
	}
	if a.arenaRadiusVel >= 0 {
		t.Fatalf("velocity did not reverse toward shrinking: %v", a.arenaRadiusVel)
	}
}

func TestFoodTargetGrowsWithOnline(t *testing.T) {
	a := NewArena(testConfig(), nil)
	base := a.foodTargetForRadius(a.arenaRadius, 0)
	if base < 200 {
		t.Fatalf("base food target = %d, want >= 200", base)
	}
	prev := base
	for _, online := range []int{1, 10, 50, 100} {
		got := a.foodTargetForRadius(a.arenaRadius, online)
		if want := base + online*foodPerOnlinePlayer*foodBaseMultiplier; got != want {
			t.Fatalf("food target for %d online = %d, want %d", online, got, want)
		}
		if got <= prev {
			t.Fatalf("food target did not grow with online at %d", online)
		}
		prev = got
	}
	// Online above MaxPlayers is clamped just like the arena radius.
	if got, want := a.foodTargetForRadius(a.arenaRadius, 500), base+100*foodPerOnlinePlayer*foodBaseMultiplier; got != want {
		t.Fatalf("over-capacity food target = %d, want %d", got, want)
	}
}

func TestSimplifyBodyPreservesBends(t *testing.T) {
	straight := make([]Vec2, 100)
	for i := range straight {
		straight[i] = Vec2{X: float64(i) * 10, Y: 0}
	}
	_, idx := simplifyBodyIndices(straight, 88, 1.0, nil, nil)
	if len(idx) != 1 || idx[0] != len(straight)-1 {
		t.Fatalf("straight body indices = %v, want only the tail", idx)
	}

	curve := make([]Vec2, 100)
	for i := range curve {
		ang := float64(i) / float64(len(curve)-1) * 1.5
		curve[i] = Vec2{X: 500 * math.Cos(ang), Y: 500 * math.Sin(ang)}
	}
	_, idx = simplifyBodyIndices(curve, 88, 1.0, nil, nil)
	if len(idx) <= 2 || len(idx) > 88 {
		t.Fatalf("curved body indices = %d, want 3..88", len(idx))
	}
	if idx[len(idx)-1] != len(curve)-1 {
		t.Fatalf("tail index = %d, want %d", idx[len(idx)-1], len(curve)-1)
	}
	// Every dense spine point must stay within tolerance of the simplified
	// polyline (head + selected indices).
	pts := []Vec2{curve[0]}
	for _, id := range idx {
		pts = append(pts, curve[id])
	}
	for _, p := range curve {
		minDist := math.MaxFloat64
		for j := 1; j < len(pts); j++ {
			d := pointSegmentDistance(p.X, p.Y, pts[j-1].X, pts[j-1].Y, pts[j].X, pts[j].Y)
			if d < minDist {
				minDist = d
			}
		}
		if minDist > 1.0+1e-6 {
			t.Fatalf("simplified outline deviates by %v, tolerance 1.0", minDist)
		}
	}

	// A tight point cap must still be respected.
	_, idx = simplifyBodyIndices(curve, 8, 0.01, nil, nil)
	if len(idx) == 0 || len(idx) > 8 {
		t.Fatalf("capped curved body indices = %d, want 1..8", len(idx))
	}
	if idx[len(idx)-1] != len(curve)-1 {
		t.Fatalf("capped tail index = %d, want %d", idx[len(idx)-1], len(curve)-1)
	}
}

func TestBoostDrainFallsFromFiveToTwoPercentThenHalfPercent(t *testing.T) {
	a := NewArena(testConfig(), nil)
	cases := []struct {
		mass float64
		want float64
	}{
		{20, 0.05},
		{30, 0.04625},
		{40, 0.0425},
		{50, 0.03875},
		{60, 0.035},
		{70, 0.03125},
		{80, 0.0275},
		{90, 0.02375},
		{100, 0.02},
		{200, 0.019210526315789474},
		{300, 0.018421052631578947},
		{500, 0.016842105263157894},
		{1000, 0.012894736842105263},
		{1500, 0.008947368421052631},
		{1900, 0.005789473684210526},
		{2000, 0.005},
		{2500, 0.005},
		{5000, 0.005},
		{50000, 0.005},
	}
	for i, tc := range cases {
		s := a.newSnake(uint32(i+1), "snake", 0, false, Vec2{}, 0, tc.mass)
		s.Mass = tc.mass // newSnake clamps up to StartMass; test the rate at exact mass
		if got := a.boostDrainRate(s); math.Abs(got-tc.want) > 1e-12 {
			t.Fatalf("mass %v: drain rate = %v, want %v", tc.mass, got, tc.want)
		}
	}

	const dt = 1.0 / 30.0
	small := a.newSnake(100, "small", 0, false, Vec2{}, 0, a.cfg.StartMass)
	large := a.newSnake(101, "large", 0, false, Vec2{}, 0, 300)
	small.Boost = true
	large.Boost = true
	smallBefore, largeBefore := small.Mass, large.Mass
	smallRate := a.boostDrainRate(small)
	largeRate := a.boostDrainRate(large)

	a.moveSnake(small, dt)
	a.moveSnake(large, dt)

	smallLoss := smallBefore - small.Mass
	largeLoss := largeBefore - large.Mass
	wantSmall := smallBefore * smallRate * dt
	wantLarge := largeBefore * largeRate * dt
	if math.Abs(smallLoss-wantSmall) > 1e-9 {
		t.Fatalf("start-mass boost loss = %v, want %v", smallLoss, wantSmall)
	}
	if math.Abs(largeLoss-wantLarge) > 1e-9 {
		t.Fatalf("large boost loss = %v, want %v", largeLoss, wantLarge)
	}
	if largeLoss <= smallLoss {
		t.Fatalf("large snake loss %v is not greater than small loss %v", largeLoss, smallLoss)
	}

	// Absolute cap: the progressive percentage is still capped at 20 mass/s.
	justBelow := a.newSnake(102, "below", 0, false, Vec2{}, 0, 3990)
	if got, want := a.boostDrainPerSecond(justBelow), 19.95; math.Abs(got-want) > 1e-9 {
		t.Fatalf("mass 3990 drain/sec = %v, want %v", got, want)
	}
	atCap := a.newSnake(103, "cap", 0, false, Vec2{}, 0, 4000)
	if got := a.boostDrainPerSecond(atCap); math.Abs(got-20) > 1e-12 {
		t.Fatalf("mass 4000 drain/sec = %v, want 20", got)
	}
	huge := a.newSnake(104, "huge", 0, false, Vec2{}, 0, 5000)
	huge.Boost = true
	hugeBefore := huge.Mass
	a.moveSnake(huge, dt)
	if got := hugeBefore - huge.Mass; math.Abs(got-20*dt) > 1e-9 {
		t.Fatalf("huge snake boost loss = %v, want cap %v", got, 20*dt)
	}
	if got := a.boostDrainPerSecond(huge); math.Abs(got-20) > 1e-12 {
		t.Fatalf("huge snake drain/sec = %v, want 20", got)
	}

	// Default config starts at 5% at the minimum boost mass.
	if math.Abs(a.cfg.BoostDrain-0.05) > 1e-12 {
		t.Fatalf("BoostDrain = %v, want 0.05 (5%% at mass 20)", a.cfg.BoostDrain)
	}
}

func TestOwnBoostCrumbsPartiallyOffsetSmallSnakeDrain(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	s := a.newSnake(1, "worm", 0, true, Vec2{}, 0, 90)
	s.ProtectUntil = 0
	a.addSnake(s)
	startMass := s.Mass
	dt := 1.0 / float64(a.cfg.TickRate)
	dropped, remainingValue := 0.0, 0.0
	for i := 0; i < a.cfg.TickRate*60; i++ {
		a.tick++
		s.Boost = true
		// Circle tightly so the head loops back over the tail's crumbs.
		s.TargetAngle = normalizeAngle(s.Angle + 1.0)
		a.moveSnake(s, dt)
		nBefore := len(a.foods)
		a.spawnBoostCrumbs(s, dt)
		for _, f := range a.foods[nBefore:] {
			if f != nil && f.Kind == FoodBoost {
				dropped += f.Value
			}
		}
		a.eatFood()
	}
	for _, f := range a.foods {
		if f.Alive && f.Kind == FoodBoost {
			remainingValue += f.Value
		}
	}
	eaten := dropped - remainingValue
	if dropped <= 0 || eaten <= dropped*0.5 {
		t.Fatalf("own boost crumbs collected = %v of %v, want > 50%%", eaten, dropped)
	}
	// At mass 90 the 2.375%/s drain is larger than the collected crumbs, so
	// boosting no longer grows the snake; crumbs still offset a large part of
	// the loss and the snake must not collapse toward MinBoostMass quickly.
	if gain := s.Mass - startMass; gain >= 0 || gain <= -40 {
		t.Fatalf("mass change over 60s = %v from %v, want moderate net loss", gain, startMass)
	}
}

func TestHeadCollisionsOnlyCountInFrontHalf(t *testing.T) {
	newPair := func(sHead, oHead Vec2, sAngle, oAngle float64, oSegments []Vec2) (*Arena, *Snake, *Snake) {
		a := NewArena(testConfig(), nil)
		s := a.newSnake(1, "s", 0, false, sHead, sAngle, 30)
		o := a.newSnake(2, "o", 0, false, oHead, oAngle, 30)
		s.Segments = []Vec2{sHead}
		if oSegments == nil {
			oSegments = []Vec2{oHead}
		}
		o.Segments = oSegments
		s.ProtectUntil, o.ProtectUntil = 0, 0
		a.snakes = map[uint32]*Snake{1: s, 2: o}
		a.rebuildOrder()
		a.segGrid.reset()
		a.indexSnake(s)
		a.indexSnake(o)
		a.tick = 1
		return a, s, o
	}

	t.Run("body behind the head diameter does not collide", func(t *testing.T) {
		oHead := Vec2{X: -500, Y: 300}
		a, _, _ := newPair(Vec2{}, oHead, 0, 0, []Vec2{oHead, {X: -25, Y: 0}})
		a.detectCollisions()
		if killer, dead := a.deaths[1]; dead {
			t.Fatalf("snake died from a rear head touch, killer=%d", killer)
		}
	})

	t.Run("body in front of the head collides", func(t *testing.T) {
		oHead := Vec2{X: -500, Y: 300}
		a, _, _ := newPair(Vec2{}, oHead, 0, 0, []Vec2{oHead, {X: 10, Y: 0}})
		a.detectCollisions()
		if killer, dead := a.deaths[1]; !dead || killer != 2 {
			t.Fatalf("front head contact death = %d (dead=%v), want killer 2", killer, dead)
		}
	})

	t.Run("non-mutual head contact kills only the hitting snake", func(t *testing.T) {
		// Both face +x. At distance 18 the 120° sectors do not reach each
		// other, and the visible overlap (7.5) is below the 10-unit cap, but
		// snake 1's scaled nose still touches snake 2's head disk, so only
		// snake 1 crashes.
		a, _, _ := newPair(Vec2{}, Vec2{X: 18, Y: 0}, 0, 0, nil)
		a.detectCollisions()
		if killer, dead := a.deaths[1]; !dead || killer != 2 {
			t.Fatalf("hitting snake death = %d (dead=%v), want killer 2", killer, dead)
		}
		if killer, dead := a.deaths[2]; dead {
			t.Fatalf("rear-hit snake died unexpectedly, killer=%d", killer)
		}
	})
}

func TestHumanKillerGetsCombinedKillNotice(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	a.tick = 20
	v1 := a.newSnake(900, "Victim One", 0, true, Vec2{X: 100}, 0, 30)
	v2 := a.newSnake(901, "Victim Two", 0, true, Vec2{X: 200}, 0, 30)
	a.addSnake(v1)
	a.addSnake(v2)
	a.deaths[900] = 1
	a.deaths[901] = 1
	a.applyDeaths()
	var notices []string
	for _, m := range conn.msgs {
		if len(m) > 0 && m[0] == protocol.MsgKillNotice {
			r := &protocol.Reader{B: m, Off: 1}
			notices = append(notices, r.Str())
		}
	}
	if len(notices) != 1 || notices[0] != "Victim One, Victim Two" {
		t.Fatalf("kill notices = %q, want one combined message %q", notices, "Victim One, Victim Two")
	}
}

func TestHumanKillerGetsKillNotice(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	a.tick = 20
	victim := a.newSnake(900, "Victim", 0, true, Vec2{X: 100}, 0, 30)
	a.addSnake(victim)
	a.deaths[900] = 1
	a.applyDeaths()
	var got string
	for _, m := range conn.msgs {
		if len(m) > 0 && m[0] == protocol.MsgKillNotice {
			r := &protocol.Reader{B: m, Off: 1}
			got = r.Str()
		}
	}
	if got != "Victim" {
		t.Fatalf("kill notice = %q, want %q", got, "Victim")
	}
}

func TestHeadOnCollisionHasSingleWinner(t *testing.T) {
	cases := []struct {
		name  string
		mass1 float64
		mass2 float64
	}{
		{name: "heavier first", mass1: 200, mass2: 30},
		{name: "heavier second", mass1: 30, mass2: 200},
		{name: "slightly heavier first", mass1: 60, mass2: 40},
		{name: "slightly heavier second", mass1: 40, mass2: 60},
		{name: "equal mass", mass1: 30, mass2: 30},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := NewArena(testConfig(), nil)
			s1 := a.newSnake(1, "One", 0, false, Vec2{X: -1, Y: 0}, 0, tc.mass1)
			s2 := a.newSnake(2, "Two", 1, false, Vec2{X: 1, Y: 0}, math.Pi, tc.mass2)
			s1.Head = Vec2{X: -1, Y: 0}
			s2.Head = Vec2{X: 1, Y: 0}
			s1.Segments[0] = s1.Head
			s2.Segments[0] = s2.Head
			s1.ProtectUntil, s2.ProtectUntil = 0, 0
			conn1, conn2 := &fakeConn{}, &fakeConn{}
			a.snakes = map[uint32]*Snake{1: s1, 2: s2}
			a.players = map[uint32]*Player{
				1: {ID: 1, Name: "One", Conn: conn1, Alive: true},
				2: {ID: 2, Name: "Two", Conn: conn2, Alive: true},
			}
			a.rebuildOrder()
			a.segGrid.reset()
			a.indexSnake(s1)
			a.indexSnake(s2)

			a.tick = 1
			a.detectCollisions()
			a.applyDeaths()

			if len(a.snakes) != 1 {
				t.Fatalf("alive snakes = %d, want exactly one winner", len(a.snakes))
			}
			winnerID := uint32(1)
			if a.snakes[2] != nil {
				winnerID = 2
			}
			loserID := uint32(3) - winnerID
			winnerMass := tc.mass1
			loserMass := tc.mass2
			if winnerID == 2 {
				winnerMass, loserMass = tc.mass2, tc.mass1
			}
			if a.players[loserID].Alive {
				t.Fatalf("loser %d is still alive", loserID)
			}
			loserConn := conn1
			if loserID == 2 {
				loserConn = conn2
			}
			wantName := "One"
			if winnerID == 2 {
				wantName = "Two"
			}
			var killerID uint32
			sawDeath := false
			for _, msg := range loserConn.msgs {
				if len(msg) > 15 && msg[0] == protocol.MsgDeath {
					sawDeath = true
					killerID = uint32(binary.LittleEndian.Uint16(msg[3:5]))
					nameLen := int(msg[14])
					if 15+nameLen > len(msg) {
						t.Fatalf("truncated killer name in death message")
					}
					if name := string(msg[15 : 15+nameLen]); name != wantName {
						t.Fatalf("killer name = %q, want %q", name, wantName)
					}
				}
			}
			if !sawDeath || killerID != winnerID {
				t.Fatalf("loser death killer = %d (saw=%v), want %d", killerID, sawDeath, winnerID)
			}
			deathMsg := loserConn.msgs[len(loserConn.msgs)-1]
			for _, m := range loserConn.msgs {
				if len(m) > 0 && m[0] == protocol.MsgDeath {
					deathMsg = m
				}
			}
			wantCause := protocol.DeathCauseHeadOnEqual
			switch {
			case loserMass < winnerMass:
				wantCause = protocol.DeathCauseHeadOnSmaller
			case loserMass > winnerMass:
				wantCause = protocol.DeathCauseHeadOnLarger
			}
			wantChance := uint8(math.Round(headOnWinChance(loserMass, winnerMass) * 100))
			if cause := deathMsg[len(deathMsg)-2]; cause != wantCause {
				t.Fatalf("head-on death cause = %d, want %d", cause, wantCause)
			}
			if chance := deathMsg[len(deathMsg)-1]; chance != wantChance {
				t.Fatalf("head-on win chance = %d%%, want %d%%", chance, wantChance)
			}

			// The pop animation rides in the viewers' next snapshots.
			logged := false
			for _, e := range a.deathLog {
				logged = logged || (e.id == loserID && e.netID == a.netIDs.owner[loserID])
			}
			if !logged {
				t.Fatalf("loser %d missing from the death log %+v", loserID, a.deathLog)
			}
		})
	}
}

// headOnWinChance is the chance of the first of two snakes.
func headOnWinChance(firstMass, secondMass float64) float64 {
	if firstMass < secondMass {
		return 1 - headOnWinChance(secondMass, firstMass)
	}
	w := headOnWeight(firstMass / secondMass)
	return w / (1 + w)
}

// Three and more heads meeting at once are decided by one weighted draw: the
// position in the member list must not matter.
func TestHeadOnClusterOdds(t *testing.T) {
	const runs = 60000
	cases := []struct {
		masses []float64
		want   []float64
	}{
		{[]float64{100, 100}, []float64{0.5, 0.5}},
		{[]float64{300, 100}, []float64{2.0 / 3, 1.0 / 3}},
		{[]float64{100, 100, 100}, []float64{1.0 / 3, 1.0 / 3, 1.0 / 3}},
		{[]float64{300, 100, 100}, []float64{0.5, 0.25, 0.25}},
		{[]float64{1000, 100, 100, 100}, []float64{0.5, 1.0 / 6, 1.0 / 6, 1.0 / 6}},
	}
	for _, tc := range cases {
		cfg := testConfig()
		cfg.Seed = 5
		a := NewArena(cfg, nil)
		c := newCollisionScratch()
		for i, mass := range tc.masses {
			id := uint32(i + 1)
			a.snakes[id] = a.newSnake(id, "x", 0, false, Vec2{}, 0, mass)
			c.members = append(c.members, id)
		}
		wins := make([]int, len(tc.masses)+1)
		for i := 0; i < runs; i++ {
			wins[a.drawClusterWinner(&c)]++
		}
		if wins[0] != 0 {
			t.Fatalf("%v: %d draws without a winner", tc.masses, wins[0])
		}
		for i, want := range tc.want {
			id := uint32(i + 1)
			if got := c.clusterChance[id]; math.Abs(got-want) > 1e-9 {
				t.Errorf("%v: reported chance of snake %d = %v, want %v", tc.masses, id, got, want)
			}
			if got := float64(wins[id]) / runs; math.Abs(got-want) > 0.01 {
				t.Errorf("%v: snake %d won %.3f of the draws, want %.3f", tc.masses, id, got, want)
			}
		}
	}
}

func TestHeadOnWinChanceByMassRatio(t *testing.T) {
	const eps = 1e-9
	ratioTwoWeight := 1 + (2-headOnEqualRatio)/(headOnMidRatio-headOnEqualRatio)
	ratioTwo := ratioTwoWeight / (1 + ratioTwoWeight)
	cases := []struct {
		name       string
		firstMass  float64
		secondMass float64
		want       float64
	}{
		{name: "equal", firstMass: 30, secondMass: 30, want: 0.5},
		{name: "approximately equal", firstMass: 36, secondMass: 30, want: 0.5},
		{name: "x3 gives 2:1", firstMass: 90, secondMass: 30, want: 2.0 / 3.0},
		{name: "reverse x3", firstMass: 30, secondMass: 90, want: 1.0 / 3.0},
		{name: "x10 gives 3:1", firstMass: 300, secondMass: 30, want: 0.75},
		{name: "reverse x10", firstMass: 30, secondMass: 300, want: 0.25},
		{name: "above x10 capped at 3:1", firstMass: 3000, secondMass: 30, want: 0.75},
		{name: "between x1.25 and x3", firstMass: 60, secondMass: 30, want: ratioTwo},
		{name: "between x3 and x10", firstMass: 195, secondMass: 30, want: 5.0 / 7.0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := headOnWinChance(tc.firstMass, tc.secondMass); math.Abs(got-tc.want) > eps {
				t.Fatalf("headOnWinChance(%v, %v) = %v, want %v", tc.firstMass, tc.secondMass, got, tc.want)
			}
		})
	}
}

func TestBotsSeekFood(t *testing.T) {
	for _, difficulty := range []BotDifficulty{BotMedium, BotSmart, BotPro, BotSuper} {
		a := NewArena(testConfig(), nil)
		// Clear random ambient food so only the test pellet remains.
		a.foods = nil
		a.foodByID = make(map[uint32]*Food)
		a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
		a.foodAlive, a.ambientAlive = 0, 0
		if a.spawnFood(Vec2{X: 300, Y: 0}, 5, 0, FoodAmbient) == nil {
			t.Fatal("failed to spawn test food")
		}
		s := &Snake{ID: 1, Name: "bot", Head: Vec2{X: 0, Y: 0}, Angle: 0, TargetAngle: 0, Mass: a.cfg.StartMass}
		b := &Bot{ID: 1, Difficulty: difficulty}
		a.snakes = map[uint32]*Snake{1: s}
		a.bots = map[uint32]*Bot{1: b}
		a.botList = []*Bot{b}

		a.updateBots()

		// Pellets sit on the wire grid (<0.1 unit off the requested spot).
		if math.Abs(angleDelta(s.TargetAngle, 0)) > 1e-3 {
			t.Fatalf("%s bot target angle = %v, want 0 (toward food)", difficulty, s.TargetAngle)
		}
	}
}

func TestBotsPrioritizeNearbyLargeFood(t *testing.T) {
	for _, difficulty := range []BotDifficulty{BotMedium, BotSmart, BotPro, BotSuper} {
		a := NewArena(testConfig(), nil)
		a.foods = nil
		a.foodByID = make(map[uint32]*Food)
		a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
		a.foodAlive, a.ambientAlive = 0, 0
		if a.spawnFood(Vec2{X: 150, Y: 0}, 0.1, 0, FoodAmbient) == nil {
			t.Fatal("failed to spawn small food")
		}
		if a.spawnFood(Vec2{X: 300, Y: 150}, 1.0, 0, FoodCorpse) == nil {
			t.Fatal("failed to spawn large food")
		}
		s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 40)
		b := &Bot{ID: 1, Difficulty: difficulty}
		a.snakes = map[uint32]*Snake{1: s}
		a.bots = map[uint32]*Bot{1: b}
		a.botList = []*Bot{b}
		a.updateBots()
		want := math.Atan2(150, 300)
		if math.Abs(angleDelta(b.WantAngle, want)) > 1e-3 {
			t.Fatalf("%s bot target angle = %v, want toward large food %v", difficulty, b.WantAngle, want)
		}
	}
}

func TestBotActionsLimitedToThreePerSecond(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 100)
	b := &Bot{ID: 1, Difficulty: BotPro}
	a.snakes = map[uint32]*Snake{1: s}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	const ticks = 90
	acts := make([]bool, ticks)
	a.tick = 100
	for i := 0; i < ticks; i++ {
		prev := b.NextThink
		a.tick = 100 + uint64(i)
		a.updateBots()
		if b.NextThink != prev {
			acts[i] = true
		}
	}
	total := 0
	for i := 0; i < ticks; i++ {
		if acts[i] {
			total++
		}
	}
	if total < 3 {
		t.Fatalf("bot made only %d actions in 3s, expected regular decisions", total)
	}
	for start := 0; start+a.cfg.TickRate <= ticks; start++ {
		n := 0
		for i := start; i < start+a.cfg.TickRate; i++ {
			if acts[i] {
				n++
			}
		}
		if n > 3 {
			t.Fatalf("bot made %d actions within 1 second at tick %d", n, 100+start)
		}
	}
}

func TestSuperBotHuntsEncirclesAndUsesSlow(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "Super", 0, true, Vec2{}, 0, 100)
	prey := a.newSnake(2, "Prey", 0, true, Vec2{X: 0, Y: 160}, 0, 50)
	s.ProtectUntil, prey.ProtectUntil = 0, 0
	b := &Bot{ID: 1, Difficulty: BotSuper}
	a.snakes = map[uint32]*Snake{1: s, 2: prey}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	a.rebuildOrder()
	a.segGrid.reset()
	a.indexSnake(s)
	a.indexSnake(prey)
	a.tick = 100
	s.StopReadyAt = 0

	a.thinkSuper(b, s)
	if b.TargetID != 2 {
		t.Fatalf("super target = %d, want prey 2", b.TargetID)
	}
	if b.OrbitDir != 1 && b.OrbitDir != -1 {
		t.Fatalf("super orbit direction = %v, want +/-1", b.OrbitDir)
	}
	if !a.snakeSlowed(s) {
		t.Fatal("super bot should use slow ability when cutting tightly around prey")
	}
}

func TestSuperBotBoostsWhileHunting(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "Super", 0, true, Vec2{}, 0, 100)
	prey := a.newSnake(2, "Prey", 0, true, Vec2{X: 550, Y: 300}, 0, 50)
	s.ProtectUntil, prey.ProtectUntil = 0, 0
	b := &Bot{ID: 1, Difficulty: BotSuper}
	a.snakes = map[uint32]*Snake{1: s, 2: prey}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	a.rebuildOrder()
	a.segGrid.reset()
	a.indexSnake(s)
	a.indexSnake(prey)
	a.tick = 100
	s.StopReadyAt = 0

	a.thinkSuper(b, s)
	if b.TargetID != 2 || !b.WantBoost {
		t.Fatalf("super hunt target=%d boost=%v, want prey 2 and boost", b.TargetID, b.WantBoost)
	}
}

func TestSuperBotEscapesArenaWall(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 32000 // one snake: initial playable radius is base/16 = 2000
	a := NewArena(cfg, nil)
	b := &Bot{ID: 0x80000000, Name: "Wall", Difficulty: BotSuper}
	s := a.newSnake(b.ID, b.Name, 0, true, Vec2{X: 0, Y: 1900}, math.Pi/2, 100)
	s.ProtectUntil = 0
	b.WantAngle = s.Angle
	b.HasWant = true
	b.NextThink = 0
	a.bots[b.ID] = b
	a.botList = append(a.botList, b)
	a.addSnake(s)

	for i := 0; i < 180; i++ {
		a.lastHumanTick = a.tick
		a.step()
		if a.snakes[b.ID] == nil {
			t.Fatalf("super bot died against the arena wall at tick %d", i)
		}
	}
}

func TestSuperBotSteersClearOfBodyAhead(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.arenaRadius = 2000
	s := a.newSnake(1, "Super", 0, true, Vec2{X: -160, Y: 0}, 0, 100)
	other := a.newSnake(2, "Wall", 0, true, Vec2{X: 0, Y: 200}, math.Pi/2, 300)
	s.ProtectUntil, other.ProtectUntil = 0, 0
	b := &Bot{ID: 1, Difficulty: BotSuper, WantAngle: s.Angle, HasWant: true}
	a.snakes = map[uint32]*Snake{1: s, 2: other}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	a.rebuildOrder()
	a.segGrid.reset()
	for _, sn := range a.order {
		a.indexSnake(sn)
	}
	a.tick = 100

	a.thinkSuper(b, s)
	a.collectSuperObstacles(s)
	ev := a.evalSuperPath(s, b.WantAngle, a.cfg.BaseSpeed)
	if ev.collision {
		t.Fatalf("super bot chose a colliding path: wantAngle=%v eval=%+v", b.WantAngle, ev)
	}
	if b.WantBoost {
		t.Fatal("super bot tried to boost toward a body blocking its path")
	}
}

func TestSuperBotSteersClearOfBombAhead(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.arenaRadius = 2000
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	if a.spawnFood(Vec2{X: 200, Y: 0}, 5, 0, FoodAmbient) == nil {
		t.Fatal("failed to spawn target food")
	}
	s := a.newSnake(1, "Super", 0, true, Vec2{X: -120, Y: 0}, 0, 100)
	s.ProtectUntil = 0
	b := &Bot{ID: 1, Difficulty: BotSuper, WantAngle: s.Angle, HasWant: true}
	a.snakes = map[uint32]*Snake{1: s}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	a.rebuildOrder()
	a.segGrid.reset()
	a.indexSnake(s)
	a.tick = 100
	a.orbs = []*Orb{{ID: 9, Pos: Vec2{X: 0, Y: 0}, Type: OrbTypeBomb, Alive: true}}

	a.thinkSuper(b, s)
	a.collectSuperObstacles(s)
	ev := a.evalSuperPath(s, b.WantAngle, a.cfg.BaseSpeed)
	if ev.collision {
		t.Fatalf("super bot chose a path into a bomb: wantAngle=%v eval=%+v", b.WantAngle, ev)
	}
	if b.WantBoost {
		t.Fatal("super bot tried to boost near a bomb")
	}
}

func TestSuperBotBoostStopsAbove500Mass(t *testing.T) {
	a := NewArena(testConfig(), nil)
	low := a.newSnake(1, "low", 0, true, Vec2{}, 0, 500)
	high := a.newSnake(2, "high", 0, true, Vec2{}, 0, 501)
	if !a.superBoostAllowed(low) {
		t.Fatalf("super bot at mass 500 should be allowed to boost")
	}
	if a.superBoostAllowed(high) {
		t.Fatalf("super bot above mass 500 must not be allowed to boost")
	}

	// A live boost is dropped immediately once the super bot crosses 500 mass.
	b := &Bot{ID: 2, Difficulty: BotSuper, WantBoost: true, HasWant: true, WantAngle: 0}
	high.Boost = true
	a.bots[2] = b
	a.applyBotControl(b, high, 1.0/30.0)
	if high.Boost {
		t.Fatal("super bot kept boosting above 500 mass")
	}
}

func TestSuperBotActionsAtTenPerSecond(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 100)
	b := &Bot{ID: 1, Difficulty: BotSuper}
	a.snakes = map[uint32]*Snake{1: s}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	a.tick = 100
	acts := 0
	prev := b.NextThink
	for i := 0; i < 90; i++ {
		a.tick = 100 + uint64(i)
		a.updateBots()
		if b.NextThink != prev {
			acts++
			prev = b.NextThink
		}
	}
	if acts < 15 {
		t.Fatalf("super bot actions in 3s = %d, want near 30 (10/s)", acts)
	}
}

func TestBotDeathRecordedForDailyTop(t *testing.T) {
	a := NewArena(testConfig(), nil)
	sink := &recordingSink{}
	a.SetStatsSink(sink)
	joinPlayer(a, 1, 77, &fakeConn{})
	human := a.players[1]
	human.Name = "Killer"
	human.Skin = 4

	bot := &Bot{ID: 0x80000005, Name: "Super", Skin: 3, Difficulty: BotSuper}
	a.bots[bot.ID] = bot
	a.botList = append(a.botList, bot)
	s := a.newSnake(bot.ID, bot.Name, bot.Skin, true, Vec2{X: 1000, Y: 1000}, 0, 85)
	a.addSnake(s)
	wantScore := s.Score()
	a.deaths[bot.ID] = 1
	a.applyDeaths()

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.results) != 1 {
		t.Fatalf("bot death results = %+v, want one", sink.results)
	}
	got := sink.results[0]
	if got.ProfileID != bot.ID || got.Name != "Super" || got.Skin != 3 || got.Score != wantScore {
		t.Fatalf("bot result = %+v, want profile=%d name=Super skin=3 score=%d", got, bot.ID, wantScore)
	}
	if got.KillerProfileID != 77 || got.KillerName != "Killer" || got.KillerSkin != 4 {
		t.Fatalf("bot victim killer = %+v, want human profile 77", got)
	}
}

func TestLiveBotScoresReportedForDailyTop(t *testing.T) {
	a := NewArena(testConfig(), nil)
	sink := &recordingSink{}
	a.SetStatsSink(sink)
	super := &Bot{ID: 0x80000000, Name: "SuperLive", Skin: 2, Difficulty: BotSuper}
	regular := &Bot{ID: 0x80000001, Name: "RegularLive", Skin: 1, Difficulty: BotMedium}
	disabled := &Bot{ID: 0x80000002, Name: "Disabled", Difficulty: BotMedium, Disabled: true}
	a.bots[super.ID] = super
	a.bots[regular.ID] = regular
	a.bots[disabled.ID] = disabled
	a.botList = []*Bot{super, regular, disabled}
	a.addSnake(a.newSnake(super.ID, super.Name, super.Skin, true, Vec2{X: 10}, 0, 120))
	a.addSnake(a.newSnake(regular.ID, regular.Name, regular.Skin, true, Vec2{X: 20}, 0, 45))

	a.reportLiveBotScores()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.results) != 2 {
		t.Fatalf("live bot results = %+v, want 2", sink.results)
	}
	seen := map[uint32]GameResult{}
	for _, r := range sink.results {
		if !r.Live || r.Score == 0 || r.Skin == 0 && r.Name == "" {
			t.Fatalf("bad live bot result %+v", r)
		}
		seen[r.ProfileID] = r
	}
	if r, ok := seen[super.ID]; !ok || r.Name != "SuperLive" || r.Score != 1200 {
		t.Fatalf("super live result = %+v ok=%v", r, ok)
	}
	if _, ok := seen[disabled.ID]; ok {
		t.Fatal("disabled bot was reported to daily top")
	}
}

func TestBotKillCreditedInHumanDeathResult(t *testing.T) {
	a := NewArena(testConfig(), nil)
	sink := &recordingSink{}
	a.SetStatsSink(sink)
	joinPlayer(a, 1, 99, &fakeConn{})

	bot := &Bot{ID: 0x80000007, Name: "Hunter", Skin: 2, Difficulty: BotSuper}
	a.bots[bot.ID] = bot
	a.botList = append(a.botList, bot)
	killer := a.newSnake(bot.ID, bot.Name, bot.Skin, true, Vec2{X: 1200, Y: 0}, 0, 120)
	a.addSnake(killer)
	a.deaths[1] = bot.ID
	a.applyDeaths()

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.results) != 1 {
		t.Fatalf("human death results = %+v, want one", sink.results)
	}
	got := sink.results[0]
	if got.ProfileID != 99 || got.KillerProfileID != bot.ID ||
		got.KillerName != "Hunter" || got.KillerSkin != 2 {
		t.Fatalf("human death result = %+v, want bot killer %d (Hunter)", got, bot.ID)
	}
}

func TestSlowAbility(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "slower", Conn: &fakeConn{}})
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	a.tick = 10
	s.TargetAngle = s.Angle
	s.Boost = false

	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 || s.StopReadyAt != 190 {
		t.Fatalf("slow ticks = %d/%d, want 40/190", s.StopUntil, s.StopReadyAt)
	}
	if !a.snakeSlowed(s) {
		t.Fatal("snake should be slowed")
	}

	// Slowed base tick: speed eases toward half speed with inertia, no drain.
	start := s.Head
	massBefore := s.Mass
	speedBefore := s.Speed
	a.tick = 11
	a.moveSnake(s, 1.0/30.0)
	if !(s.Speed < speedBefore && s.Speed > a.cfg.BaseSpeed*0.5) {
		t.Fatalf("slowed base speed = %v, want between half and base", s.Speed)
	}
	if d := math.Hypot(s.Head.X-start.X, s.Head.Y-start.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("slowed base step = %v, want %v", d, s.Speed/30.0)
	}
	if s.Boosting || s.Mass != massBefore {
		t.Fatalf("slowed snake boosted=%v mass=%v, want %v", s.Boosting, s.Mass, massBefore)
	}

	// Slowed boost tick: boost stays active, speed eases toward half boost and
	// mass drain starts immediately.
	s.Boost = true
	a.tick = 12
	prev := s.Head
	massBefore = s.Mass
	speedBefore = s.Speed
	boostRate := a.boostDrainRate(s)
	a.moveSnake(s, 1.0/30.0)
	wantBoost := a.cfg.BoostSpeed * 0.5
	if !(s.Speed < speedBefore && s.Speed > wantBoost) {
		t.Fatalf("slowed boost speed = %v, want easing toward %v", s.Speed, wantBoost)
	}
	if d := math.Hypot(s.Head.X-prev.X, s.Head.Y-prev.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("slowed boost step = %v, want %v", d, s.Speed/30.0)
	}
	if !s.Boosting {
		t.Fatal("boost should stay active while slowed")
	}
	if want := massBefore - massBefore*boostRate/30.0; math.Abs(s.Mass-want) > 1e-6 {
		t.Fatalf("mass after slowed boost = %v, want %v", s.Mass, want)
	}

	// Finish the remaining 28 slowed ticks (1..30 total = 1 second).
	for tick := 13; tick <= 40; tick++ {
		a.tick = uint64(tick)
		a.moveSnake(s, 1.0/30.0)
	}
	if math.Abs(s.Speed-wantBoost) > 0.5 {
		t.Fatalf("slowed boost speed = %v, want ~%v", s.Speed, wantBoost)
	}

	// Still slowed at tick 40; ability cannot be reused during cooldown.
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 {
		t.Fatalf("reactivated while slowed: StopUntil=%d", s.StopUntil)
	}

	// Tick 41 eases back toward full base speed, not snapping instantly.
	s.Boost = false
	a.tick = 41
	prev = s.Head
	a.moveSnake(s, 1.0/30.0)
	if !(s.Speed > a.cfg.BaseSpeed*0.5 && s.Speed < a.cfg.BaseSpeed) {
		t.Fatalf("speed after slow = %v, want between half and full base", s.Speed)
	}
	if d := math.Hypot(s.Head.X-prev.X, s.Head.Y-prev.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("full speed step after slow = %v, want %v", d, s.Speed/30.0)
	}

	// Cooldown ends 6 seconds after activation (tick 190).
	a.tick = 189
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 {
		t.Fatalf("reactivated before cooldown: StopUntil=%d", s.StopUntil)
	}
	a.tick = 190
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 220 || s.StopReadyAt != 370 {
		t.Fatalf("second slow ticks = %d/%d, want 220/370", s.StopUntil, s.StopReadyAt)
	}
}

func TestBotRoster(t *testing.T) {
	c := testConfig()
	c.Bots = 150
	a := NewArena(c, nil)
	if len(a.bots) != 150 {
		t.Fatalf("bots = %d, want 150", len(a.bots))
	}
	if len(a.snakes) != 150 {
		t.Fatalf("bot snakes = %d, want 150", len(a.snakes))
	}

	counts := map[BotDifficulty]int{}
	names := make(map[string]bool, 150)
	superNames := make(map[string]bool, botSuperCount)
	pool := make(map[string]bool, len(superBotNamePool))
	for _, name := range superBotNamePool {
		pool[name] = true
	}
	for _, b := range a.bots {
		counts[b.Difficulty]++
		s := a.snakes[b.ID]
		if s == nil || s.Mass != c.StartMass {
			t.Fatalf("bot %s spawn mass = %v, want %v", b.Name, s.Mass, c.StartMass)
		}
		if b.Name == "" || strings.HasPrefix(b.Name, "Bot ") {
			t.Fatalf("bot name %q does not look like a player", b.Name)
		}
		if len(b.Name) > maxBotNameLen {
			t.Fatalf("bot name %q is longer than %d", b.Name, maxBotNameLen)
		}
		if names[b.Name] {
			t.Fatalf("duplicate bot name %q", b.Name)
		}
		names[b.Name] = true
		if b.Difficulty == BotSuper {
			if !pool[b.Name] {
				t.Fatalf("super bot name %q is not from the AI model pool", b.Name)
			}
			superNames[b.Name] = true
		}
	}
	if counts[BotSuper] != 3 {
		t.Fatalf("super bots = %d, want 3", counts[BotSuper])
	}
	if len(superNames) != botSuperCount {
		t.Fatalf("super bot names = %v, want %d distinct names", superNames, botSuperCount)
	}
	for _, d := range []BotDifficulty{BotMedium, BotSmart, BotPro} {
		if counts[d] != 49 {
			t.Fatalf("%s bots = %d, want 49", d, counts[d])
		}
	}
}

func TestSuperOnlyThreeBotRoster(t *testing.T) {
	c := testConfig()
	c.Bots = botSuperCount
	a := NewArena(c, nil)
	if len(a.bots) != botSuperCount || len(a.snakes) != botSuperCount {
		t.Fatalf("bots=%d snakes=%d, want %d", len(a.bots), len(a.snakes), botSuperCount)
	}
	for _, b := range a.bots {
		if b.Difficulty != BotSuper {
			t.Fatalf("bot %s difficulty = %s, want super", b.Name, b.Difficulty)
		}
	}
	// A large human crowd must not strip the super-only arena of its bots.
	for i := 1; i <= 500; i++ {
		a.players[uint32(i)] = &Player{ID: uint32(i), Alive: true}
	}
	a.aliveHumans = a.aliveHumanCount()
	if got := a.targetBotCount(); got != botSuperCount {
		t.Fatalf("targetBotCount with 500 humans = %d, want %d", got, botSuperCount)
	}
}

func TestSuperBotNamesChangeBetweenRosters(t *testing.T) {
	combos := map[string]bool{}
	for seed := int64(1); seed <= 12; seed++ {
		c := testConfig()
		c.Bots = botSuperCount
		c.Seed = seed
		a := NewArena(c, nil)
		names := make([]string, 0, botSuperCount)
		for _, b := range a.bots {
			names = append(names, b.Name)
		}
		sort.Strings(names)
		combos[strings.Join(names, ",")] = true
	}
	if len(combos) < 2 {
		t.Fatalf("super bot names never varied across seeded rosters: %v", combos)
	}
}

func TestTargetBotCountScaling(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Bots = 150
	cfg.MaxPlayers = 1000
	a := &Arena{cfg: cfg, players: make(map[uint32]*Player)}
	cases := []struct {
		humans int
		want   int
	}{
		{0, 150},
		{100, 150},
		{149, 150},
		{150, 140},
		{199, 140},
		{200, 130},
		{249, 130},
		{250, 120},
		{299, 120},
		{300, 110},
		{349, 110},
		{350, 100},
		{400, 90},
		{450, 80},
		{500, 70},
		{550, 60},
		{600, 50},
		{650, 40},
		{700, 30},
		{750, 20},
		{800, 10},
		{849, 10},
		{850, 0},
		{1000, 0},
	}
	for _, tc := range cases {
		clear(a.players)
		for i := 0; i < tc.humans; i++ {
			id := uint32(i + 1)
			a.players[id] = &Player{ID: id, Alive: true}
		}
		a.aliveHumans = a.aliveHumanCount()
		if got := a.targetBotCount(); got != tc.want {
			t.Fatalf("targetBotCount(%d humans) = %d, want %d", tc.humans, got, tc.want)
		}
	}
}

func TestSyncBotCountDisablesAndRestoresBots(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 5
	cfg.MaxPlayers = 200
	a := NewArena(cfg, nil)
	if got := a.activeBotCount(); got != 5 {
		t.Fatalf("initial active bots = %d, want 5", got)
	}
	for i := 0; i < 150; i++ {
		id := uint32(1000 + i)
		a.players[id] = &Player{ID: id, Alive: true}
	}
	// 150 humans, base 5 bots: formula drops 10, clamped to 0.
	a.aliveHumans = a.aliveHumanCount()
	a.syncBotCount()
	if got := a.activeBotCount(); got != 0 {
		t.Fatalf("active bots with 150 humans = %d, want 0", got)
	}
	for _, b := range a.botList {
		if a.snakes[b.ID] != nil {
			t.Fatalf("disabled bot %d still has a snake", b.ID)
		}
	}

	for i := 100; i < 150; i++ {
		delete(a.players, uint32(1000+i))
	}
	a.tick = 1000
	a.aliveHumans = a.aliveHumanCount()
	a.syncBotCount()
	if got := a.activeBotCount(); got != 5 {
		t.Fatalf("active bots with 100 humans = %d, want 5", got)
	}
	for i := 0; i < 10; i++ {
		a.tick++
		a.updateBots()
	}
	botSnakes := 0
	for _, b := range a.botList {
		if a.snakes[b.ID] != nil {
			botSnakes++
		}
	}
	if botSnakes != 5 {
		t.Fatalf("restored bot snakes = %d, want 5", botSnakes)
	}
}

func TestProfileTakeover(t *testing.T) {
	a := NewArena(testConfig(), nil)
	first := &fakeConn{}
	a.handleJoin(Event{Type: EventJoin, ID: 1, ProfileID: 77, Name: "A", Conn: first})
	if a.players[1] == nil {
		t.Fatal("first player not joined")
	}
	second := &fakeConn{}
	a.handleJoin(Event{Type: EventJoin, ID: 2, ProfileID: 77, Name: "A", Conn: second})
	if !first.closed {
		t.Fatal("old session was not closed")
	}
	if a.players[1] != nil {
		t.Fatal("old player still present")
	}
	if a.players[2] == nil {
		t.Fatal("second player not joined")
	}
	if a.activeProfiles[77] != 2 {
		t.Fatalf("active profile = %d", a.activeProfiles[77])
	}
	if a.snakes[2] == nil || a.snakes[1] != nil {
		t.Fatal("live snake was not resumed under the new player ID")
	}
	a.handleLeave(1, first)
	if a.activeProfiles[77] != 2 {
		t.Fatal("stale leave removed the new mapping")
	}
}

func TestCorpseFoodIsBigCluster(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 2, false, Vec2{}, 0, 500)
	if a.ambientAlive != a.foodTarget {
		t.Fatalf("ambient food = %d, target = %d", a.ambientAlive, a.foodTarget)
	}
	ambientBefore := a.ambientAlive
	before := a.foodAlive
	a.spawnCorpseFood(s)
	drops := 0
	total := 0.0
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive {
			drops++
			total += f.Value
		}
	}
	if drops < 50 {
		t.Fatalf("corpse drops = %d, want a dense cluster", drops)
	}
	if a.foodAlive-before != drops {
		t.Fatalf("food alive delta = %d, drops = %d", a.foodAlive-before, drops)
	}
	if a.ambientAlive != ambientBefore {
		t.Fatalf("ambient count changed by corpse food")
	}
	want := 500.0
	if total < want*0.99 || total > want*1.01 {
		t.Fatalf("corpse mass = %.1f, want ~%.1f", total, want)
	}
}

func TestCorpseFoodPreservesWholeMassOfBigSnake(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	s := a.newSnake(1, "corpse", 2, false, Vec2{}, 0, maxSnakeMass)
	a.spawnCorpseFood(s)
	drops := 0
	total := 0.0
	for _, f := range a.foods {
		if f.Kind != FoodCorpse || !f.Alive {
			continue
		}
		drops++
		total += f.Value
		if f.Value > corpseFoodMaxValue+1e-9 {
			t.Fatalf("corpse pellet value = %v, want <= %v", f.Value, corpseFoodMaxValue)
		}
	}
	wantDrops := int(math.Ceil(maxSnakeMass / corpseFoodMaxValue))
	if drops != wantDrops || a.foodAlive != wantDrops {
		t.Fatalf("corpse drops = %d (alive %d), want %d immediately", drops, a.foodAlive, wantDrops)
	}
	if math.Abs(total-maxSnakeMass) > 0.01 {
		t.Fatalf("corpse mass = %.3f, want full %.3f", total, maxSnakeMass)
	}
}

func TestCorpseFoodScattersNearBody(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 12, false, Vec2{}, 0, 500) // Candy Cane striped skin
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.spawnCorpseFood(s)
	radius := s.Radius(a.cfg)
	maxDist := 4.2 * radius // 2 body thicknesses (4r) + lateral offset
	parts := map[uint8]int{}
	drops := 0
	scattered := 0
	for _, f := range a.foods {
		if f.Kind != FoodCorpse || !f.Alive {
			continue
		}
		drops++
		if f.Color != 24 && f.Color != 25 {
			t.Fatalf("corpse colour code = %d, want 24/25 for skin 12", f.Color)
		}
		parts[f.Color]++
		if d2 := f.Pos.X*f.Pos.X + f.Pos.Y*f.Pos.Y; d2 > a.arenaRadius*a.arenaRadius+1e-6 {
			t.Fatalf("corpse pellet outside arena: dist2=%v", d2)
		}
		nearest := math.MaxFloat64
		for i := 1; i < len(s.Segments); i++ {
			d := pointSegmentDistance(f.Pos.X, f.Pos.Y, s.Segments[i-1].X, s.Segments[i-1].Y, s.Segments[i].X, s.Segments[i].Y)
			if d < nearest {
				nearest = d
			}
		}
		if nearest > maxDist {
			t.Fatalf("corpse pellet scattered too far from body: %v > %v", nearest, maxDist)
		}
		if nearest > radius*0.6 {
			scattered++
		}
	}
	if parts[24] == 0 || parts[25] == 0 {
		t.Fatalf("striped corpse did not use both bright colours: %v", parts)
	}
	if drops != len(s.Segments) {
		t.Fatalf("corpse drops = %d, want one per spine segment %d", drops, len(s.Segments))
	}
	if drops < 3 {
		t.Fatal("not enough corpse drops")
	}
	if scattered == 0 {
		t.Fatal("corpse pellets did not scatter away from the body")
	}
}

func TestCorpseFoodEvictsWhenFoodAtHardCap(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 2, false, Vec2{}, 0, 500)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.foodTarget = 10
	a.maxFood = 1000
	for i := 0; i < a.foodHardCap(); i++ {
		if a.spawnFood(Vec2{X: float64(i % 500), Y: float64(i/500)*100 - 300}, 0.1, 0, FoodAmbient) == nil {
			t.Fatalf("failed to fill food at %d", i)
		}
	}
	a.spawnCorpseFood(s)
	drops := 0
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive {
			drops++
		}
	}
	if drops != len(s.Segments) {
		t.Fatalf("corpse drops at hard cap = %d, want full trail %d", drops, len(s.Segments))
	}
	if a.foodAlive != a.foodHardCap() {
		t.Fatalf("food alive = %d, want capped at %d", a.foodAlive, a.foodHardCap())
	}
}

func TestCorpseFoodSkipsDarkAccents(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 14, false, Vec2{}, 0, 500) // Wasp: yellow + near-black accent
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.spawnCorpseFood(s)
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive && f.Color != 28 {
			t.Fatalf("dark skin accent leaked into corpse pellet: colour=%d", f.Color)
		}
	}
}

func TestBoostCrumbsFixedRateRandomUnits(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "huge", 0, false, Vec2{}, 0, 100000)
	s.Boost = true
	s.Boosting = true
	a.tick = 1
	// One simulated second at 30 Hz: fixed 6 crumbs regardless of 100k mass.
	for i := 0; i < 30; i++ {
		a.spawnBoostCrumbs(s, 1.0/30.0)
	}
	var crumbs []*Food
	for _, f := range a.foods {
		if f.Kind == FoodBoost {
			crumbs = append(crumbs, f)
		}
	}
	if len(crumbs) != 6 {
		t.Fatalf("boost crumbs in 1s at mass 100000 = %d, want fixed 6", len(crumbs))
	}
	for _, f := range crumbs {
		if f.Value < 0.1-1e-9 || f.Value > 0.5+1e-9 {
			t.Fatalf("boost crumb value = %v, want 0.1..0.5 (1..5 units)", f.Value)
		}
		units := f.Value * 10
		if math.Abs(units-math.Round(units)) > 1e-9 {
			t.Fatalf("boost crumb value = %v, want whole 1..5 units", f.Value)
		}
	}
}

func TestBoostFoodUsesSkinColours(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "booster", Skin: 12, Conn: &fakeConn{}, Input: &InputSlot{}})
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	s.Mass = 500
	a.players[1].Input.Store(1, QuantizeInputAngle(0), true)
	colors := map[uint8]bool{}
	seen := 0
	for i := 0; i < 60; i++ {
		a.step()
		for _, f := range a.foods {
			if f.Kind == FoodBoost && f.Alive {
				if f.Color != 24 && f.Color != 25 {
					t.Fatalf("boost crumb colour = %d, want skin 12 codes 24/25", f.Color)
				}
				if !colors[f.Color] {
					colors[f.Color] = true
					seen++
				}
			}
		}
	}
	if seen == 0 || !colors[24] || !colors[25] {
		t.Fatalf("boost crumbs did not use both bright skin colours: %v", colors)
	}
}

func TestBoostFoodSkipsDarkAccents(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "booster", Skin: 15, Conn: &fakeConn{}, Input: &InputSlot{}}) // Ember
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	s.Mass = 500
	a.players[1].Input.Store(1, QuantizeInputAngle(0), true)
	seen := 0
	for i := 0; i < 60; i++ {
		a.step()
		for _, f := range a.foods {
			if f.Kind == FoodBoost && f.Alive {
				if f.Color != 30 {
					t.Fatalf("dark skin accent leaked into boost crumb: colour=%d", f.Color)
				}
				seen++
			}
		}
	}
	if seen == 0 {
		t.Fatal("no boost crumbs were spawned")
	}
}

func TestFoodExpiryOnlyForHighValue(t *testing.T) {
	a := NewArena(testConfig(), nil)
	minTicks := uint64(a.cfg.TickRate * foodExpiryMinSeconds)
	maxTicks := uint64(a.cfg.TickRate * foodExpiryMaxSeconds)
	a.tick = 500
	low := a.spawnFood(Vec2{X: 10, Y: 10}, 5.0, 0, FoodCorpse) // wire value 50 > 10
	exactTen := a.spawnFood(Vec2{X: 20, Y: 10}, 1.0, 0, FoodCorpse)
	ambient := a.spawnFood(Vec2{X: 30, Y: 10}, 0.5, 0, FoodAmbient)
	if low == nil || exactTen == nil || ambient == nil {
		t.Fatal("spawn failed")
	}
	if low.expireTick < a.tick+minTicks || low.expireTick > a.tick+maxTicks {
		t.Fatalf("high-value expireTick = %d, want within %d..%d", low.expireTick, a.tick+minTicks, a.tick+maxTicks)
	}
	if exactTen.expireTick != 0 || ambient.expireTick != 0 {
		t.Fatalf("pellets <=10 units must not expire: exact10=%d ambient=%d", exactTen.expireTick, ambient.expireTick)
	}

	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	a.snakes[1].Head = Vec2{X: 15, Y: 10}
	a.sendSnapshot(p)
	a.tick = low.expireTick
	a.expireFoods()
	if low.Alive {
		t.Fatal("expired pellet is still alive")
	}
	if !exactTen.Alive || !ambient.Alive {
		t.Fatal("low-value pellets were expired")
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	found := false
	for _, id := range snap.removes {
		if id == low.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expired pellet removal missing from snapshot: %v", snap.removes)
	}
	// High-value values are not decayed over time; they stay at their spawn value.
	if math.Abs(low.Value-5.0) > 1e-9 {
		t.Fatalf("food value changed: %v, want 5.0", low.Value)
	}
}

func TestExpiredFoodAlreadyRemovedIsSkipped(t *testing.T) {
	a := NewArena(testConfig(), nil)
	before := a.foodAlive
	f := a.spawnFood(Vec2{X: 10, Y: 10}, 5.0, 0, FoodCorpse)
	if f == nil {
		t.Fatal("spawn failed")
	}
	a.removeFood(f)
	a.tick = f.expireTick
	a.expireFoods()
	if a.foodAlive != before {
		t.Fatalf("foodAlive = %d, want %d", a.foodAlive, before)
	}
}

func TestFoodTargetDoubledAndCappedAt150k(t *testing.T) {
	a := &Arena{cfg: DefaultConfig()}
	// 19200 radius / 1000 online: doubled raw target is ~132.7k.
	got := a.foodTargetForRadius(19200, 1000)
	if got < 132000 || got > 135000 {
		t.Fatalf("1000-player target = %d, want ~134000", got)
	}
	// The base is doubled at the minimum target too.
	if low := a.foodTargetForRadius(1000, 0); low != 400 {
		t.Fatalf("min doubled target = %d, want 400", low)
	}

	a.foodTarget = 132722
	if capAmbient := a.foodAmbientCap(); capAmbient != foodSpawnCap {
		t.Fatalf("ambient cap = %d, want %d", capAmbient, foodSpawnCap)
	}
	if capHard := a.foodHardCap(); capHard != foodSpawnCap {
		t.Fatalf("hard cap = %d, want %d", capHard, foodSpawnCap)
	}
	a.foodAlive = foodSpawnCap
	a.maxFood = foodSpawnCap
	if f := a.spawnFood(Vec2{}, 1, 0, FoodAmbient); f != nil {
		t.Fatal("ambient spawn above 150k cap was allowed")
	}
	if f := a.spawnFood(Vec2{}, 1, 0, FoodCorpse); f != nil {
		t.Fatal("corpse spawn above 150k cap was allowed")
	}
}

func TestExcessRemovalSmallestThenEdgeRandom(t *testing.T) {
	setup := func() *Arena {
		a := NewArena(testConfig(), nil)
		a.foods = nil
		a.foodByID = make(map[uint32]*Food)
		a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
		a.foodAlive, a.ambientAlive = 0, 0
		a.arenaRadius = 1000
		return a
	}

	// Smallest value wins even if it is closer to the center than a large edge pellet.
	a := setup()
	smallCenter := a.spawnFood(Vec2{X: 50, Y: 0}, 0.1, 0, FoodCorpse) // 1 unit
	bigEdge := a.spawnFood(Vec2{X: 980, Y: 0}, 5.0, 0, FoodCorpse)    // 50 units
	a.removeExcessFood(1)
	if smallCenter.Alive || !bigEdge.Alive {
		t.Fatalf("expected smallest pellet removed first: small=%v big=%v", smallCenter.Alive, bigEdge.Alive)
	}

	// Same value: outermost ring is removed before the center.
	a = setup()
	center := a.spawnFood(Vec2{X: 50, Y: 0}, 0.1, 0, FoodCorpse)
	edge := a.spawnFood(Vec2{X: 0, Y: 990}, 0.1, 0, FoodCorpse)
	a.removeExcessFood(1)
	if !center.Alive || edge.Alive {
		t.Fatalf("expected edge pellet removed first: center=%v edge=%v", center.Alive, edge.Alive)
	}

	// A removal batch only removes the requested count and spreads randomly
	// across the tier instead of deterministically truncating the slice.
	a = setup()
	var ring []*Food
	for i := 0; i < 32; i++ {
		ang := float64(i) * 2 * math.Pi / 32
		ring = append(ring, a.spawnFood(Vec2{X: math.Cos(ang) * 990, Y: math.Sin(ang) * 990}, 0.1, 0, FoodCorpse))
	}
	a.removeExcessFood(8)
	removed := 0
	for _, f := range ring {
		if !f.Alive {
			removed++
		}
	}
	if removed != 8 {
		t.Fatalf("removed %d pellets, want 8", removed)
	}
	if a.foodAlive != 24 {
		t.Fatalf("foodAlive = %d, want 24", a.foodAlive)
	}
}

func TestFoodOutsideZoneLineRemoved(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	inside := a.spawnFood(Vec2{X: 980, Y: 0}, 0.5, 0, FoodAmbient)
	outside := a.spawnFood(Vec2{X: 1005, Y: 0}, 0.5, 0, FoodAmbient)
	corpseOutside := a.spawnFood(Vec2{X: 0, Y: -1010}, 5.0, 0, FoodCorpse)
	if inside == nil || outside == nil || corpseOutside == nil {
		t.Fatal("spawn failed")
	}
	a.trimFoodOutsideArena()
	if !inside.Alive {
		t.Fatal("food inside the zone was removed")
	}
	if outside.Alive || corpseOutside.Alive {
		t.Fatal("food outside the zone line was not removed")
	}

	// Shrinking the arena during a tick removes pellets that fall behind the
	// moving zone line immediately.
	a2 := NewArena(testConfig(), nil)
	a2.foods = nil
	a2.foodByID = make(map[uint32]*Food)
	a2.foodGrid = newFoodGrid(400, a2.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a2.foodAlive, a2.ambientAlive = 0, 0
	a2.arenaRadius = 1300 // target is 1000, so ticks shrink it
	a2.arenaRadiusVel = 0
	fallingOut := a2.spawnFood(Vec2{X: 1299.5, Y: 0}, 0.5, 0, FoodAmbient)
	if fallingOut == nil {
		t.Fatal("spawn failed")
	}
	for i := 0; i < 120 && fallingOut.Alive; i++ {
		a2.step()
	}
	if fallingOut.Alive {
		t.Fatalf("pellet outside the shrunken zone was not removed on tick: radius=%v pellet=%v", a2.arenaRadius, fallingOut.Pos.X)
	}
	if a2.arenaRadius >= fallingOut.Pos.X {
		t.Fatalf("pellet was removed while still inside: radius=%v pellet=%v", a2.arenaRadius, fallingOut.Pos.X)
	}
}

func TestFillFoodToTargetFillsTotalWithSmallPellets(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 50
	a.maxFood = a.foodAmbientCap()
	for i := 0; i < 10; i++ {
		if a.spawnFood(Vec2{X: float64(i) * 5, Y: 10}, 2.0, 0, FoodCorpse) == nil {
			t.Fatalf("corpse spawn %d failed", i)
		}
	}
	a.fillFoodToTarget()
	if a.foodAlive != 50 || a.ambientAlive != 40 {
		t.Fatalf("after fill: alive=%d ambient=%d, want 50/40", a.foodAlive, a.ambientAlive)
	}
	for _, f := range a.foods {
		if f.Kind == FoodAmbient && (f.Value < ambientFoodMinValue || f.Value > ambientFoodMaxValue) {
			t.Fatalf("refill pellet value = %v, want ambient small range", f.Value)
		}
	}
	// At or above the base total, no extra small pellets are spawned.
	for i := 0; i < 5; i++ {
		a.spawnFood(Vec2{X: float64(i) * 7, Y: 20}, 2.0, 0, FoodCorpse)
	}
	a.fillFoodToTarget()
	if a.ambientAlive != 40 {
		t.Fatalf("ambient refilled while above base: %d, want 40", a.ambientAlive)
	}
}

func TestFoodOverflowTrimSlowThenFast(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 4000
	a := NewArena(cfg, nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 100

	for i := 0; i < 101; i++ {
		a.spawnFood(Vec2{X: float64(i%20)*10 - 100, Y: float64(i/20)*10 - 30}, 0.5, 0, FoodCorpse)
	}
	a.trimExcessFood(1.0)
	if a.foodAlive != 101 {
		t.Fatalf("slow trim removed immediately: alive=%d, want 101", a.foodAlive)
	}
	for i := 0; i < 60; i++ {
		a.trimExcessFood(1.0)
	}
	if a.foodAlive != 100 {
		t.Fatalf("slow trim did not clear the 1-pellet excess: alive=%d, want 100", a.foodAlive)
	}

	// At the +20% ceiling excess must be removed immediately.
	for i := 0; i < 20; i++ {
		a.spawnFood(Vec2{X: 500 + float64(i)*20, Y: 500}, 0.5, 0, FoodCorpse)
	}
	if a.foodAlive != 120 {
		t.Fatalf("setup alive=%d, want 120", a.foodAlive)
	}
	a.trimExcessFood(1.0)
	if a.foodAlive != 100 {
		t.Fatalf("fast trim at +20%% left alive=%d, want 100", a.foodAlive)
	}
}

func TestFoodOverflowTrimRemovesVisibleAtCeiling(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 4000
	a := NewArena(cfg, nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 100
	p := joinPlayer(a, 1, 0, &fakeConn{})
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	for i := 0; i < 120; i++ {
		ang := float64(i) * 0.37
		r := 20 + float64(i%5)*30
		if a.spawnFood(Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}, 0.5, 0, FoodCorpse) == nil {
			t.Fatalf("spawn %d failed", i)
		}
	}
	a.sendSnapshot(p)
	a.trimExcessFood(1.0)
	if a.foodAlive != 100 {
		t.Fatalf("visible food overflow left alive=%d, want 100", a.foodAlive)
	}
}

func TestAmbientRefillsSpreadUniformlyOnSmallMap(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	cfg.MaxPlayers = 1000
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	for i := 1; i <= 4; i++ {
		joinPlayer(a, uint32(i), 0, &fakeConn{})
	}
	for i := 0; i < 240 && math.Abs(a.arenaRadius-1250) > 1e-6; i++ {
		a.step()
	}
	if math.Abs(a.arenaRadius-1250) > 1e-6 {
		t.Fatalf("four-player arena radius = %v, want 1250", a.arenaRadius)
	}
	// 400 area-based + 4 players * 25 * 2 online bonus.
	if a.foodTarget != 600 {
		t.Fatalf("small arena food target = %d, want 600", a.foodTarget)
	}
	// The start-up snap reaches the radius in one tick, before ambient food
	// has caught up with the new target.
	a.fillFoodToTarget()

	const cycles = 1200
	sectors := make([]int, 12)
	radial := make([]int, 5)
	spawned := 0
	for i := 0; i < cycles; i++ {
		victim := a.foods[a.rng.Intn(len(a.foods))]
		a.removeFood(victim)
		before := a.foodAlive
		a.fillFoodToTarget()
		if a.foodAlive != before+1 {
			t.Fatalf("refill %d: food alive %d, want %d", i, a.foodAlive, before+1)
		}
		nf := a.foods[len(a.foods)-1]
		if nf.Kind != FoodAmbient || !nf.Alive {
			t.Fatalf("refill %d spawned non-ambient food", i)
		}
		spawned++
		ang := math.Atan2(nf.Pos.Y, nf.Pos.X)
		if ang < 0 {
			ang += 2 * math.Pi
		}
		sectors[int(ang/(2*math.Pi)*12)%12]++
		r := math.Hypot(nf.Pos.X, nf.Pos.Y) / a.arenaRadius
		bin := int(r * 5)
		if bin > 4 {
			bin = 4
		}
		radial[bin]++
	}
	if spawned != cycles {
		t.Fatalf("refilled %d pellets, want %d", spawned, cycles)
	}

	// Uniform angular distribution: 12 equal sectors, ~100 refills each.
	for i, count := range sectors {
		if count < 50 || count > 150 {
			t.Fatalf("refills are clustered by sector: sector %d = %d, sectors=%v", i, count, sectors)
		}
	}
	// Uniform area distribution: radial bins cover 4%, 12%, 20%, 28%, 36%.
	wantRadial := [5]float64{0.04, 0.12, 0.20, 0.28, 0.36}
	for i, count := range radial {
		lo := int(wantRadial[i]*cycles*0.70) - 5
		hi := int(wantRadial[i]*cycles*1.30) + 5
		if count < lo || count > hi {
			t.Fatalf("refills are not uniform by radius: bin %d = %d, want %d..%d (all=%v)", i, count, lo, hi, radial)
		}
	}
}

func TestAmbientSpawnAvoidsDenseCenter(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 105
	a.maxFood = 300
	for i := 0; i < 100; i++ {
		if a.spawnFood(Vec2{X: float64(i%10) - 5, Y: float64(i/10) - 5}, 0.5, 0, FoodCorpse) == nil {
			t.Fatalf("dense spawn %d failed", i)
		}
	}
	a.fillFoodToTarget()
	spawned := 0
	for _, f := range a.foods {
		if f.Kind != FoodAmbient {
			continue
		}
		spawned++
		if dist := math.Hypot(f.Pos.X, f.Pos.Y); dist < 450 {
			t.Fatalf("ambient pellet spawned too close to dense center: dist=%v", dist)
		}
	}
	if spawned != 5 {
		t.Fatalf("spawned %d ambient pellets, want 5", spawned)
	}
}

func TestExcessFoodTrimRemovesUnseenAndEdge(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 10000
	a := NewArena(cfg, nil)
	// Clear generated food for a controlled setup.
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 5000

	p1 := joinPlayer(a, 1, 0, &fakeConn{})
	p2 := joinPlayer(a, 2, 0, &fakeConn{})
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	a.snakes[2].Head = Vec2{X: 3800, Y: 0}
	a.sendSnapshot(p1)
	a.sendSnapshot(p2)
	// Snapshot before food exists so foodSubs are empty; spawn then refresh.
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	a.snakes[2].Head = Vec2{X: 3800, Y: 0}
	fA := a.spawnFood(Vec2{X: 10, Y: 0}, 1, 0, FoodCorpse)      // visible to p1, center
	fB := a.spawnFood(Vec2{X: 20, Y: 0}, 1, 0, FoodCorpse)      // visible to p1, center
	fC := a.spawnFood(Vec2{X: 2500, Y: 2000}, 1, 0, FoodCorpse) // unseen by both
	fE := a.spawnFood(Vec2{X: 4600, Y: 0}, 1, 0, FoodCorpse)    // visible to p2 but near map edge
	if fA == nil || fB == nil || fC == nil || fE == nil {
		t.Fatal("failed to spawn test food")
	}
	a.sendSnapshot(p1)
	a.sendSnapshot(p2)
	a.foodTarget = 2 // total 4 -> excess 2
	a.trimExcessFood(1.0)
	if !fA.Alive || !fB.Alive {
		t.Fatal("visible central food was removed")
	}
	if fC.Alive {
		t.Fatal("unseen food was not removed")
	}
	if fE.Alive {
		t.Fatal("edge food was not removed after unseen excess was trimmed")
	}
	if a.foodAlive != 2 {
		t.Fatalf("food alive = %d, want 2", a.foodAlive)
	}
}

func TestEatRequest(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "eater", Conn: &fakeConn{}})
	flushGreets(a)
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	r := s.Radius(a.cfg)
	foodR := foodRadiusForValue(1)
	f := a.spawnFood(Vec2{X: s.Head.X + r + foodR, Y: s.Head.Y}, 1, 0, FoodAmbient)
	if f == nil {
		t.Fatal("food not spawned")
	}
	before := s.Mass
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: f.ID})
	if s.Mass <= before {
		t.Fatal("valid eat request was not applied")
	}
	if f.Alive {
		t.Fatal("food still alive after eat")
	}

	far := a.spawnFood(Vec2{X: s.Head.X + 2000, Y: s.Head.Y}, 1, 0, FoodAmbient)
	if far == nil {
		t.Fatal("far food not spawned")
	}
	before = s.Mass
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: far.ID})
	if s.Mass != before || !far.Alive {
		t.Fatal("far eat request should be rejected")
	}
}

func TestBestRankTracking(t *testing.T) {
	a := NewArena(testConfig(), nil)
	snakes := make([]*Snake, 0, 12)
	for i := 0; i < 12; i++ {
		snakes = append(snakes, &Snake{ID: uint32(i + 1), Mass: float64(i + 1)})
	}
	sort.Slice(snakes, func(i, j int) bool { return snakes[i].Mass > snakes[j].Mass })
	a.trackBestRanks(snakes[:10])
	if snakes[0].BestRank != 1 {
		t.Fatalf("leader rank = %d, want 1", snakes[0].BestRank)
	}
	if snakes[9].BestRank != 10 {
		t.Fatalf("tenth rank = %d, want 10", snakes[9].BestRank)
	}
	if snakes[10].BestRank != 0 {
		t.Fatalf("eleventh snake rank = %d, want 0", snakes[10].BestRank)
	}

	climber := snakes[9]
	a.trackBestRanks([]*Snake{climber, snakes[0]})
	if climber.BestRank != 1 {
		t.Fatalf("climber rank = %d, want 1", climber.BestRank)
	}
}

func TestDeathMessageCauseAndRank(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	victim := &Snake{ID: 1, Name: "Victim", Mass: 100}
	killer := &Snake{ID: 2, Name: "Killer", Mass: 200}
	high := &Snake{ID: 3, Name: "High", Mass: 300}
	a.snakes = map[uint32]*Snake{1: victim, 2: killer, 3: high}
	a.players = map[uint32]*Player{1: {ID: 1, Conn: conn, Alive: true}}
	a.deaths = map[uint32]uint32{1: 2}
	a.deathCauses = map[uint32]uint8{1: protocol.DeathCauseHeadOnSmaller}
	a.deathChances = map[uint32]uint8{1: 33}

	a.applyDeaths()

	if len(conn.msgs) != 1 {
		t.Fatalf("death messages = %d, want 1", len(conn.msgs))
	}
	msg := conn.msgs[0]
	if msg[0] != protocol.MsgDeath {
		t.Fatalf("message type = %d, want death", msg[0])
	}
	off := 1 + 2 + 2 + 4 + 4 + 1 // type, victim, killer, score, best, newRecord
	nameLen := int(msg[off])
	off++
	name := string(msg[off : off+nameLen])
	off += nameLen
	if name != "Killer" {
		t.Fatalf("killer name = %q, want Killer", name)
	}
	if rank := msg[off]; rank != 3 {
		t.Fatalf("rank = %d, want 3", rank)
	}
	if cause := msg[off+1]; cause != protocol.DeathCauseHeadOnSmaller {
		t.Fatalf("death cause = %d, want %d", cause, protocol.DeathCauseHeadOnSmaller)
	}
	if chance := msg[off+2]; chance != 33 {
		t.Fatalf("death win chance = %d, want 33", chance)
	}
}

func TestNewSnakeBody(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "test", 0, false, Vec2{}, 0, a.cfg.StartMass)
	if len(s.Segments) < 8 {
		t.Fatalf("segments = %d", len(s.Segments))
	}
	spacing := a.spacingForMass(s.Mass)
	for i := 1; i < len(s.Segments); i++ {
		d := s.Segments[i-1].Sub(s.Segments[i]).Len()
		if math.Abs(d-spacing) > 1e-6 {
			t.Fatalf("segment %d spacing = %v, want %v", i, d, spacing)
		}
	}
}
