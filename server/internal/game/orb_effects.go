package game

import (
	"math"

	"leasy/server/internal/protocol"
)

// tailOutwardAngle returns the direction pointing straight out of the tail
// along the last body segment. Reversing into this direction continues the
// old body smoothly instead of bending into a kink on curved snakes.
func tailOutwardAngle(s *Snake) (float64, bool) {
	if s == nil {
		return 0, false
	}
	segs := s.Segments
	if len(segs) < 2 {
		return 0, false
	}
	tail := segs[len(segs)-1]
	for i := len(segs) - 2; i >= 0; i-- {
		dx := tail.X - segs[i].X
		dy := tail.Y - segs[i].Y
		if dx*dx+dy*dy > 1e-9 {
			return math.Atan2(dy, dx), true
		}
	}
	return 0, false
}

// startReverse begins the one-second reverse animation: the server holds the
// snake in place while clients animate the head moving along the body to the
// old tail. finishReverse applies the swapped state and reversed heading.
func (a *Arena) startReverse(s *Snake) {
	if s == nil || s.ReversePending || len(s.Segments) == 0 {
		return
	}
	oldTail := s.Segments[len(s.Segments)-1]
	newAngle := normalizeAngle(s.Angle + math.Pi)
	if out, ok := tailOutwardAngle(s); ok {
		newAngle = normalizeAngle(out)
	}
	s.ReverseFromAngle = s.Angle
	s.ReverseAngle = newAngle
	reach2 := 0.0
	for _, seg := range s.Segments {
		reach2 = max(reach2, dist2(s.Head, seg))
	}
	s.ReverseReach = math.Sqrt(reach2)
	s.ReverseStopUntil = a.tick + uint64(math.Round(orbReverseFreezeSecs*float64(a.cfg.TickRate)))
	s.ReversePending = true
	s.Speed = 0
	s.TargetAngle = s.Angle
	s.TurnVel = 0
	s.Boosting = false
	a.broadcastOrbReverse(s, oldTail, newAngle, orbReverseFreezeSecs)
}

// finishReverse swaps head and tail and turns the snake around after the
// reverse animation has completed.
func (a *Arena) finishReverse(s *Snake) {
	if s == nil || len(s.Segments) == 0 {
		s.ReversePending = false
		s.ReverseStopUntil = 0
		return
	}
	oldHead := s.Head
	oldSegments := s.Segments
	oldTail := oldSegments[len(oldSegments)-1]
	newAngle := s.ReverseAngle

	// Reverse the body and rebuild the travelled trail tail -> head so the
	// old head becomes the new tail.
	for i, j := 0, len(oldSegments)-1; i < j; i, j = i+1, j-1 {
		oldSegments[i], oldSegments[j] = oldSegments[j], oldSegments[i]
	}
	newTrail := make([]Vec2, 0, len(s.Trail)+1)
	newTrail = append(newTrail, oldHead)
	acc := 0.0
	px, py := oldHead.X, oldHead.Y
	for i := len(s.Trail) - 1; i >= 0 && acc < s.BodyLen; i-- {
		q := s.Trail[i]
		dx, dy := q.X-px, q.Y-py
		d := math.Hypot(dx, dy)
		if d <= 1e-9 {
			continue
		}
		if acc+d >= s.BodyLen {
			t := (s.BodyLen - acc) / d
			newTrail = append(newTrail, Vec2{X: px + dx*t, Y: py + dy*t})
			acc = s.BodyLen
			break
		}
		newTrail = append(newTrail, q)
		acc += d
		px, py = q.X, q.Y
	}
	if len(newTrail) == 1 {
		newTrail = append(newTrail, oldTail)
	} else {
		newTrail[len(newTrail)-1] = oldTail
	}
	trailLen := 0.0
	for i := 1; i < len(newTrail); i++ {
		trailLen += math.Hypot(newTrail[i].X-newTrail[i-1].X, newTrail[i].Y-newTrail[i-1].Y)
	}
	s.setTrail(newTrail)
	s.TrailLen = trailLen
	s.bodyEpoch = a.nextBodyEpoch()
	s.Head = oldTail
	s.Segments[0] = oldTail
	s.Angle = newAngle
	s.TargetAngle = newAngle
	s.TurnVel = 0
	s.ReversePending = false
	s.ReverseStopUntil = 0
	s.Speed = 0
	if p := a.players[s.ID]; p != nil {
		// InputAngle is the raw pointer angle; store it so that the (possibly
		// mirrored) steering target equals the new heading.
		p.InputAngle = a.steerAngle(s, newAngle)
	}
	if b := a.bots[s.ID]; b != nil {
		b.WantAngle = newAngle
		b.HasWant = true
	}
}

func (a *Arena) applyOrbSpeedBonus(s *Snake, kind uint8) {
	if s == nil {
		return
	}
	s.SpeedBonusKind = kind
	s.SpeedBonusUntil = a.tick + uint64(a.cfg.TickRate*orbSpeedBonusSeconds)
}

func (a *Arena) applyOrbInvis(s *Snake) {
	if s == nil {
		return
	}
	s.InvisUntil = a.tick + uint64(a.cfg.TickRate*orbInvisSeconds)
}

// applyOrbZoom activates the zoom-out bonus. Picking zoom while anti-zoom is
// active replaces it: the anti-zoom timer is cleared and zoom starts fresh.
func (a *Arena) applyOrbZoom(s *Snake) {
	if s == nil {
		return
	}
	s.AntiZoomUntil = 0
	s.ZoomUntil = a.tick + uint64(a.cfg.TickRate*orbZoomSeconds)
}

