package game

import (
	"math"
	"slices"

	"leasy/server/internal/protocol"
)

// collisionScratch holds per-tick maps reused across ticks (no allocations in
// the steady state).
type collisionScratch struct {
	headEdges     map[uint32][]headHit
	bodyHit       map[uint32]bodyHit
	border        map[uint32]bool
	adj           map[uint32][]uint32
	visited       map[uint32]bool
	clusterOf     map[uint32]int
	clusterWinner map[uint32]uint32
	stack         []uint32
	members       []uint32
	starts        []uint32
}

type bodyHit struct {
	killer uint32
	depth  float64 // penetration; the deepest contact is the killer
}

type headHit struct {
	id    uint32
	depth float64
}

func newCollisionScratch() collisionScratch {
	return collisionScratch{
		headEdges:     make(map[uint32][]headHit, 16),
		bodyHit:       make(map[uint32]bodyHit, 32),
		border:        make(map[uint32]bool, 16),
		adj:           make(map[uint32][]uint32, 16),
		visited:       make(map[uint32]bool, 16),
		clusterOf:     make(map[uint32]int, 16),
		clusterWinner: make(map[uint32]uint32, 16),
	}
}

func (c *collisionScratch) reset() {
	clear(c.headEdges)
	clear(c.bodyHit)
	clear(c.border)
	clear(c.adj)
	clear(c.visited)
	clear(c.clusterOf)
	clear(c.clusterWinner)
}

// maxBodyRadius is the cap applied by radiusForMass.
const maxBodyRadius = 80

func (a *Arena) detectCollisions() {
	c := &a.col
	c.reset()
	a.refreshSlotRadii()
	for _, s := range a.order {
		if s.removed || a.tick < s.ProtectUntil {
			continue
		}
		a.snakeContacts(c, s)
	}
	a.resolveHeadOnClusters(c)
	a.assignCollisionDeaths(c)
}

// snakeContacts records s's contacts with other snakes (head-on edges and
// the deepest body hit) and with the arena border.
func (a *Arena) snakeContacts(c *collisionScratch, s *Snake) {
	fullR := a.radiusOf(s)
	headR := fullR * snakeCollisionScale
	coverR := coverSectorRadius(fullR)
	dirX, dirY := math.Cos(s.Angle), math.Sin(s.Angle)
	queryR := math.Max(headR+maxBodyRadius*snakeCollisionScale,
		fullR+maxBodyRadius-maxVisibleOverlap) + 4
	items := a.segGrid.query(s.Head.X, s.Head.Y, queryR, a.segScratch)
	a.segScratch = items[:0]
	for i := range items {
		e := &items[i]
		if e.SnakeID == s.ID {
			continue
		}
		other := a.entrySnake(e)
		if other == nil || a.tick < other.ProtectUntil {
			continue
		}
		otherFullR := a.radiusOf(other)
		otherR := otherFullR * snakeCollisionScale
		// Visible overlap of the drawn shapes for this entry (e.Dist is
		// the distance from our head centre to the other's head or segment
		// spine). The visual-overlap guard registers a hit no later than
		// this reaching maxVisibleOverlap.
		visualOverlap := fullR + otherFullR - e.Dist
		if e.Head {
			// Two heads collide as heads only where their 120° eye-facing
			// sectors touch. The rest of a head's circle is its body: a
			// nose sector running into it kills only the hitting snake.
			otherDirX, otherDirY := math.Cos(other.Angle), math.Sin(other.Angle)
			headCollision := false
			headCollisionDepth := 0.0
			if e.Dist <= headR+otherR &&
				noseSectorsOverlap(s.Head.X, s.Head.Y, dirX, dirY, headR,
					other.Head.X, other.Head.Y, otherDirX, otherDirY, otherR) {
				headCollision = true
				headCollisionDepth = headR + otherR - e.Dist
			}
			if !headCollision && visualOverlap >= maxVisibleOverlap {
				otherCoverR := coverSectorRadius(otherFullR)
				if noseSectorsOverlap(s.Head.X, s.Head.Y, dirX, dirY, coverR,
					other.Head.X, other.Head.Y, otherDirX, otherDirY, otherCoverR) {
					headCollision = true
					headCollisionDepth = visualOverlap - maxVisibleOverlap + 1e-6
				}
			}
			if headCollision {
				c.headEdges[s.ID] = append(c.headEdges[s.ID], headHit{id: e.SnakeID, depth: headCollisionDepth})
			}
			// The rest of the other head's circle is its body.
			bodyDepth := otherR - pointSectorDistance(other.Head.X, other.Head.Y, s.Head.X, s.Head.Y, dirX, dirY, headR)
			if visualOverlap >= maxVisibleOverlap {
				coverDist := pointSectorDistance(other.Head.X, other.Head.Y, s.Head.X, s.Head.Y, dirX, dirY, coverR)
				if coverDist <= otherFullR && visualOverlap > bodyDepth {
					bodyDepth = visualOverlap - maxVisibleOverlap + 1e-6
				}
			}
			if bodyDepth > 0 {
				if h, ok := c.bodyHit[s.ID]; !ok || bodyDepth > h.depth ||
					(bodyDepth == h.depth && e.SnakeID < h.killer) {
					c.bodyHit[s.ID] = bodyHit{killer: e.SnakeID, depth: bodyDepth}
				}
			}
			continue
		}
		// Body segments are capsules with the scaled collision radius;
		// the head sector must actually reach the capsule, not merely
		// point toward it.
		segDist := sectorSegmentDistance(s.Head.X, s.Head.Y, dirX, dirY, headR, e.X1, e.Y1, e.X2, e.Y2)
		depth := otherR - segDist
		if depth <= 0 && visualOverlap >= maxVisibleOverlap {
			coverDist := sectorSegmentDistance(s.Head.X, s.Head.Y, dirX, dirY, coverR, e.X1, e.Y1, e.X2, e.Y2)
			if coverDist <= otherFullR {
				depth = visualOverlap - maxVisibleOverlap + 1e-6
			}
		}
		if depth <= 0 {
			continue
		}
		if h, ok := c.bodyHit[s.ID]; !ok || depth > h.depth ||
			(depth == h.depth && e.SnakeID < h.killer) {
			c.bodyHit[s.ID] = bodyHit{killer: e.SnakeID, depth: depth}
		}
	}
	if math.Hypot(s.Head.X, s.Head.Y)+fullR >= a.arenaRadius {
		c.border[s.ID] = true
	}
}

