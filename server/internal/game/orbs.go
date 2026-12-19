package game

import (
	"math"

	"leasy/server/internal/protocol"
)

const (
	// OrbTypeBomb is a floating bomb orb: touching it with a head explodes it.
	OrbTypeBomb uint8 = iota
	// OrbTypeSpeed grants +20% of base speed for 10 seconds.
	OrbTypeSpeed
	// OrbTypeSlow applies -20% of base speed for 10 seconds.
	OrbTypeSlow
	// OrbTypeReverse swaps the snake's head and tail.
	OrbTypeReverse
	// OrbTypeInvis makes the snake 98% transparent (alpha 0.02) for 10 seconds.
	OrbTypeInvis
	// OrbTypeZoom zooms the camera out by +50 percentage points for 10 seconds
	// (capped at +50% zoom-out distance).
	OrbTypeZoom
	// OrbTypeMagnet pulls/eats nearby food within orbMagnetRadius for 10s.
	OrbTypeMagnet
	// OrbTypeCake doubles the snake mass, adding at most 1000 length.
	OrbTypeCake
	// OrbTypePoop halves the snake mass, removing at most 1000 length and
	// never dropping below 20 mass.
	OrbTypePoop
	// OrbTypeAntiZoom narrows visibility for 10 seconds: zooms the camera in
	// by 50 percentage points, capped at -50% zoom-out (factor max 1.5).
	OrbTypeAntiZoom
	// OrbTypeInvert swaps left/right human controls for 10 seconds.
	OrbTypeInvert
	orbTypeCount = 11

	orbRadius             = 15.0 // 50% larger than the previous radius 10
	orbSpeedMin           = 150.0
	orbSpeedMax           = 300.0
	orbSpeedResponseRate  = 1.8 // smooth acceleration/deceleration
	orbTurnResponseRate   = 3.0 // smooth angular-velocity changes
	orbSpawnPerTick       = 4
	orbSpeedBonusSeconds  = 10
	orbInvisSeconds       = 10
	orbZoomSeconds        = 10
	orbAntiZoomSeconds    = 10
	orbInvertSeconds      = 10
	orbMagnetSeconds      = 10
	orbMagnetRadius       = 200.0
	orbReverseFreezeSecs  = 1.0
	orbCakeMaxGainLength  = 1000.0 // HUD length (mass * 10)
	orbPoopMaxLossLength  = 1000.0 // HUD length (mass * 10)
	orbPoopMinMass        = 20.0
	orbSpeedBonusKindUp   = 1
	orbSpeedBonusKindDown = 2
	bombDeathReason       = "Boom-shakalaka!"
)

type Orb struct {
	ID    uint32
	Pos   Vec2
	Vel   Vec2
	Type  uint8
	Alive bool

	Speed       float64
	TargetSpeed float64
	turn        float64
	targetTurn  float64
	nextTurn    uint64
}

func orbRadiusForType(typ uint8) float64 {
	switch typ {
	case OrbTypeBomb:
		return orbRadius
	default:
		return orbRadius
	}
}

// targetOrbCount keeps one orb per alive snake in the arena (humans + bots).
func (a *Arena) targetOrbCount() int {
	snakes := 0
	for _, s := range a.snakes {
		if s != nil && !s.removed {
			snakes++
		}
	}
	return snakes
}

func (a *Arena) aliveOrbCount() int {
	count := 0
	for _, o := range a.orbs {
		if o != nil && o.Alive {
			count++
		}
	}
	return count
}

// nextOrbType returns the currently least represented bonus type, so alive
// orbs always keep an equal (within one when the total is not divisible by
// orbTypeCount) number of each bonus.
func (a *Arena) nextOrbType() uint8 {
	var counts [orbTypeCount]int
	for _, o := range a.orbs {
		if o != nil && o.Alive && int(o.Type) < orbTypeCount {
			counts[o.Type]++
		}
	}
	start := a.rng.Intn(orbTypeCount)
	best := start
	bestCount := counts[start]
	for i := 1; i < orbTypeCount; i++ {
		t := (start + i) % orbTypeCount
		if counts[t] < bestCount {
			best = t
			bestCount = counts[t]
		}
	}
	return uint8(best)
}

