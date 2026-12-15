package game

import (
	"sort"

	"leasy/server/internal/protocol"
)

const maxVisibleSnakes = 14

type renderSnake struct {
	snake *Snake
	dist  float64 // squared distance from the viewer to the nearest body point
}

func snapshotPointBudget(dist2 float64) int {
	switch {
	case dist2 < 750*750:
		return 40
	case dist2 < 1400*1400:
		return 28
	default:
		return 18
	}
}

func (a *Arena) encodeWelcome(p *Player, s *Snake) []byte {
	w := protocol.NewCap(protocol.MsgWelcome, 512)
	w.U32(p.ID)
	w.U32(uint32(a.tick))
	w.U8(uint8(a.cfg.TickRate))
	w.U8(uint8(a.cfg.SnapshotRate))
	w.U8(p.Skin)
	w.Str(p.Name)
	w.F32(float32(a.cfg.ArenaRadius))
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
	return w.B
}

func (a *Arena) sendSnapshot(p *Player) bool {
	if p.Conn == nil {
		return false
	}
	msg := a.encodeSnapshot(p)
	if p.Conn.TrySend(msg) {
		a.snapshotsSent++
		a.snapshotBytes += uint64(len(msg))
		return true
	}
	a.snapshotsDropped++
	return false
}

func (a *Arena) encodeSnapshot(p *Player) []byte {
	radius := a.cfg.ArenaRadius
	tick := a.tick
	self := a.snakes[p.ID]
	alive := p.Alive && self != nil

	// Own stop ability state for prediction and HUD.
	var stopRemaining, stopCooldown float64
	if self != nil {
		if a.snakeStopped(self) {
			stopRemaining = float64(self.StopUntil-a.tick+1) / float64(a.cfg.TickRate)
		}
		if self.StopReadyAt > a.tick {
			stopCooldown = float64(self.StopReadyAt-a.tick) / float64(a.cfg.TickRate)
		}
	}

	// Food diff. The player only receives newly visible pellets and removals;
	// steady state costs almost nothing.
	removes := a.foodRemoves[:0]
	adds := a.foodAdds[:0]
	viewR := a.cfg.ViewRadius
	if self != nil {
		viewR = a.viewRadiusForMass(self.Mass)
	}
	if alive {
		foods := a.foodGrid.query(self.Head.X, self.Head.Y, viewR, a.foodQuery)
		a.foodQuery = foods
		for _, f := range foods {
			if _, ok := p.SeenFood[f.ID]; !ok {
				adds = append(adds, f)
			}
			p.SeenFood[f.ID] = tick
		}
		for id, last := range p.SeenFood {
			if last != tick {
				removes = append(removes, id)
				delete(p.SeenFood, id)
			}
		}
	}
	// While dead we leave the food diff untouched: the client keeps a frozen
	// view under the death overlay, and the next respawn snapshot removes the
	// old area and adds the new one.
	a.foodAdds = adds
	a.foodRemoves = removes

	// Visible snakes. Self is always included. The closest 20 are sent, with a
	// per-snake point budget so distant bodies cost fewer bytes.
	visible := a.visibleSnakes[:0]
	clear(a.visibleScratch)
	if alive {
		entries := a.segGrid.queryBroad(self.Head.X, self.Head.Y, viewR+90, a.segScratch)
		for _, e := range entries {
			if e.SnakeID == p.ID {
				continue
			}
			if _, ok := a.snakes[e.SnakeID]; !ok {
				continue
			}
			d2 := e.Dist * e.Dist
			if old, ok := a.visibleScratch[e.SnakeID]; !ok || d2 < old {
				a.visibleScratch[e.SnakeID] = d2
			}
		}
		a.segScratch = entries[:0]

		visible = append(visible, renderSnake{snake: self})
		for id, d2 := range a.visibleScratch {
			visible = append(visible, renderSnake{snake: a.snakes[id], dist: d2})
		}
		// Self is first; sort only the remote snakes.
		sort.Slice(visible[1:], func(i, j int) bool { return visible[1+i].dist < visible[1+j].dist })
		if len(visible) > maxVisibleSnakes {
			visible = visible[:maxVisibleSnakes]
		}
	}
	a.visibleSnakes = visible

	w := protocol.NewCap(protocol.MsgSnapshot, 2048)
	w.U32(uint32(tick))
	w.U32(p.LastSeq)
	w.F32(float32(a.arenaRadius))
	w.F32(float32(stopRemaining))
	w.F32(float32(stopCooldown))
	w.U16(uint16(len(visible)))
	for _, item := range visible {
		s := item.snake
		if s == nil {
			continue
		}
		flags := uint8(0)
		if s.Boosting {
			flags |= protocol.FlagBoost
		}
		if s.ID == p.ID {
			flags |= protocol.FlagSelf
		}
		if a.snakeStopped(s) {
			flags |= protocol.FlagStopped
		}
		w.U32(s.ID)
		w.U8(flags)
		w.U8(s.Skin)
		w.F32(float32(s.Mass))
		w.U16(protocol.Quantize(s.Head.X, radius))
		w.U16(protocol.Quantize(s.Head.Y, radius))
		w.U16(protocol.QuantizeAngle(s.Angle))
		w.Str(s.Name)

		if s.ID == p.ID {
			w.U16(0)
			continue
		}
		maxPts := snapshotPointBudget(item.dist)
		bodyN := len(s.Segments) - 1
		if bodyN < 0 {
			bodyN = 0
		}
		step := 1
		if bodyN > maxPts {
			step = (bodyN + maxPts - 1) / maxPts
		}
		count := 0
		last := -1
		for i := 1; i < len(s.Segments); i += step {
			count++
			last = i
		}
		if len(s.Segments) > 1 && last != len(s.Segments)-1 {
			count++
		}
		w.U16(uint16(count))
		for i := 1; i < len(s.Segments); i += step {
			seg := s.Segments[i]
			w.U16(protocol.Quantize(seg.X, radius))
			w.U16(protocol.Quantize(seg.Y, radius))
		}
		if len(s.Segments) > 1 && last != len(s.Segments)-1 {
			seg := s.Segments[len(s.Segments)-1]
			w.U16(protocol.Quantize(seg.X, radius))
			w.U16(protocol.Quantize(seg.Y, radius))
		}
	}

	w.U16(uint16(len(adds)))
	for _, f := range adds {
		w.U32(f.ID)
		w.U16(protocol.Quantize(f.Pos.X, radius))
		w.U16(protocol.Quantize(f.Pos.Y, radius))
		w.U8(f.Color)
		w.U8(uint8(f.Kind))
		value := f.Value * 10
		if value < 1 {
			value = 1
		} else if value > 65535 {
			value = 65535
		}
		w.U16(uint16(value))
	}
	w.U16(uint16(len(removes)))
	for _, id := range removes {
		w.U32(id)
	}
	return w.B
}

