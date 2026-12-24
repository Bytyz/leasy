package game

import "leasy/server/internal/protocol"

// lbEntry is one leaderboard row as of the board tick.
type lbEntry struct {
	id        uint32
	netID     uint16
	ident     uint32
	name      string
	score     uint32
	x, y      uint16
	invisible bool
}

// sendLeaderboard refreshes the top 10 and marks it due for every alive
// player (all=true, once a second) or only for players that just joined or
// respawned (all=false). It rides in each player's next snapshot (N18), so
// dead players and players in the menu keep the board they have. The order
// comes from updateRanks, which ran earlier in the same tick.
func (a *Arena) sendLeaderboard(all bool) {
	if !all && !a.greetsPending {
		return
	}
	if a.ranksTick != a.tick {
		a.updateRanks()
	}
	top := a.rankScratch
	if len(top) > 10 {
		top = top[:10]
	}
	if all {
		a.trackBestRanks(top)
	}
	radius := a.quantRadius()
	a.lbTop = a.lbTop[:0]
	for _, s := range top {
		a.lbTop = append(a.lbTop, lbEntry{
			id:        s.ID,
			netID:     s.netID,
			ident:     s.ident,
			name:      s.Name,
			score:     s.Score(),
			x:         protocol.Quantize(s.Head.X, radius),
			y:         protocol.Quantize(s.Head.Y, radius),
			invisible: a.tick < s.InvisUntil,
		})
	}
	for _, p := range a.players {
		if p.Conn != nil && (p.greetPending || (all && p.Alive)) {
			p.lbDue = true
		}
	}
}

func (a *Arena) sendFatal(conn Conn, code uint8, message string) {
	conn.TrySend(encodeError(code, message))
	conn.Close()
}

func (a *Arena) encodeWelcome(p *Player, s *Snake) []byte {
	w := protocol.NewCap(protocol.MsgWelcome, 512)
	w.U16(a.netID(p.ID))
	w.U32(uint32(a.tick))
	w.U8(uint8(a.cfg.TickRate))
	w.U8(uint8(a.cfg.SnapshotRate))
	w.U8(p.Skin)
	w.Str(p.Name)
	// Exact quantization bound and food grid geometry: the client derives
	// each pellet's cell from its position with the same float64 math.
	w.F64(a.quantRadius())
	w.F64(a.foodGrid.origin)
	w.F64(a.foodGrid.cellSize)
	w.U16(uint16(a.foodGrid.n))
	w.U8(a.foodPosBits) // low coordinate bits of grouped food adds
	w.F32(float32(a.cfg.StartMass))
	w.F32(float32(a.cfg.MinBoostMass))
	w.F32(float32(a.cfg.BaseSpeed))
	w.F32(float32(a.cfg.BoostSpeed))
	w.F32(float32(a.cfg.TurnRate))
	w.F32(float32(a.cfg.BoostDrain))
	w.F32(float32(a.cfg.RadiusBase))
	w.F32(float32(a.cfg.RadiusScale))
	w.F32(float32(a.cfg.SpacingFactor))
	w.F32(float32(a.cfg.SegmentsPerMass))
	w.U16(uint16(a.cfg.BaseSegments))
	w.U16(uint16(a.cfg.MaxSegments))
	// Current playable circle radius (the field above is the full radius used
	// for coordinate quantization).
	w.F32(float32(a.arenaRadius))
	w.U8(protocol.ProtocolVersion)
	return w.B
}

func (a *Arena) encodeOrbBoom(center Vec2, radius float64) []byte {
	w := protocol.NewCap(protocol.MsgOrbBoom, 16)
	w.F32(float32(center.X))
	w.F32(float32(center.Y))
	w.F32(float32(radius))
	return w.B
}

// writeLeaderboard writes the SnapLeaderboard block for one viewer. Names
// are sent only the first time this viewer sees a net ID/identity on the
// board; positions of invisible snakes are withheld (minimap).
func (a *Arena) writeLeaderboard(w *protocol.Writer, p *Player) {
	w.U8(uint8(len(a.lbTop)))
	sy := &p.sync
	if sy.lbNames == nil {
		sy.lbNames = make(map[uint16]uint32, 16)
	}
	if len(sy.lbNames) > 256 {
		// Bound the cache; names are simply resent.
		clear(sy.lbNames)
	}
	for i := range a.lbTop {
		e := &a.lbTop[i]
		flags := uint8(0)
		if ident, ok := sy.lbNames[e.netID]; !ok || ident != e.ident {
			flags |= protocol.LeaderName
			sy.lbNames[e.netID] = e.ident
		}
		hidden := e.invisible && e.id != p.ID
		if hidden {
			flags |= protocol.LeaderHidden
		}
		w.U16(e.netID)
		w.U8(flags)
		w.Uvarint(uint64(e.score))
		if !hidden {
			w.U16(e.x)
			w.U16(e.y)
		}
		if flags&protocol.LeaderName != 0 {
			w.Str(e.name)
		}
	}
}

func encodeKillNotice(victimName string) []byte {
	w := protocol.New(protocol.MsgKillNotice)
	w.Str(victimName)
	return w.B
}

func (a *Arena) encodeDeath(victimNet, killerNet uint16, score, bestScore uint32, newRecord bool, killerName string, rank, deathCause, winChance uint8) []byte {
	w := protocol.NewCap(protocol.MsgDeath, 512)
	w.U16(victimNet)
	w.U16(killerNet)
	w.U32(score)
	w.U32(bestScore)
	if newRecord {
		w.U8(1)
	} else {
		w.U8(0)
	}
	w.Str(killerName)
	// Appended after killerName. The client rejects trailing bytes, so any
	// new field here needs a protocol version bump.
	w.U8(rank)
	w.U8(deathCause)
	w.U8(winChance)
	return w.B
}

func encodeError(code uint8, message string) []byte {
	w := protocol.New(protocol.MsgError)
	w.U8(code)
	w.Str(message)
	return w.B
}