// pickOrbSpawnPos chooses the most isolated of several uniformly random
// candidate points. This keeps the bonus orbs evenly spread over the arena
// instead of occasionally clustering by pure chance.
func (a *Arena) pickOrbSpawnPos() Vec2 {
	const candidates = 16
	var best Vec2
	bestMinD2 := -1.0
	for i := 0; i < candidates; i++ {
		pos := a.randomFoodPos()
		minD2 := math.MaxFloat64
		for _, o := range a.orbs {
			if o == nil || !o.Alive {
				continue
			}
			if d2 := dist2(pos, o.Pos); d2 < minD2 {
				minD2 = d2
			}
		}
		if minD2 > bestMinD2 {
			bestMinD2 = minD2
			best = pos
		}
	}
	return best
}

func (a *Arena) spawnOrb() {
	// Orbs spawn at uniformly random points across the whole playable arena,
	// with best-candidate spacing to avoid clumps.
	pos := a.pickOrbSpawnPos()
	ang := a.rng.Float64() * 2 * math.Pi
	speed := orbSpeedMin + a.rng.Float64()*(orbSpeedMax-orbSpeedMin)
	o := &Orb{
		ID:    a.nextOrbID,
		Pos:   pos,
		Vel:   Vec2{X: math.Cos(ang) * speed, Y: math.Sin(ang) * speed},
		Type:  a.nextOrbType(),
		Alive: true,
	}
	a.nextOrbID++
	if a.nextOrbID == 0 {
		a.nextOrbID = 1
	}
	o.Speed = speed
	o.TargetSpeed = speed
	o.turn = (a.rng.Float64()*2 - 1) * 1.6
	o.targetTurn = o.turn
	o.nextTurn = a.tick + uint64(a.cfg.TickRate/2) + uint64(a.rng.Intn(a.cfg.TickRate+1))
	a.orbs = append(a.orbs, o)
}

func (a *Arena) updateOrbs(dt float64) {
	// Drop dead orbs, then top up to one orb per alive snake. Never delete a
	// live orb just because the target dropped (a bot died or a player left):
	// that made orbs vanish in front of players. Excess orbs are consumed
	// naturally and no replacements spawn until the count is back in line.
	live := a.orbs[:0]
	for _, o := range a.orbs {
		if o != nil && o.Alive {
			live = append(live, o)
		}
	}
	a.orbs = live
	target := a.targetOrbCount()

	limit := a.arenaRadius - orbRadius
	if limit < 0 {
		limit = 0
	}
	limit2 := limit * limit
	for _, o := range a.orbs {
		if a.tick >= o.nextTurn {
			// New chaotic target direction and speed; both are reached
			// smoothly instead of snapping.
			o.targetTurn = (a.rng.Float64()*2 - 1) * 2.4
			o.TargetSpeed = orbSpeedMin + a.rng.Float64()*(orbSpeedMax-orbSpeedMin)
			o.nextTurn = a.tick + uint64(a.cfg.TickRate/2) + uint64(a.rng.Intn(a.cfg.TickRate+1))
		}
		o.turn += (o.targetTurn - o.turn) * (1 - math.Exp(-dt*orbTurnResponseRate))
		if o.turn != 0 {
			ang := o.turn * dt
			c, s := math.Cos(ang), math.Sin(ang)
			vx, vy := o.Vel.X, o.Vel.Y
			o.Vel.X = vx*c - vy*s
			o.Vel.Y = vx*s + vy*c
		}
		o.Speed += (o.TargetSpeed - o.Speed) * (1 - math.Exp(-dt*orbSpeedResponseRate))
		if o.Speed < orbSpeedMin {
			o.Speed = orbSpeedMin
		} else if o.Speed > orbSpeedMax {
			o.Speed = orbSpeedMax
		}
		if cur := math.Hypot(o.Vel.X, o.Vel.Y); cur > 1e-9 {
			scale := o.Speed / cur
			o.Vel.X *= scale
			o.Vel.Y *= scale
		}
		o.Pos.X += o.Vel.X * dt
		o.Pos.Y += o.Vel.Y * dt
		if limit2 > 0 {
			if d2 := o.Pos.X*o.Pos.X + o.Pos.Y*o.Pos.Y; d2 > limit2 {
				d := math.Sqrt(d2)
				nx, ny := o.Pos.X/d, o.Pos.Y/d
				o.Pos.X, o.Pos.Y = nx*limit, ny*limit
				if dot := o.Vel.X*nx + o.Vel.Y*ny; dot > 0 {
					o.Vel.X -= 2 * dot * nx
					o.Vel.Y -= 2 * dot * ny
				}
			}
		}
	}

	for i := 0; i < orbSpawnPerTick && len(a.orbs) < target; i++ {
		a.spawnOrb()
	}
}

