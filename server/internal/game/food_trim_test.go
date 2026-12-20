package game

import (
	"slices"
	"testing"
)

// R16: the cell-based trim must leave a.foods in exactly the order the old
// backward walk over every pellet produced (later RNG picks depend on it).
func TestTrimFoodOutsideArenaMatchesBackwardWalk(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 40
	a := NewArena(cfg, nil)
	for i := 0; i < 60; i++ {
		a.step()
	}
	for _, shrink := range []float64{0.9, 0.6, 0.3, 0.1} {
		// Some pellets beyond the grid end up clamped into border cells.
		if f := a.spawnFood(Vec2{X: 1e6, Y: -1e6}, 1, 0, FoodAmbient); f == nil {
			t.Fatal("spawnFood failed")
		}
		a.arenaRadius *= shrink
		limit2 := a.arenaRadius * a.arenaRadius

		// Expected: simulate the old walk on a copy of the pellet IDs.
		want := make([]*Food, len(a.foods))
		copy(want, a.foods)
		for i := len(want) - 1; i >= 0; i-- {
			if i >= len(want) {
				continue
			}
			if f := want[i]; f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y > limit2 {
				last := len(want) - 1
				want[i] = want[last]
				want = want[:last]
			}
		}
		a.trimFoodOutsideArena()
		if !slices.Equal(a.foods, want) {
			t.Fatalf("shrink %v: pellet order differs (got %d, want %d)", shrink, len(a.foods), len(want))
		}
		for i, f := range a.foods {
			if int(f.gidx) != i || !f.Alive {
				t.Fatalf("pellet %d has gidx %d alive=%v", i, f.gidx, f.Alive)
			}
		}
	}
}