// applyOrbAntiZoom activates the narrow-view bonus. Picking it while zoom is
// active replaces it: the zoom timer is cleared and anti-zoom starts fresh.
func (a *Arena) applyOrbAntiZoom(s *Snake) {
	if s == nil {
		return
	}
	s.ZoomUntil = 0
	s.AntiZoomUntil = a.tick + uint64(a.cfg.TickRate*orbAntiZoomSeconds)
}

func (a *Arena) applyOrbInvert(s *Snake) {
	if s == nil {
		return
	}
	if a.tick >= s.InvertUntil {
		a.reanchorInput(s)
	}
	s.InvertUntil = a.tick + uint64(a.cfg.TickRate*orbInvertSeconds)
}

func (a *Arena) applyOrbMagnet(s *Snake) {
	if s == nil {
		return
	}
	s.MagnetUntil = a.tick + uint64(a.cfg.TickRate*orbMagnetSeconds)
}

// applyOrbCake doubles the snake's HUD length but adds at most 1000 length
// (100 mass). The size cap only limits mass: if part or all of the gain does
// not fit under maxSnakeMass, the clipped mass is banked and still adds to the
// score (+1000 for a snake of 100+ mass, even at the size cap).
func (a *Arena) applyOrbCake(s *Snake) {
	if s == nil {
		return
	}
	gain := s.Mass
	if maxGain := orbCakeMaxGainLength / 10.0; gain > maxGain {
		gain = maxGain
	}
	if gain <= 0 {
		return
	}
	remaining := maxSnakeMass - s.Mass
	if remaining < 0 {
		remaining = 0
	}
	if gain <= remaining {
		s.Mass += gain
		return
	}
	s.Mass = maxSnakeMass
	s.bankedMass += gain - remaining
}

// applyOrbPoop halves the snake's HUD length but removes at most 1000 length
// (100 mass) and never drops the snake below 20 mass:
// new mass = max(20, mass - min(mass/2, 100)).
func (a *Arena) applyOrbPoop(s *Snake) {
	if s == nil {
		return
	}
	loss := s.Mass / 2
	if maxLoss := orbPoopMaxLossLength / 10.0; loss > maxLoss {
		loss = maxLoss
	}
	if loss > 0 {
		s.Mass -= loss
	}
	if s.Mass < orbPoopMinMass {
		s.Mass = orbPoopMinMass
	}
}

func (a *Arena) snakeSpeedFactor(s *Snake) float64 {
	if s == nil || a.tick >= s.SpeedBonusUntil {
		return 1
	}
	switch s.SpeedBonusKind {
	case orbSpeedBonusKindUp:
		return 1.2
	case orbSpeedBonusKindDown:
		return 0.8
	}
	return 1
}

func (a *Arena) explodeBomb(hit *Snake) {
	if hit == nil {
		return
	}
	center := hit.Head
	blastR := 3 * hit.Radius(a.cfg)
	// The snake that touched the bomb always dies, protected or not; the
	// loop below only catches the other snakes in the blast.
	a.deaths[hit.ID] = 0
	a.bombVictims[hit.ID] = true

	// The blast catches unprotected snakes by their heads only: a body
	// segment inside the blast radius does not kill if the head is outside.
	for _, s := range a.snakes {
		if s == nil || s.removed || s.ID == hit.ID || a.tick < s.ProtectUntil {
			continue
		}
		if _, dead := a.deaths[s.ID]; dead {
			continue
		}
		dx, dy := s.Head.X-center.X, s.Head.Y-center.Y
		reach := blastR + a.radiusOf(s)
		if dx*dx+dy*dy > reach*reach {
			continue
		}
		a.deaths[s.ID] = 0
		a.bombVictims[s.ID] = true
	}
	a.broadcastOrbBoom(center, blastR)
}

// encodeOrbPickup tells the collecting player which orb type was picked up and
// the actual score delta for cake/poop (0 for every other type).
func encodeOrbPickup(typ uint8, scoreDelta int32) []byte {
	w := protocol.New(protocol.MsgOrbPickup)
	w.U8(typ)
	w.SignedVarint(scoreDelta)
	return w.B
}

// encodeOrbReverse tells clients that snakeID will flip head<->tail: the head
// moves along the body to (x, y) over freezeSeconds and turns to angle.
func (a *Arena) encodeOrbReverse(netID uint16, x, y, angle, freeze float64) []byte {
	w := protocol.New(protocol.MsgOrbReverse)
	w.U16(netID)
	w.F32(float32(x))
	w.F32(float32(y))
	w.F32(float32(angle))
	w.F32(float32(freeze))
	return w.B
}

// mayViewSnake reports whether viewer vs could plausibly see any part of
// snake d (head, middle or tail inside its view radius plus a margin).
func (a *Arena) mayViewSnake(vs *Snake, d *Snake) bool {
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

func (a *Arena) broadcastOrbReverse(s *Snake, targetHead Vec2, angle, freeze float64) {
	if s == nil {
		return
	}
	msg := a.encodeOrbReverse(s.netID, targetHead.X, targetHead.Y, angle, freeze)
	for _, p := range a.players {
		if p == nil || p.Conn == nil {
			continue
		}
		if p.ID == s.ID {
			p.Conn.TrySend(msg)
			continue
		}
		vs := a.snakes[p.ID]
		if vs == nil || !p.Alive || !a.mayViewSnake(vs, s) {
			continue
		}
		p.Conn.TrySend(msg)
	}
}

func (a *Arena) broadcastOrbBoom(center Vec2, radius float64) {
	msg := a.encodeOrbBoom(center, radius)
	for _, p := range a.players {
		if p.Conn == nil || !p.Alive {
			continue
		}
		self := a.snakes[p.ID]
		if self == nil {
			continue
		}
		reach := a.viewRadiusForSnake(self) + radius + 200
		if dist2(self.Head, center) <= reach*reach {
			p.Conn.TrySend(msg)
		}
	}
}
