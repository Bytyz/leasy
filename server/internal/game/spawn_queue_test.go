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