// detectOrbHits checks whether an orb touches a snake head. Bomb orbs explode
// and apply their blast; bonuses are collected. Removed orbs are replaced by a
// freshly spawned orb (keeping all bonus types balanced) on the following tick.
func (a *Arena) detectOrbHits() {
	if len(a.orbs) == 0 {
		return
	}
	for _, o := range a.orbs {
		if o == nil || !o.Alive {
			continue
		}
		queryR := orbRadiusForType(o.Type) + maxBodyRadius + 4
		items := a.segGrid.query(o.Pos.X, o.Pos.Y, queryR, a.orbSegScratch)
		a.orbSegScratch = items[:0]
		var hit *Snake
		best := math.MaxFloat64
		orbR := orbRadiusForType(o.Type)
		for _, e := range items {
			if !e.Head {
				continue
			}
			s := a.snakes[e.SnakeID]
			if s == nil || s.removed || a.tick < s.ProtectUntil {
				continue
			}
			if _, dead := a.deaths[s.ID]; dead {
				continue
			}
			d2 := dist2(o.Pos, s.Head)
			reach := orbR + s.Radius(a.cfg)
			if d2 <= reach*reach && d2 < best {
				best = d2
				hit = s
			}
		}
		if hit == nil {
			continue
		}
		o.Alive = false
		// Let the human collector play positive/negative pickup feedback.
		// Bombs already have their own explosion sound.
		if o.Type != OrbTypeBomb {
			if p := a.players[hit.ID]; p != nil && p.Conn != nil {
				p.Conn.TrySend(encodeOrbPickup(o.Type))
			}
		}
		switch o.Type {
		case OrbTypeBomb:
			a.explodeBomb(hit)
		case OrbTypeSpeed:
			a.applyOrbSpeedBonus(hit, orbSpeedBonusKindUp)
		case OrbTypeSlow:
			a.applyOrbSpeedBonus(hit, orbSpeedBonusKindDown)
		case OrbTypeReverse:
			a.startReverse(hit)
		case OrbTypeInvis:
			a.applyOrbInvis(hit)
		case OrbTypeZoom:
			a.applyOrbZoom(hit)
		case OrbTypeMagnet:
			a.applyOrbMagnet(hit)
		case OrbTypeCake:
			a.applyOrbCake(hit)
		case OrbTypePoop:
			a.applyOrbPoop(hit)
		case OrbTypeAntiZoom:
			a.applyOrbAntiZoom(hit)
		case OrbTypeInvert:
			a.applyOrbInvert(hit)
		}
	}
}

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
	s.Trail = newTrail
	s.TrailLen = trailLen
	s.Head = oldTail
	s.Segments[0] = oldTail
	s.Angle = newAngle
	s.TargetAngle = newAngle
	s.TurnVel = 0
	s.ReversePending = false
	s.ReverseStopUntil = 0
	s.Speed = 0
	if p := a.players[s.ID]; p != nil {
		p.InputAngle = newAngle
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
// active neutralizes both bonuses (both timers are cleared).
func (a *Arena) applyOrbZoom(s *Snake) {
	if s == nil {
		return
	}
	if a.tick < s.AntiZoomUntil {
		s.AntiZoomUntil = 0
		s.ZoomUntil = 0
		return
	}
	s.ZoomUntil = a.tick + uint64(a.cfg.TickRate*orbZoomSeconds)
}

// applyOrbAntiZoom activates the narrow-view (opposite) bonus. Picking it
// while zoom is active neutralizes both bonuses (both timers are cleared).
func (a *Arena) applyOrbAntiZoom(s *Snake) {
	if s == nil {
		return
	}
	if a.tick < s.ZoomUntil {
		s.ZoomUntil = 0
		s.AntiZoomUntil = 0
		return
	}
	s.AntiZoomUntil = a.tick + uint64(a.cfg.TickRate*orbAntiZoomSeconds)
}

func (a *Arena) applyOrbInvert(s *Snake) {
	if s == nil {
		return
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
// (100 mass), never exceeding maxSnakeMass: new mass = min(max, mass + min(mass, 100)).
func (a *Arena) applyOrbCake(s *Snake) {
	if s == nil || s.Mass >= maxSnakeMass {
		return
	}
	gain := s.Mass
	if maxGain := orbCakeMaxGainLength / 10.0; gain > maxGain {
		gain = maxGain
	}
	if remaining := maxSnakeMass - s.Mass; gain > remaining {
		gain = remaining
	}
	if gain > 0 {
		s.Mass += gain
	}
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
	// The hit snake always dies, even if its body entry was not picked up by
	// the query for some reason.
	a.deaths[hit.ID] = 0
	a.bombVictims[hit.ID] = true

	queryR := blastR + maxBodyRadius + 4
	items := a.segGrid.query(center.X, center.Y, queryR, a.orbBlastScratch)
	a.orbBlastScratch = items[:0]
	for _, e := range items {
		s := a.snakes[e.SnakeID]
		if s == nil || s.removed || a.tick < s.ProtectUntil {
			continue
		}
		if e.Dist > blastR+s.Radius(a.cfg) {
			continue
		}
		a.deaths[s.ID] = 0
		a.bombVictims[s.ID] = true
	}
	a.broadcastOrbBoom(center, blastR)
}

// encodeOrbPickup tells the collecting player which orb type was picked up.
func encodeOrbPickup(typ uint8) []byte {
	b := make([]byte, 2)
	b[0] = protocol.MsgOrbPickup
	b[1] = typ
	return b
}

// encodeOrbReverse tells clients that snakeID will flip head<->tail: the head
// moves along the body to (x, y) over freezeSeconds and turns to angle.
func (a *Arena) encodeOrbReverse(id uint32, x, y, angle, freeze float64) []byte {
	w := protocol.New(protocol.MsgOrbReverse)
	w.U32(id)
	w.F32(float32(x))
	w.F32(float32(y))
	w.F32(float32(angle))
	w.F32(float32(freeze))
	return w.B
}

func (a *Arena) broadcastOrbReverse(s *Snake, targetHead Vec2, angle, freeze float64) {
	if s == nil {
		return
	}
	msg := a.encodeOrbReverse(s.ID, targetHead.X, targetHead.Y, angle, freeze)
	for _, p := range a.players {
		if p == nil || p.Conn == nil {
			continue
		}
		if p.ID == s.ID {
			p.Conn.TrySend(msg)
			continue
		}
		vs := a.snakes[p.ID]
		if vs == nil || !p.Alive || !a.remoteDeathAudience(vs, s) {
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
