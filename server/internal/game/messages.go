package game

import "leasy/server/internal/protocol"

// sendLeaderboard sends the top 10 to every alive player (all=true, once a
// second) or only to players that just joined/respawned (all=false). Dead
// players and players in the menu keep the board they have. The order comes
// from updateRanks, which ran earlier in the same tick.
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
	for _, p := range a.players {
		if p.Conn == nil || !(p.greetPending || (all && p.Alive)) {
			continue
		}
		if !p.Conn.TrySend(a.encodeLeaderboard(p, top)) {
			// The client missed names it was assumed to have.
			clear(p.sync.lbNames)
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

// encodeLeaderboard builds the top list for one viewer. Names are sent only
// the first time this viewer sees a net ID/identity on the board; positions
// of invisible snakes are withheld (minimap).
func (a *Arena) encodeLeaderboard(p *Player, snakes []*Snake) []byte {
	w := protocol.NewCap(protocol.MsgLeaderboard, 256)
	w.U8(uint8(len(snakes)))
	sy := &p.sync
	if sy.lbNames == nil {
		sy.lbNames = make(map[uint16]uint32, 16)
	}
	radius := a.quantRadius()
	for _, s := range snakes {
		flags := uint8(0)
		if ident, ok := sy.lbNames[s.netID]; !ok || ident != s.ident {
			flags |= protocol.LeaderName
			sy.lbNames[s.netID] = s.ident
		}
		hidden := a.tick < s.InvisUntil && s.ID != p.ID
		if hidden {
			flags |= protocol.LeaderHidden
		}
		w.U16(s.netID)
		w.U8(flags)
		w.Uvarint(uint64(s.Score()))
		if !hidden {
			w.U16(protocol.Quantize(s.Head.X, radius))
			w.U16(protocol.Quantize(s.Head.Y, radius))
		}
		if flags&protocol.LeaderName != 0 {
			w.Str(s.Name)
		}
	}
	if len(sy.lbNames) > 256 {
		// Bound the cache; the next boards simply resend names.
		clear(sy.lbNames)
	}
	return w.B
}

func encodeKillNotice(victimName string) []byte {
	w := protocol.New(protocol.MsgKillNotice)
	w.Str(victimName)
	return w.B
}

func (a *Arena) encodeDeath(victimNet, killerNet uint16, score, bestScore uint32, newRecord bool, killerName string, rank, deathCause uint8) []byte {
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
	return w.B
}

func (a *Arena) encodeRemoteDeath(netID uint16) []byte {
	w := protocol.NewCap(protocol.MsgRemoteDeath, 4)
	w.U16(netID)
	return w.B
}

func encodeError(code uint8, message string) []byte {
	w := protocol.New(protocol.MsgError)
	w.U8(code)
	w.Str(message)
	return w.B
}

// remoteDeathAudience reports whether viewer vs could plausibly see any part
// of the dying snake d (head, middle or tail inside its view radius).
func (a *Arena) remoteDeathAudience(vs *Snake, d *Snake) bool {
	r := a.viewRadiusForSnake(vs) + 200
	r2 := r * r
	if dist2(vs.Head, d.Head) <= r2 {
		return true
	}
	n := len(d.Segments)
	if n == 0 {
		return false
	}
	return dist2(vs.Head, d.Segments[n/2]) <= r2 || dist2(vs.Head, d.Segments[n-1]) <= r2
}
