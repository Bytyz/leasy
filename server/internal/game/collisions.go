package game

import (
	"math"
	"slices"
	"strings"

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
	for k, v := range c.headEdges {
		c.headEdges[k] = v[:0]
	}
	clear(c.headEdges)
	clear(c.bodyHit)
	clear(c.border)
	clear(c.adj)
	clear(c.visited)
	clear(c.clusterOf)
	clear(c.clusterWinner)
}

type deathScratch struct {
	killerNames    map[uint32]string
	killerProfiles map[uint32]uint32
	killerSkins    map[uint32]uint8
	killerNets     map[uint32]uint16
	ranks          map[uint32]uint8
	board          []*Snake
	victims        []uint32
	killVictims    map[uint32][]string
	killOrder      []uint32
}

func newDeathScratch() deathScratch {
	return deathScratch{
		killerNames:    make(map[uint32]string, 16),
		killerProfiles: make(map[uint32]uint32, 16),
		killerNets:     make(map[uint32]uint16, 16),
		killerSkins:    make(map[uint32]uint8, 16),
		ranks:          make(map[uint32]uint8, 16),
		board:          make([]*Snake, 0, 1024),
		killVictims:    make(map[uint32][]string, 4),
	}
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
			// Resolve the head-on cluster deterministically: the heaviest
			// snake wins without any chance. Equal mass is broken by the
			// leftmost head (smaller X), then by the lower ID.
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
				case sx.Head.X < sy.Head.X:
					return -1
				case sx.Head.X > sy.Head.X:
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
				if s := a.snakes[id]; s != nil {
					w = s
					break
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
				cause := protocol.DeathCauseHeadOnSmaller
				if ws := a.snakes[winner]; ws == nil || s.Mass >= ws.Mass {
					cause = protocol.DeathCauseHeadOnEqual
				}
				a.deathCauses[id] = cause
			}
		}
	}
}

// trackBestRanks records the best leaderboard position each snake reached.
// snakes must already be sorted by score and limited to the top 10.
func (a *Arena) trackBestRanks(snakes []*Snake) {
	for i, s := range snakes {
		rank := uint8(i + 1)
		if s.BestRank == 0 || rank < s.BestRank {
			s.BestRank = rank
		}
	}
}

// currentRank returns the snake's position among all currently alive snakes.
func (a *Arena) currentRank(target *Snake) int {
	rank := 1
	targetScore := target.Score()
	for _, s := range a.snakes {
		if s != target && s.Score() > targetScore {
			rank++
		}
	}
	return rank
}