func (a *Arena) encodeLeaderboard(snakes []*Snake) []byte {
	w := protocol.NewCap(protocol.MsgLeaderboard, 1024)
	w.U8(uint8(len(snakes)))
	for _, s := range snakes {
		w.U32(s.ID)
		w.U32(s.Score())
		w.U16(protocol.Quantize(s.Head.X, a.cfg.ArenaRadius))
		w.U16(protocol.Quantize(s.Head.Y, a.cfg.ArenaRadius))
		w.Str(s.Name)
	}
	return w.B
}

func (a *Arena) encodeDeath(victimID, killerID, score, bestScore uint32, newRecord bool, killerName string, rank uint8) []byte {
	w := protocol.NewCap(protocol.MsgDeath, 512)
	w.U32(victimID)
	w.U32(killerID)
	w.U32(score)
	w.U32(bestScore)
	if newRecord {
		w.U8(1)
	} else {
		w.U8(0)
	}
	w.Str(killerName)
	// Appended after killerName so older clients can still parse the message.
	w.U8(rank)
	return w.B
}

func (a *Arena) encodeRemoteDeath(snakeID uint32) []byte {
	w := protocol.NewCap(protocol.MsgRemoteDeath, 8)
	w.U32(snakeID)
	return w.B
}

func encodeError(code uint8, message string) []byte {
	w := protocol.New(protocol.MsgError)
	w.U8(code)
	w.Str(message)
	return w.B
}

func encodePong(clientTime float64) []byte {
	w := protocol.New(protocol.MsgPong)
	w.F64(clientTime)
	return w.B
}
