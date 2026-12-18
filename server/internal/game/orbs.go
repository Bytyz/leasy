package game

import "math"

const (
	// OrbTypeBomb is a floating bomb orb: touching it with a head explodes it.
	OrbTypeBomb uint8 = iota
	// OrbTypeSpeed grants +20% of base speed for 10 seconds.
	OrbTypeSpeed
	// OrbTypeSlow applies -20% of base speed for 10 seconds.
	OrbTypeSlow
	orbTypeCount = 3

	orbRadius             = 15.0 // 50% larger than the previous radius 10
	orbSpeedMin           = 150.0
	orbSpeedMax           = 300.0
	orbSpeedResponseRate  = 1.8 // smooth acceleration/deceleration
	orbTurnResponseRate   = 3.0 // smooth angular-velocity changes
	orbSpawnPerTick       = 4
	orbSpeedBonusSeconds  = 10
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

func (a *Arena) spawnOrb() {
	// Orbs spawn at uniformly random points across the whole playable arena.
	pos := a.randomFoodPos()
	ang := a.rng.Float64() * 2 * math.Pi
	speed := orbSpeedMin + a.rng.Float64()*(orbSpeedMax-orbSpeedMin)
	o := &Orb{
		ID:    a.nextOrbID,
		Pos:   pos,
		Vel:   Vec2{X: math.Cos(ang) * speed, Y: math.Sin(ang) * speed},
		Type:  uint8(a.rng.Intn(orbTypeCount)),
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
	// Drop dead orbs and clamp to the current target count.
	live := a.orbs[:0]
	for _, o := range a.orbs {
		if o != nil && o.Alive {
			live = append(live, o)
		}
	}
	a.orbs = live
	target := a.targetOrbCount()
	if len(a.orbs) > target {
		a.orbs = a.orbs[:target]
	}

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
// and apply their blast; speed/slow bonuses are collected. Removed orbs are
// replaced by a freshly spawned random-type orb on the following tick.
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
		switch o.Type {
		case OrbTypeBomb:
			a.explodeBomb(hit)
		case OrbTypeSpeed:
			a.applyOrbSpeedBonus(hit, orbSpeedBonusKindUp)
		case OrbTypeSlow:
			a.applyOrbSpeedBonus(hit, orbSpeedBonusKindDown)
		}
	}
}

func (a *Arena) applyOrbSpeedBonus(s *Snake, kind uint8) {
	if s == nil {
		return
	}
	s.SpeedBonusKind = kind
	s.SpeedBonusUntil = a.tick + uint64(a.cfg.TickRate*orbSpeedBonusSeconds)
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
		reach := a.viewRadiusForMass(self.Mass) + radius + 200
		if dist2(self.Head, center) <= reach*reach {
			p.Conn.TrySend(msg)
		}
	}
}