func (a *Arena) applyDeaths() {
	if len(a.deaths) == 0 {
		return
	}
	ds := &a.deathScratch
	clear(ds.killerNames)
	clear(ds.killerProfiles)
	clear(ds.killerSkins)
	clear(ds.killerNets)
	clear(ds.ranks)
	for k, v := range ds.killVictims {
		ds.killVictims[k] = v[:0]
	}
	clear(ds.killVictims)
	ds.killOrder = ds.killOrder[:0]

	for _, killerID := range a.deaths {
		if killerID == 0 {
			continue
		}
		if k := a.snakes[killerID]; k != nil {
			ds.killerNames[killerID] = k.Name
			ds.killerSkins[killerID] = k.Skin
			ds.killerNets[killerID] = a.snakeNetID(k)
		} else if id, ok := a.netIDs.owner[killerID]; ok {
			ds.killerNets[killerID] = id
		}
		if kp := a.players[killerID]; kp != nil {
			ds.killerProfiles[killerID] = kp.ProfileID
			if kp.Name != "" {
				ds.killerNames[killerID] = kp.Name
			}
			ds.killerSkins[killerID] = kp.Skin
		} else if kb := a.bots[killerID]; kb != nil {
			// Bot IDs are in a separate high-bit range and also act as their
			// synthetic profile IDs on the daily leaderboard.
			ds.killerProfiles[killerID] = kb.ID
			ds.killerNames[killerID] = kb.Name
			ds.killerSkins[killerID] = kb.Skin
		}
	}

	// Compute ranks before deleting any snakes, so multi-death ticks still
	// see the full standings.
	for victimID := range a.deaths {
		s := a.snakes[victimID]
		if s == nil {
			continue
		}
		rank := s.BestRank
		if current := a.currentRank(s); current <= 10 && (rank == 0 || uint8(current) < rank) {
			rank = uint8(current)
		}
		ds.ranks[victimID] = rank
	}

	// Process victims in ID order (corpse food draws from the arena RNG).
	ds.victims = ds.victims[:0]
	for victimID := range a.deaths {
		ds.victims = append(ds.victims, victimID)
	}
	slices.Sort(ds.victims)
	for _, victimID := range ds.victims {
		killerID := a.deaths[victimID]
		s := a.snakes[victimID]
		if s == nil {
			continue
		}
		score := s.Score()
		a.deathsTotal++
		a.spawnCorpseFood(s)
		killerProfileID := ds.killerProfiles[killerID]
		killerName := ds.killerNames[killerID]
		killerSkin := ds.killerSkins[killerID]
		a.removeSnake(victimID)

		// Collect victims per human killer so simultaneous kills arrive as a
		// single message instead of overwriting each other in the UI toast.
		if killerID != 0 && killerID != victimID {
			if kp := a.players[killerID]; kp != nil && kp.Conn != nil {
				if _, ok := ds.killVictims[killerID]; !ok {
					ds.killOrder = append(ds.killOrder, killerID)
				}
				ds.killVictims[killerID] = append(ds.killVictims[killerID], s.Name)
			}
		}

		// Viewers that could see the snake play the pop animation. The victim
		// gets the full Death message instead.
		var popMsg []byte
		for pid, viewer := range a.players {
			if pid == victimID || viewer.Conn == nil {
				continue
			}
			vs := a.snakes[pid]
			if vs == nil || !a.remoteDeathAudience(vs, s) {
				continue
			}
			if popMsg == nil {
				popMsg = a.encodeRemoteDeath(a.snakeNetID(s))
			}
			viewer.Conn.TrySend(popMsg)
		}

		if p := a.players[victimID]; p != nil {
			p.Alive = false
			p.DiedAt = a.tick
			p.DeathScore = score
			p.DeathPos = s.Head
			killerLabel := ds.killerNames[killerID]
			deathCause := a.deathCauses[victimID]
			if a.bombVictims[victimID] {
				killerLabel = bombDeathReason
				deathCause = protocol.DeathCauseNone
			}
			newRecord := false
			if p.ProfileID != 0 && a.statsSink != nil {
				newRecord = score > p.BestScore
				a.statsSink.RecordGame(GameResult{
					ProfileID:       p.ProfileID,
					Name:            p.Name,
					Skin:            p.Skin,
					Score:           score,
					KillerProfileID: killerProfileID,
					KillerName:      killerName,
					KillerSkin:      killerSkin,
				})
			}
			if score > p.BestScore || p.ProfileID == 0 {
				p.BestScore = max(p.BestScore, score)
			}
			best := p.BestScore
			if p.ProfileID == 0 {
				best = score
			}
			if p.Conn != nil {
				msg := a.encodeDeath(a.snakeNetID(s), ds.killerNets[killerID], score, best, newRecord, killerLabel, ds.ranks[victimID], deathCause)
				if !p.Conn.TrySend(msg) {
					// A momentarily full queue (a burst of pops) must not cost
					// the player the death screen and the session: retry.
					p.deathMsg = msg
					p.deathMsgTick = a.tick
					a.deathRetries = append(a.deathRetries, victimID)
				}
			} else {
				// Disconnected during the grace period: the game is over.
				a.dropPlayer(victimID)
			}
		}
		if b := a.bots[victimID]; b != nil {
			// Bots compete on the daily leaderboard too. Their high-bit bot ID
			// is used as a synthetic profile ID; a human or bot killer gets the
			// kill credit through the same result.
			if a.statsSink != nil {
				a.statsSink.RecordGame(GameResult{
					ProfileID:       b.ID,
					Name:            b.Name,
					Skin:            b.Skin,
					Score:           score,
					KillerProfileID: killerProfileID,
					KillerName:      killerName,
					KillerSkin:      killerSkin,
				})
			}
			// Quick respawn keeps the roster close to the configured count even
			// in the smaller, denser arena.
			b.RespawnAt = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
		}
	}
	for _, killerID := range ds.killOrder {
		kp := a.players[killerID]
		names := ds.killVictims[killerID]
		if kp == nil || kp.Conn == nil || len(names) == 0 {
			continue
		}
		kp.Conn.TrySend(encodeKillNotice(strings.Join(names, ", ")))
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

func (a *Arena) spawnCorpseFood(s *Snake) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	count := n
	if count > 220 {
		count = 220
	}
	// Almost all mass becomes a pile along the body, with every pellet capped
	// at corpseFoodMaxValue so corpse food never grows into oversized blobs.
	value := s.Mass * 0.85 / float64(count)
	if value < corpseFoodMinValue {
		value = corpseFoodMinValue
	} else if value > corpseFoodMaxValue {
		value = corpseFoodMaxValue
	}
	radius := s.Radius(a.cfg)
	// Scatter each pellet outward after the death burst by up to two body
	// thicknesses (body thickness = 2*radius), clamped to the playable zone.
	center := Vec2{}
	for _, p := range s.Segments {
		center.X += p.X
		center.Y += p.Y
	}
	center.X /= float64(n)
	center.Y /= float64(n)
	scatterPos := func(pos Vec2) Vec2 {
		dx, dy := pos.X-center.X, pos.Y-center.Y
		ang := a.rng.Float64() * 2 * math.Pi
		if math.Hypot(dx, dy) > 1e-6 {
			ang = math.Atan2(dy, dx) + (a.rng.Float64()-0.5)*math.Pi*0.8
		}
		dist := (4 * radius) * math.Sqrt(a.rng.Float64())
		x := pos.X + math.Cos(ang)*dist
		y := pos.Y + math.Sin(ang)*dist
		if a.arenaRadius > 0 {
			if d2 := x*x + y*y; d2 > a.arenaRadius*a.arenaRadius {
				scale := a.arenaRadius / math.Sqrt(d2)
				x *= scale
				y *= scale
			}
		}
		return Vec2{X: x, Y: y}
	}
	if n == 1 {
		a.spawnFood(scatterPos(s.Segments[0]), value, a.randomSkinFoodColor(s.Skin), FoodCorpse)
		return
	}
	// Make room up front; otherwise a full food cap drops the tail end of the
	// trail (spawnFood returns nil) and everything appears bunched near the
	// head.
	a.reserveFoodSlots(count)
	// Distribute drops evenly by arc length along the whole body (including a
	// half-step inset at both ends), instead of random jitter that can clump
	// pellets or leave gaps.
	cum := a.corpseCum[:0]
	if cap(cum) < n {
		cum = make([]float64, 0, max(n, 256))
	}
	cum = cum[:n]
	a.corpseCum = cum
	cum[0] = 0
	for i := 1; i < n; i++ {
		cum[i] = cum[i-1] + math.Hypot(s.Segments[i].X-s.Segments[i-1].X, s.Segments[i].Y-s.Segments[i-1].Y)
	}
	total := cum[n-1]
	if total < 1e-6 {
		for i := 0; i < count; i++ {
			a.spawnFood(scatterPos(s.Segments[0]), value, a.randomSkinFoodColor(s.Skin), FoodCorpse)
		}
		return
	}
	seg := 0
	for i := 0; i < count; i++ {
		target := total * (float64(i) + 0.5) / float64(count)
		for seg < n-2 && cum[seg+1] < target {
			seg++
		}
		p0, p1 := s.Segments[seg], s.Segments[seg+1]
		dx, dy := p1.X-p0.X, p1.Y-p0.Y
		segLen := cum[seg+1] - cum[seg]
		f := 0.0
		if segLen > 1e-9 {
			f = (target - cum[seg]) / segLen
		}
		if f < 0 {
			f = 0
		} else if f > 1 {
			f = 1
		}
		x := p0.X + dx*f
		y := p0.Y + dy*f
		// Small alternating lateral offset keeps neighboring drops visually
		// distinct without breaking the even spacing along the body.
		if segLen > 1e-9 {
			side := radius * 0.16
			if i%2 == 1 {
				side = -side
			}
			x += (-dy / segLen) * side
			y += (dx / segLen) * side
		}
		// Pick randomly from the snake's bright skin colours so multi-colour
		// skins leave a matching mix of pellets (dark accents are excluded).
		a.spawnFood(scatterPos(Vec2{X: x, Y: y}), value, a.randomSkinFoodColor(s.Skin), FoodCorpse)
	}
}