// resolveHeadOnClusters turns mutual head-on contacts into clusters with one
// winner each; one-sided frontal hits become body hits of the hitter.
func (a *Arena) resolveHeadOnClusters(c *collisionScratch) {
	// Head-on contacts form clusters of snakes whose 120° eye-facing head
	// sectors touch each other. A non-zero frontal head hit without a mutual
	// sector contact counts as that snake crashing into the other's head:
	// only the hitting snake dies.
	// Every mutual cluster has exactly one winner (heaviest, then lowest ID);
	// every other member loses to that winner, so two worms can never
	// eliminate each other in a clean head-on crash. Contacts with snakes
	// outside the cluster (body or border) still apply to the winner as usual.
	if len(c.headEdges) > 0 {
		mutual := func(s, o uint32) bool {
			for _, h := range c.headEdges[o] {
				if h.id == s {
					return true
				}
			}
			return false
		}
		for s, hits := range c.headEdges {
			for _, h := range hits {
				if mutual(s, h.id) {
					if s < h.id {
						c.adj[s] = append(c.adj[s], h.id)
						c.adj[h.id] = append(c.adj[h.id], s)
					}
				} else if existing, ok := c.bodyHit[s]; !ok || h.depth > existing.depth ||
					(h.depth == existing.depth && h.id < existing.killer) {
					c.bodyHit[s] = bodyHit{killer: h.id, depth: h.depth}
				}
			}
		}
		// Visit clusters in ID order for reproducible seeded runs.
		c.starts = c.starts[:0]
		for id := range c.adj {
			c.starts = append(c.starts, id)
		}
		slices.Sort(c.starts)
		clusterIndex := 0
		for _, start := range c.starts {
			if c.visited[start] {
				continue
			}
			c.stack = append(c.stack[:0], start)
			c.visited[start] = true
			c.members = c.members[:0]
			for len(c.stack) > 0 {
				id := c.stack[len(c.stack)-1]
				c.stack = c.stack[:len(c.stack)-1]
				c.members = append(c.members, id)
				for _, next := range c.adj[id] {
					if !c.visited[next] {
						c.visited[next] = true
						c.stack = append(c.stack, next)
					}
				}
			}
			if len(c.members) < 2 {
				continue
			}
			// Resolve the head-on cluster with mass-dependent odds. Sort
			// heaviest first (ID as a stable order for equal mass), then run
			// pairwise duels: the current candidate survives with the odds
			// given by headOnWinChance, otherwise the challenger advances.
			slices.SortFunc(c.members, func(x, y uint32) int {
				sx, sy := a.snakes[x], a.snakes[y]
				switch {
				case sx == nil && sy == nil:
					return 0
				case sx == nil:
					return 1
				case sy == nil:
					return -1
				case sx.Mass > sy.Mass:
					return -1
				case sx.Mass < sy.Mass:
					return 1
				case x < y:
					return -1
				case x > y:
					return 1
				}
				return 0
			})
			var w *Snake
			for _, id := range c.members {
				s := a.snakes[id]
				if s == nil {
					continue
				}
				if w == nil {
					w = s
					continue
				}
				if a.rng.Float64() >= headOnWinChance(w.Mass, s.Mass) {
					w = s
				}
			}
			if w == nil {
				continue
			}
			winner := w.ID
			for _, id := range c.members {
				c.clusterOf[id] = clusterIndex
				c.clusterWinner[id] = winner
			}
			clusterIndex++
		}
	}
}

