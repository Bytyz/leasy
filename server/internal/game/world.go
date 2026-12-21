package game

import (
	"math"
	"slices"
)

// rebuildOrder refreshes the ID-sorted snake list and every snake's slot.
func (a *Arena) rebuildOrder() {
	a.order = a.order[:0]
	for _, s := range a.snakes {
		a.order = append(a.order, s)
	}
	slices.SortFunc(a.order, func(x, y *Snake) int {
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	for i, s := range a.order {
		s.slot = int32(i)
		s.removed = false
	}
}

// updateRanks assigns each alive snake its 1-based place by score among all
// alive snakes (humans + bots) for the HUD rank, leaderboard and snapshot
// header. Score can exceed maxSnakeLength once the snake is at the size cap.
func (a *Arena) updateRanks() {
	a.ranksDirty = false
	a.ranksTick = a.tick
	a.rankScratch = a.rankScratch[:0]
	for _, s := range a.order {
		if s.removed || a.snakes[s.ID] != s {
			s.Rank = 0
			continue
		}
		a.rankScratch = append(a.rankScratch, s)
	}
	slices.SortStableFunc(a.rankScratch, func(x, y *Snake) int {
		sx, sy := x.Score(), y.Score()
		switch {
		case sx > sy:
			return -1
		case sx < sy:
			return 1
		}
		return 0
	})
	for i, s := range a.rankScratch {
		s.Rank = uint16(i + 1)
	}
	a.aliveCount = len(a.rankScratch)
	a.rankHumans = a.aliveHumanCount()
}

// rankNewcomer gives a joining or respawning snake a provisional rank by
// binary search in the last ranking (sorted by score, descending) instead of
// re-sorting every snake on each join: the HUD refreshes ranks once a second
// anyway, and the header totals stay latched until then (N13). Ties rank
// the newcomer last, as the stable sort would. An empty ranking (first
// snake) still gets a full update.
func (a *Arena) rankNewcomer(s *Snake) {
	if a.aliveCount == 0 {
		a.ranksDirty = true
		return
	}
	score := s.Score()
	n, _ := slices.BinarySearchFunc(a.rankScratch, score, func(x *Snake, score uint32) int {
		if x.Score() >= score {
			return -1
		}
		return 1
	})
	s.Rank = uint16(min(n+1, a.aliveCount))
}

// addSnake registers a new snake mid-tick: it becomes visible to lookups,
// the spatial index and the current order immediately.
func (a *Arena) addSnake(s *Snake) {
	s.netID = a.netID(s.ID)
	a.snakes[s.ID] = s
	s.removed = false
	s.slot = int32(len(a.order))
	a.order = append(a.order, s)
	a.indexSnake(s)
}

// entrySnake resolves a grid entry to its live snake through the slot index
// stored at indexing time (a slice access instead of a map lookup). It falls
// back to the map when the slot no longer matches, e.g. after a removal.
func (a *Arena) entrySnake(e *segEntry) *Snake {
	if i := int(e.Slot); i >= 0 && i < len(a.order) {
		if s := a.order[i]; s.ID == e.SnakeID && !s.removed {
			return s
		}
	}
	return a.snakes[e.SnakeID]
}

// refreshSlotRadii caches Radius for every snake in a.order (by slot) so the
// collision passes compute it once per snake instead of once per grid entry.
// detectCollisions changes no mass, so detectOrbHits reuses its cache within
// the same tick; cake and poop orbs change masses during detectOrbHits, and
// later hits in that pass keep the radius from the start of the pass.
func (a *Arena) refreshSlotRadii() {
	if a.slotRadiusTick == a.tick && len(a.slotRadius) == len(a.order) && a.tick != 0 {
		return
	}
	a.slotRadiusTick = a.tick
	if cap(a.slotRadius) < len(a.order) {
		a.slotRadius = make([]float64, len(a.order), len(a.order)*2)
	}
	a.slotRadius = a.slotRadius[:len(a.order)]
	for i, s := range a.order {
		a.slotRadius[i] = s.Radius(a.cfg)
	}
}

// radiusOf returns s's radius from the slot cache when it is valid.
func (a *Arena) radiusOf(s *Snake) float64 {
	if i := int(s.slot); i >= 0 && i < len(a.slotRadius) && a.order[i] == s {
		return a.slotRadius[i]
	}
	return s.Radius(a.cfg)
}

// removeSnake deletes a snake; stale order/grid entries are skipped until the
// next rebuild.
func (a *Arena) removeSnake(id uint32) {
	if s := a.snakes[id]; s != nil {
		s.removed = true
		delete(a.snakes, id)
	}
}

// snakeAlive reports whether id still has a snake: segment grid entries of
// a snake removed this tick stay indexed until the next rebuild.
func (a *Arena) snakeAlive(id uint32) bool { return a.snakes[id] != nil }

func (a *Arena) safeSpawn(mass float64) (Vec2, float64, bool) {
	radius := radiusForMass(a.cfg, mass)
	queryR := radius + 550
	bestPos := Vec2{}
	bestAngle := a.rng.Float64() * 2 * math.Pi
	bestClearance := -1.0
	for try := 0; try < 48; try++ {
		r := a.arenaRadius * 0.78 * math.Sqrt(a.rng.Float64())
		ang := a.rng.Float64() * 2 * math.Pi
		pos := Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
		minDist := a.segGrid.minDistance(pos.X, pos.Y, queryR, bestClearance, a.snakeAlive)
		if math.IsInf(minDist, 1) {
			return pos, a.rng.Float64() * 2 * math.Pi, true
		}
		// minDistance stops early at bestClearance: such a spot loses anyway.
		if minDist > bestClearance {
			bestClearance = minDist
			bestPos = pos
			bestAngle = a.rng.Float64() * 2 * math.Pi
		}
	}
	// The arena is crowded; take the roomiest spot and rely on spawn ghosting.
	return bestPos, bestAngle, bestClearance >= 0
}

func (a *Arena) indexSnake(s *Snake) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	a.segGrid.insertSegment(s.ID, s.slot, s.Segments[0], s.Segments[0], true)
	lo, hi := s.Segments[0], s.Segments[0]
	for i := 0; i+1 < n; i++ {
		a.segGrid.insertSegment(s.ID, s.slot, s.Segments[i], s.Segments[i+1], false)
		q := s.Segments[i+1]
		lo.X, lo.Y = math.Min(lo.X, q.X), math.Min(lo.Y, q.Y)
		hi.X, hi.Y = math.Max(hi.X, q.X), math.Max(hi.Y, q.Y)
	}
	s.bbMin, s.bbMax = lo, hi
}

// applyInputs applies each player's newest input that is due this tick (see
// InputSlot). Inputs that come due while the player is dead are discarded.
func (a *Arena) applyInputs() {
	for _, p := range a.players {
		if p.Input == nil {
			continue
		}
		tag, angle, boost, ok := p.Input.Take(a.tick)
		if !ok || !p.Alive || p.Conn == nil {
			continue
		}
		p.LastSeq = tag
		p.InputAngle = angle
		p.InputBoost = boost
	}
}
