package game

import (
	"math"
	"testing"

	"leasy/server/internal/protocol"
)

func TestScoreContinuesPastLengthCap(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	s := a.newSnake(1, "capped", 0, false, Vec2{}, 0, maxSnakeMass)
	if s.Score() != uint32(maxSnakeLength) {
		t.Fatalf("score at size cap = %d, want %d", s.Score(), uint32(maxSnakeLength))
	}
	if s.Radius(cfg) != maxBodyRadius {
		t.Fatalf("radius at size cap = %v, want cap %v", s.Radius(cfg), maxBodyRadius)
	}
	// Food eaten at the size cap still awards its full score value while
	// mass, radius and segment count stay capped.
	f := a.spawnFood(Vec2{X: 10, Y: 0}, 2.5, 0, FoodCorpse)
	if f == nil || !a.consumeFood(s, f) {
		t.Fatal("failed to eat food at cap")
	}
	if s.Mass != maxSnakeMass {
		t.Fatalf("mass after eating at cap = %v, want %v", s.Mass, maxSnakeMass)
	}
	if got, want := s.Score(), uint32(maxSnakeLength)+25; got != want {
		t.Fatalf("score after eating at cap = %d, want %d", got, want)
	}
	if s.Radius(cfg) != maxBodyRadius {
		t.Fatalf("radius after eating at cap = %v, want cap %v", s.Radius(cfg), maxBodyRadius)
	}
	// A pellet that partly fits banks only its clipped part, so the score
	// still increases by the full pellet value.
	s.Mass = maxSnakeMass - 5
	s.bankedMass = 0
	f2 := a.spawnFood(Vec2{X: 20, Y: 0}, 8, 0, FoodCorpse) // 5 mass fits, 3 clipped
	if f2 == nil || !a.consumeFood(s, f2) {
		t.Fatal("failed to eat partially clipped food")
	}
	if s.Mass != maxSnakeMass {
		t.Fatalf("mass after partial cap = %v, want %v", s.Mass, maxSnakeMass)
	}
	if got, want := s.Score(), uint32(maxSnakeLength)+30; got != want {
		t.Fatalf("score after partially clipped food = %d, want %d", got, want)
	}
	// Deep into the cap the score keeps climbing without bound by size.
	for i := 0; i < 1000; i++ {
		f := a.spawnFood(Vec2{X: 30, Y: 0}, 5, 0, FoodCorpse)
		if f == nil || !a.consumeFood(s, f) {
			t.Fatalf("failed to eat at cap on iteration %d", i)
		}
	}
	if s.Mass != maxSnakeMass {
		t.Fatalf("mass after long eating at cap = %v, want %v", s.Mass, maxSnakeMass)
	}
	if s.Score() <= uint32(maxSnakeLength)+50000 {
		t.Fatalf("score = %d, want well above 50k", s.Score())
	}
	if len(s.Segments) > cfg.MaxSegments {
		t.Fatalf("segments = %d, want <= %d", len(s.Segments), cfg.MaxSegments)
	}
}

func TestScoreBankingSurvivesMassLossAndDoesNotChangeBoostDrain(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "capped", 0, false, Vec2{}, 0, maxSnakeMass)
	baseRate := a.boostDrainRate(s)
	// Banking must not inflate the length-based boost drain tier.
	s.bankedMass = 100000
	if got := a.boostDrainRate(s); got != baseRate {
		t.Fatalf("boost drain rate with banked score = %v, want %v", got, baseRate)
	}
	// Losing mass lowers the mass-derived part of the score, while banked
	// points are kept.
	s.Mass = maxSnakeMass - 100
	if got, want := s.Score(), uint32((maxSnakeMass-100+100000)*10); got != want {
		t.Fatalf("score after mass loss = %d, want %d", got, want)
	}
}

func TestRankAndSelfSnapshotUseUncappedScore(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	self := a.snakes[1]
	other := a.newSnake(2, "other", 0, false, Vec2{X: 300}, 0, maxSnakeMass)
	a.addSnake(other)
	// Both are at the size cap; self has extra score banked from food.
	self.Mass = maxSnakeMass
	other.Mass = maxSnakeMass
	self.bankedMass = 250.0 // +2500 score
	a.updateRanks()
	if self.Rank != 1 || other.Rank != 2 {
		t.Fatalf("ranks self=%d other=%d, want 1 and 2 by uncapped score", self.Rank, other.Rank)
	}
	if got := a.currentRank(other); got != 2 {
		t.Fatalf("currentRank(other) = %d, want 2", got)
	}
	wantScore := scoreForMass(self.Mass + self.bankedMass)
	if wantScore <= uint32(maxSnakeLength) {
		t.Fatalf("test setup score %d is not above 50k", wantScore)
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	found := false
	for _, sn := range snap.snakes {
		if sn.flags&protocol.FlagSelf != 0 {
			found = true
			if sn.score != wantScore {
				t.Fatalf("self snapshot score = %d, want %d", sn.score, wantScore)
			}
			if math.Abs(sn.mass-maxSnakeMass) > 0.01 {
				t.Fatalf("self snapshot mass = %v, want %v", sn.mass, maxSnakeMass)
			}
		}
	}
	if !found {
		t.Fatal("self record missing from snapshot")
	}
}

// N13: a join does not re-sort every snake; the newcomer gets a provisional
// rank and the header totals stay latched until the next rank update.
func TestJoinGetsProvisionalRankWithoutResort(t *testing.T) {
	a := NewArena(testConfig(), nil)
	for i := uint32(1); i <= 5; i++ {
		joinPlayer(a, i, 0, &fakeConn{})
		a.snakes[i].Mass = float64(100 * i)
	}
	a.updateRanks()
	if a.aliveCount != 5 || a.rankHumans != 5 {
		t.Fatalf("latched totals %d/%d, want 5/5", a.aliveCount, a.rankHumans)
	}
	joinPlayer(a, 6, 0, &fakeConn{})
	s := a.snakes[6]
	if a.ranksDirty {
		t.Fatal("join requested a full re-rank")
	}
	if s.Rank != 5 || a.aliveCount != 5 {
		t.Fatalf("provisional rank %d of %d, want 5 of 5 (clamped to the latched total)", s.Rank, a.aliveCount)
	}
	a.snakes[6].Mass = 250
	a.rankNewcomer(s)
	if s.Rank != 4 {
		t.Fatalf("provisional rank %d, want 4 (between 300 and 200)", s.Rank)
	}
	a.updateRanks()
	if s.Rank != 4 || a.aliveCount != 6 || a.rankHumans != 6 {
		t.Fatalf("after update rank %d total %d humans %d", s.Rank, a.aliveCount, a.rankHumans)
	}
}