const (
	// Masses within 25% count as approximately equal -> 1:1 odds.
	headOnEqualRatio = 1.25
	// At x3 mass the odds are 2:1, at >=x10 they are 3:1; between the
	// anchors the odds weight changes linearly.
	headOnMidRatio = 3.0
	headOnMaxRatio = 10.0
)

// headOnWinChance returns the probability that the first snake wins a
// head-on collision against the second one. Odds depend on the mass ratio:
//
//	ratio <= 1.25 -> 1:1 (50%)
//	ratio 3       -> 2:1 (66.7%)
//	ratio >= 10   -> 3:1 (75%)
func headOnWinChance(firstMass, secondMass float64) float64 {
	if firstMass <= 0 && secondMass <= 0 {
		return 0.5
	}
	if firstMass <= 0 {
		return 0
	}
	if secondMass <= 0 {
		return 1
	}
	if firstMass == secondMass {
		return 0.5
	}
	firstStronger := firstMass > secondMass
	stronger, weaker := firstMass, secondMass
	if !firstStronger {
		stronger, weaker = secondMass, firstMass
	}
	ratio := stronger / weaker
	weight := 3.0
	switch {
	case ratio <= headOnEqualRatio:
		weight = 1
	case ratio < headOnMidRatio:
		weight = 1 + (ratio-headOnEqualRatio)/(headOnMidRatio-headOnEqualRatio)
	case ratio < headOnMaxRatio:
		weight = 2 + (ratio-headOnMidRatio)/(headOnMaxRatio-headOnMidRatio)
	}
	p := weight / (1 + weight)
	if firstStronger {
		return p
	}
	return 1 - p
}

// assignCollisionDeaths marks this tick's collision victims and causes.
func (a *Arena) assignCollisionDeaths(c *collisionScratch) {
	for _, s := range a.order {
		if s.removed {
			continue
		}
		id := s.ID
		cluster, inCluster := c.clusterOf[id]
		if h, ok := c.bodyHit[id]; ok {
			sameCluster := false
			if inCluster {
				if oc, ok := c.clusterOf[h.killer]; ok && oc == cluster {
					sameCluster = true // contact with a member of the same head-on cluster
				}
			}
			if !sameCluster {
				a.deaths[id] = h.killer
				continue
			}
		}
		if c.border[id] {
			a.deaths[id] = 0
			continue
		}
		if inCluster {
			if winner := c.clusterWinner[id]; winner != id {
				a.deaths[id] = winner
				chance := 0.5
				cause := protocol.DeathCauseHeadOnEqual
				if ws := a.snakes[winner]; ws != nil {
					chance = headOnWinChance(s.Mass, ws.Mass)
					switch {
					case s.Mass < ws.Mass:
						cause = protocol.DeathCauseHeadOnSmaller
					case s.Mass > ws.Mass:
						cause = protocol.DeathCauseHeadOnLarger
					}
				}
				a.deathCauses[id] = cause
				a.deathChances[id] = uint8(math.Round(chance * 100))
			}
		}
	}
}

// spawnBoostCrumbs drops a fixed number of boost crumbs per second behind a
// boosting snake. The mass drain itself is percentage-based and independent;
// each crumb is worth a random 1..5 displayed units (0.1..0.5 raw mass).
func (a *Arena) spawnBoostCrumbs(s *Snake, dt float64) {
	if s == nil || !s.Boosting || len(s.Segments) == 0 {
		return
	}
	s.BoostAccum += dt * boostCrumbsPerSecond
	tail := s.Segments[len(s.Segments)-1]
	jitter := s.Radius(a.cfg) * 0.35
	for s.BoostAccum >= 1 {
		s.BoostAccum -= 1
		units := boostCrumbMinUnits + a.rng.Intn(boostCrumbMaxUnits-boostCrumbMinUnits+1)
		value := float64(units) / 10
		a.spawnFood(
			Vec2{X: tail.X + (a.rng.Float64()-0.5)*jitter, Y: tail.Y + (a.rng.Float64()-0.5)*jitter},
			value,
			a.randomSkinFoodColor(s.Skin),
			FoodBoost,
		)
	}
}
