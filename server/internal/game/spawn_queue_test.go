package game

import (
	"math"
	"math/rand"
	"testing"
)

// minDistance must return exactly the smallest Dist that query reports.
func TestSegGridMinDistanceMatchesQuery(t *testing.T) {
	g := newSegGrid(300, 5000)
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 4000; i++ {
		a := Vec2{rng.Float64()*8000 - 4000, rng.Float64()*8000 - 4000}
		b := Vec2{a.X + rng.Float64()*60 - 30, a.Y + rng.Float64()*60 - 30}
		g.insertSegment(uint32(i%300+1), 0, a, b, i%17 == 0)
	}
	dead := func(id uint32) bool { return id%5 != 0 }
	var scratch []segEntry
	for i := 0; i < 2000; i++ {
		x, y := rng.Float64()*8000-4000, rng.Float64()*8000-4000
		r := 50 + rng.Float64()*600
		want := math.Inf(1)
		scratch = g.query(x, y, r, scratch)
		for _, e := range scratch {
			if dead(e.SnakeID) && e.Dist < want {
				want = e.Dist
			}
		}
		if got := g.minDistance(x, y, r, -1, dead); got != want {
			t.Fatalf("query %d at (%v,%v) r=%v: minDistance %v, query min %v", i, x, y, r, got, want)
		}
		// With a floor the result only has to tell whether it beats it.
		floor := rng.Float64() * r
		if got := g.minDistance(x, y, r, floor, dead); (got > floor) != (want > floor) || (want > floor && got != want) {
			t.Fatalf("query %d floor %v: got %v, want %v", i, floor, got, want)
		}
	}
}

func TestSpawnQueueCapsSpawnsPerTick(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 200
	a := NewArena(cfg, nil)
	conns := make([]*fakeConn, 100)
	for i := range conns {
		conns[i] = &fakeConn{}
		a.handleEvent(Event{Type: EventJoin, ID: uint32(i + 1), Name: "p", Conn: conns[i]})
	}
	if len(a.players) != spawnsPerTick || len(a.spawnQueue) != 100-spawnsPerTick {
		t.Fatalf("players=%d queued=%d, want %d and %d", len(a.players), len(a.spawnQueue), spawnsPerTick, 100-spawnsPerTick)
	}
	// A connection that closes while its join waits must never be spawned.
	a.handleLeave(50, conns[49])
	for len(a.spawnQueue) > 0 {
		a.step()
	}
	if len(a.players) != 99 || a.players[50] != nil {
		t.Fatalf("players=%d, player 50 present=%v", len(a.players), a.players[50] != nil)
	}
}

// R13.3: during the start-up warm-up the zone jumps to a larger target at
// once, but shrinking still follows the slow inertial path.
func TestArenaWarmupSnapsGrowthOnly(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 1000
	a := NewArena(cfg, nil)
	setSnakes := func(n int) {
		clear(a.snakes)
		for i := 1; i <= n; i++ {
			a.snakes[uint32(i)] = &Snake{ID: uint32(i)}
		}
	}
	setSnakes(150)
	a.arenaRadius = 1000
	a.updateArenaRadius(1.0 / float64(cfg.TickRate))
	if a.arenaRadius != 8000 || a.arenaRadiusVel != 0 {
		t.Fatalf("warm-up growth: radius=%v vel=%v, want 8000 at rest", a.arenaRadius, a.arenaRadiusVel)
	}
	setSnakes(2)
	a.updateArenaRadius(1.0 / float64(cfg.TickRate))
	if a.arenaRadius >= 8000 || a.arenaRadius < 7999 {
		t.Fatalf("warm-up shrink: radius=%v, want a small inertial step below 8000", a.arenaRadius)
	}
}

// A join wave queued past spawnsPerTick grows the zone at once to the size
// the whole wave needs, also after the warm-up.
func TestSpawnQueueSnapsZoneToQueuedTarget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 1000
	a := NewArena(cfg, nil)
	a.tick = uint64(arenaWarmupSeconds * cfg.TickRate)
	a.arenaRadius = a.targetArenaRadius()
	for i := 1; i <= 300; i++ {
		a.handleEvent(Event{Type: EventJoin, ID: uint32(i), Name: "p", Conn: &fakeConn{}})
	}
	if len(a.spawnQueue) == 0 {
		t.Fatal("join wave was not queued")
	}
	want := a.arenaRadiusTargetFor(a.aliveSnakeCount() + len(a.spawnQueue))
	a.updateArenaRadius(1.0 / float64(cfg.TickRate))
	if math.Abs(a.arenaRadius-want) > 1e-9 {
		t.Fatalf("radius with queued wave = %v, want %v", a.arenaRadius, want)
	}
	// Once the queue drains the zone is already big enough: no further jump.
	for len(a.spawnQueue) > 0 {
		a.step()
	}
	if a.arenaRadius > want+1e-9 {
		t.Fatalf("radius after the wave spawned = %v, want <= %v", a.arenaRadius, want)
	}
}
