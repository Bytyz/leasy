package game

import (
	"math"
	"slices"
	"strings"

	"leasy/server/internal/protocol"
)

// Death handling: who died this tick (collected in Arena.deaths by the
// collision, orb and disconnect passes), what each victim and its viewers
// are told, and the corpse food left behind.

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
	a.pruneDeathLog()
	ds := &a.deathScratch
	clear(ds.killerNames)
	clear(ds.killerProfiles)
	clear(ds.killerSkins)
	clear(ds.killerNets)
	clear(ds.ranks)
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

		// Viewers whose last snapshot carried the snake play its pop
		// animation: the next snapshot of each lists it (SnapDeaths, N18/N19).
		a.deathLog = append(a.deathLog, deathLogEntry{tick: a.tick, id: victimID, netID: a.snakeNetID(s)})

		if p := a.players[victimID]; p != nil {
			p.Alive = false
			p.DiedAt = a.tick
			p.DeathScore = score
			p.DeathPos = s.Head
			killerLabel := ds.killerNames[killerID]
			deathCause := a.deathCauses[victimID]
			winChance := a.deathChances[victimID]
			if a.bombVictims[victimID] {
				killerLabel = bombDeathReason
				deathCause = protocol.DeathCauseNone
				winChance = 0
			} else if deathCause == protocol.DeathCauseMouth {
				killerLabel = "Mouth"
				winChance = 0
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
				msg := a.encodeDeath(a.snakeNetID(s), ds.killerNets[killerID], score, best, newRecord, killerLabel, ds.ranks[victimID], deathCause, winChance)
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

// deathLogEntry is one death for the snapshot SnapDeaths blocks.
type deathLogEntry struct {
	tick  uint64
	id    uint32
	netID uint16
}

// deathLogSeconds bounds how far back a viewer's next snapshot can look for
// deaths (a viewer whose snapshots stall longer just sees snakes vanish).
const deathLogSeconds = 3

func (a *Arena) pruneDeathLog() {
	keep := a.tick - min(a.tick, a.cfg.secondsToTicks(deathLogSeconds))
	i := 0
	for i < len(a.deathLog) && a.deathLog[i].tick < keep {
		i++
	}
	if i > 0 {
		n := copy(a.deathLog, a.deathLog[i:])
		a.deathLog = a.deathLog[:n]
	}
}

// viewerDeaths appends the net IDs of snakes that died since the viewer's
// previous snapshot (tick prevTick) and were in that snapshot. The log is in
// tick order, so only its tail is scanned.
func (a *Arena) viewerDeaths(p *Player, prevTick uint32, dst []uint16, reset bool) []uint16 {
	if reset || len(a.deathLog) == 0 {
		return dst
	}
	log := a.deathLog
	// From the previous snapshot's tick on (inclusive: a death applied after
	// a snapshot of the same tick is still news). The known check below
	// keeps any death from being listed twice.
	i, _ := slices.BinarySearchFunc(log, prevTick, func(e deathLogEntry, t uint32) int {
		if uint32(e.tick) < t {
			return -1
		}
		return 1
	})
	for _, e := range log[i:] {
		if e.id == p.ID {
			continue // the victim gets its own Death message
		}
		if k, ok := p.known[e.netID]; ok && k.seen == p.snapCount-1 {
			dst = append(dst, e.netID)
		}
	}
	return dst
}
