package game

import "math"

// collisionScratch holds per-tick maps reused across ticks (no allocations in
// the steady state).
type collisionScratch struct {
	headEdges     map[uint32][]uint32
	bodyHit       map[uint32]bodyHit
	border        map[uint32]bool
	adj           map[uint32][]uint32
	visited       map[uint32]bool
	clusterOf     map[uint32]int
	clusterWinner map[uint32]uint32
	stack         []uint32
	members       []uint32
}

type bodyHit struct {
	killer uint32
	depth  float64 // penetration; the deepest contact is the killer
}

func newCollisionScratch() collisionScratch {
	return collisionScratch{
		headEdges:     make(map[uint32][]uint32, 16),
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
	killerNames map[uint32]string
	ranks       map[uint32]uint8
	board       []*Snake
}

func newDeathScratch() deathScratch {
	return deathScratch{
		killerNames: make(map[uint32]string, 16),
		ranks:       make(map[uint32]uint8, 16),
		board:       make([]*Snake, 0, 1024),
	}
}

// maxBodyRadius is the cap applied by radiusForMass.
const maxBodyRadius = 80

func (a *Arena) detectCollisions() {
	c := &a.col
	c.reset()

	for _, s := range a.order {
		if s.removed || a.tick < s.ProtectUntil {
			continue
		}
		headR := s.Radius(a.cfg)
		items := a.segGrid.query(s.Head.X, s.Head.Y, headR+maxBodyRadius+4, a.segScratch)
		a.segScratch = items[:0]
		for _, e := range items {
			if e.SnakeID == s.ID {
				continue
			}
			other := a.snakes[e.SnakeID]
			if other == nil || a.tick < other.ProtectUntil {
				continue
			}
			depth := headR + other.Radius(a.cfg) - e.Dist
			if depth <= 0 {
				continue
			}
			if e.Head {
				c.headEdges[s.ID] = append(c.headEdges[s.ID], e.SnakeID)
			} else if h, ok := c.bodyHit[s.ID]; !ok || depth > h.depth ||
				(depth == h.depth && e.SnakeID < h.killer) {
				c.bodyHit[s.ID] = bodyHit{killer: e.SnakeID, depth: depth}
			}
		}
		if math.Hypot(s.Head.X, s.Head.Y)+headR >= a.arenaRadius {
			c.border[s.ID] = true
		}
	}

	// Head-on contacts form clusters of snakes whose heads touch each other.
	// Every cluster has exactly one winner (heaviest, then lowest ID); every
	// other member loses to that winner, so two worms can never eliminate each
	// other in a clean head-on crash. Contacts with snakes outside the cluster
	// (body or border) still apply to the winner as usual.
	if len(c.headEdges) > 0 {
		for s, opps := range c.headEdges {
			c.adj[s] = append(c.adj[s], opps...)
			for _, o := range opps {
				c.adj[o] = append(c.adj[o], s)
			}
		}
		clusterIndex := 0
		for start := range c.adj {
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
			winner := uint32(0)
			var w *Snake
			for _, id := range c.members {
				s := a.snakes[id]
				if s == nil {
					continue
				}
				if w == nil || s.Mass > w.Mass || (s.Mass == w.Mass && s.ID < winner) {
					winner = id
					w = s
				}
			}
			if w == nil {
				continue
			}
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
			}
		}
	}
}

// trackBestRanks records the best leaderboard position each snake reached.
// snakes must already be sorted by mass and limited to the top 10.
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
	for _, s := range a.snakes {
		if s != target && s.Mass > target.Mass {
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
	clear(ds.ranks)

	for _, killerID := range a.deaths {
		if killerID == 0 {
			continue
		}
		if k := a.snakes[killerID]; k != nil {
			ds.killerNames[killerID] = k.Name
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

	for victimID, killerID := range a.deaths {
		s := a.snakes[victimID]
		if s == nil {
			continue
		}
		score := s.Score()
		a.deathsTotal++
		a.spawnCorpseFood(s)
		a.removeSnake(victimID)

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
				popMsg = a.encodeRemoteDeath(victimID)
			}
			viewer.Conn.TrySend(popMsg)
		}

		if p := a.players[victimID]; p != nil {
			p.Alive = false
			p.DiedAt = a.tick
			p.DeathScore = score
			p.DeathPos = s.Head
			killerProfileID := uint32(0)
			if killerID != 0 {
				if killerPlayer := a.players[killerID]; killerPlayer != nil {
					killerProfileID = killerPlayer.ProfileID
				}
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
				msg := a.encodeDeath(victimID, killerID, score, best, newRecord, ds.killerNames[killerID], ds.ranks[victimID])
				if !p.Conn.TrySend(msg) {
					conn := p.Conn
					a.disconnectPlayer(p)
					conn.Close()
				}
			} else {
				// Disconnected during the grace period: the game is over.
				a.dropPlayer(victimID)
			}
		}
		if b := a.bots[victimID]; b != nil {
			// Quick respawn keeps the roster close to the configured count even
			// in the smaller, denser arena.
			b.RespawnAt = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
		}
	}
}

func (a *Arena) spawnCorpseFood(s *Snake) {
	if len(s.Segments) == 0 {
		return
	}
	count := len(s.Segments)
	if count > 220 {
		count = 220
	}
	step := (len(s.Segments) + count - 1) / count
	if step < 1 {
		step = 1
	}
	// Almost all mass becomes a dense pile along the body. Values are large,
	// so the client renders noticeably bigger pellets than boost crumbs.
	value := s.Mass * 0.85 / float64(count)
	if value < 0.5 {
		value = 0.5
	}
	color := uint8(s.Skin) % foodColorCount
	jitter := s.Radius(a.cfg) * 1.25
	for i := 0; i < len(s.Segments); i += step {
		seg := s.Segments[i]
		ox := (a.rng.Float64() - 0.5) * jitter
		oy := (a.rng.Float64() - 0.5) * jitter
		a.spawnFood(Vec2{X: seg.X + ox, Y: seg.Y + oy}, value, color, FoodCorpse)
	}
}
