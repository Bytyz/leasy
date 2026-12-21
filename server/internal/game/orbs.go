package game

import (
	"math"
)

const (
	// OrbTypeBomb is a floating bomb orb: touching it with a head explodes it;
	// unprotected snakes whose head is inside the blast radius also die.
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
	// OrbTypeCake doubles the snake mass, adding at most 1000 length; gain
	// clipped by the size cap is banked in the score.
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
	orbBombArmSeconds     = 3.0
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
	// ArmTick is when a bomb starts exploding on contact; 0 means armed.
	ArmTick uint64

	Speed       float64
	TargetSpeed float64
	turn        float64
	targetTurn  float64
	nextTurn    uint64
}

func (o *Orb) armedAt(tick uint64) bool {
	return o.Type != OrbTypeBomb || tick >= o.ArmTick
}

// orbRadiusForType is the pickup radius of an orb; all types share one size.
func orbRadiusForType(uint8) float64 { return orbRadius }

// targetOrbCount keeps one orb per alive snake in the arena (humans + bots).
// a.snakes only holds live snakes (removeSnake deletes from it).
func (a *Arena) targetOrbCount() int {
	return len(a.snakes)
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
	typ := a.nextOrbType()
	var armTick uint64
	if typ == OrbTypeBomb {
		armTick = a.tick + uint64(math.Round(orbBombArmSeconds*float64(a.cfg.TickRate)))
	}
	o := &Orb{
		ID:      a.nextOrbID,
		Pos:     pos,
		Vel:     Vec2{X: math.Cos(ang) * speed, Y: math.Sin(ang) * speed},
		Type:    typ,
		Alive:   true,
		ArmTick: armTick,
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
	f := a.factors(dt)
	for _, o := range a.orbs {
		if a.tick >= o.nextTurn {
			// New chaotic target direction and speed; both are reached
			// smoothly instead of snapping.
			o.targetTurn = (a.rng.Float64()*2 - 1) * 2.4
			o.TargetSpeed = orbSpeedMin + a.rng.Float64()*(orbSpeedMax-orbSpeedMin)
			o.nextTurn = a.tick + uint64(a.cfg.TickRate/2) + uint64(a.rng.Intn(a.cfg.TickRate+1))
		}
		o.turn += (o.targetTurn - o.turn) * f.orbTurn
		if o.turn != 0 {
			ang := o.turn * dt
			c, s := math.Cos(ang), math.Sin(ang)
			vx, vy := o.Vel.X, o.Vel.Y
			o.Vel.X = vx*c - vy*s
			o.Vel.Y = vx*s + vy*c
		}
		o.Speed += (o.TargetSpeed - o.Speed) * f.orbSpeed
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
	a.refreshSlotRadii()
	for _, o := range a.orbs {
		if o == nil || !o.Alive {
			continue
		}
		if !o.armedAt(a.tick) {
			continue
		}
		orbR := orbRadiusForType(o.Type)
		queryR := orbR + maxBodyRadius + 4
		items := a.segGrid.queryHeads(o.Pos.X, o.Pos.Y, queryR, a.orbSegScratch)
		a.orbSegScratch = items[:0]
		var hit *Snake
		best := math.MaxFloat64
		for i := range items {
			s := a.entrySnake(&items[i])
			if s == nil || s.removed || a.tick < s.ProtectUntil {
				continue
			}
			if _, dead := a.deaths[s.ID]; dead {
				continue
			}
			d2 := dist2(o.Pos, s.Head)
			reach := orbR + a.radiusOf(s)
			if d2 <= reach*reach && d2 < best {
				best = d2
				hit = s
			}
		}
		if hit == nil {
			continue
		}
		o.Alive = false
		beforeScore := hit.Score()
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
		// Let the human collector play positive/negative pickup feedback and
		// report the actual size delta for cake/poop. Bombs already have their
		// own explosion sound and death handling.
		if o.Type != OrbTypeBomb {
			var scoreDelta int32
			if o.Type == OrbTypeCake || o.Type == OrbTypePoop {
				scoreDelta = int32(int64(hit.Score()) - int64(beforeScore))
			}
			if p := a.players[hit.ID]; p != nil && p.Conn != nil {
				p.Conn.TrySend(encodeOrbPickup(o.Type, scoreDelta))
			}
		}
	}
}
