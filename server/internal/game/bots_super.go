package game

import (
	"math"
)

type superObstacle struct {
	x1, y1, x2, y2 float64
	radius         float64 // combined snake radii (own + other)
	// Bounding box of the segment, used to skip obstacles that cannot lower
	// the current step's minimum clearance without computing the distance.
	minX, minY, maxX, maxY float64
}

type superDynamicObstacle struct {
	x, y   float64
	vx, vy float64
	radius float64
}

type superPathEval struct {
	collision bool
	minClear  float64
	minWall   float64
	risk      float64
}

// Candidate steering targets are offsets from the desired heading. They cover
// the whole circle so an emergency escape can point anywhere, even backwards.
var superCandidateOffsets = [...]float64{
	0,
	0.2, -0.2, 0.4, -0.4, 0.65, -0.65, 0.9, -0.9,
	1.2, -1.2, 1.55, -1.55, 1.95, -1.95,
	2.4, -2.4, 2.85, -2.85, math.Pi,
}

// collectSuperObstacles snapshots nearby bodies, predicted moving heads and
// bombs for the super-bot safety planner. Bodies are static capsules; heads
// and bombs are extrapolated linearly over the simulation horizon.
func (a *Arena) collectSuperObstacles(s *Snake) {
	ownR := s.Radius(a.cfg)
	hx, hy := s.Head.X, s.Head.Y
	maxTravel := a.cfg.BoostSpeed * superHorizon
	queryR := maxTravel + ownR + maxBodyRadius + 80
	items := a.segGrid.query(hx, hy, queryR, a.superSegScratch)
	a.superObstacles = a.superObstacles[:0]
	for _, e := range items {
		if e.SnakeID == s.ID {
			continue
		}
		other := a.snakes[e.SnakeID]
		if other == nil || other.removed {
			continue
		}
		a.superObstacles = append(a.superObstacles, superObstacle{
			x1: e.X1, y1: e.Y1, x2: e.X2, y2: e.Y2,
			radius: ownR + other.Radius(a.cfg),
			minX:   math.Min(e.X1, e.X2), minY: math.Min(e.Y1, e.Y2),
			maxX: math.Max(e.X1, e.X2), maxY: math.Max(e.Y1, e.Y2),
		})
	}
	a.superSegScratch = items[:0]

	a.superDynamic = a.superDynamic[:0]
	headRange := maxTravel*2 + ownR + maxBodyRadius + 120
	headRange2 := headRange * headRange
	for _, other := range a.order {
		if other == nil || other == s || other.removed {
			continue
		}
		dx, dy := other.Head.X-hx, other.Head.Y-hy
		if dx*dx+dy*dy > headRange2 {
			continue
		}
		predSpeed := math.Max(other.Speed, a.cfg.BaseSpeed)
		a.superDynamic = append(a.superDynamic, superDynamicObstacle{
			x: other.Head.X, y: other.Head.Y,
			vx:     math.Cos(other.Angle) * predSpeed,
			vy:     math.Sin(other.Angle) * predSpeed,
			radius: ownR + other.Radius(a.cfg) + superHeadExtraMargin,
		})
	}

	orbRange := maxTravel + orbSpeedMax*superHorizon + ownR + maxBodyRadius + 120
	orbRange2 := orbRange * orbRange
	for _, o := range a.orbs {
		if o == nil || !o.Alive || o.Type != OrbTypeBomb {
			continue
		}
		dx, dy := o.Pos.X-hx, o.Pos.Y-hy
		if dx*dx+dy*dy > orbRange2 {
			continue
		}
		a.superDynamic = append(a.superDynamic, superDynamicObstacle{
			x: o.Pos.X, y: o.Pos.Y,
			vx: o.Vel.X, vy: o.Vel.Y,
			radius: ownR + orbRadiusForType(o.Type) + superBombMargin,
		})
	}

	// Ground mouths (both warning and active) are stationary circles. The
	// planner keeps a margin from the collision radius so super bots route
	// around them deterministically.
	mouthRange := maxTravel + ownR + a.mouthRadius() + 160
	mouthRange2 := mouthRange * mouthRange
	for _, m := range a.mouths {
		if m == nil {
			continue
		}
		dx, dy := m.Pos.X-hx, m.Pos.Y-hy
		if dx*dx+dy*dy > mouthRange2 {
			continue
		}
		a.superDynamic = append(a.superDynamic, superDynamicObstacle{
			x: m.Pos.X, y: m.Pos.Y,
			radius: ownR + a.mouthRadius() + superMouthMargin,
		})
	}
}

// evalSuperPath simulates steering toward candidateAngle with the same target
// slew and turn/speed response used by applyBotControl/moveSnake, scoring the
// minimum surface clearance and the squared deficit from the safe margins.
func (a *Arena) evalSuperPath(s *Snake, candidateAngle, targetSpeed float64) superPathEval {
	ownR := s.Radius(a.cfg)
	dt := superHorizon / float64(superSimSteps)
	angle := s.Angle
	turnVel := s.TurnVel
	target := s.TargetAngle
	speed := s.Speed
	if speed <= 0 {
		speed = a.cfg.BaseSpeed
	}
	x, y := s.Head.X, s.Head.Y
	minClear := math.MaxFloat64
	minWall := math.MaxFloat64
	riskSum := 0.0
	// Constant per call: dt is fixed, so the response factors are too.
	steerK := 1 - math.Exp(-dt/botSteerTau)
	speedK := 1 - math.Exp(-dt*speedResponseRate)
	maxStep := botSteerMaxRate * dt
	for step := 1; step <= superSimSteps; step++ {
		diff := angleDelta(target, candidateAngle)
		dTarget := diff * steerK
		if dTarget > maxStep {
			dTarget = maxStep
		} else if dTarget < -maxStep {
			dTarget = -maxStep
		}
		target = normalizeAngle(target + dTarget)
		angle = turnTowardBot(angle, target, &turnVel, a.cfg.TurnRate, dt)
		speed += (targetSpeed - speed) * speedK
		x += math.Cos(angle) * speed * dt
		y += math.Sin(angle) * speed * dt

		wallClear := a.arenaRadius - (math.Hypot(x, y) + ownR)
		if wallClear < minWall {
			minWall = wallClear
		}
		stepMin := wallClear
		for i := range a.superObstacles {
			ob := &a.superObstacles[i]
			// The segment lies inside its bounding box, so its distance is at
			// least the box distance: when even that cannot beat stepMin the
			// exact distance is skipped (same result, far fewer square roots).
			reach := stepMin + ob.radius + 1e-6
			if reach <= 0 {
				continue
			}
			// Builtin max inlines; math.Max is an assembly call per use and
			// dominated the super bots' tick (same result for these finite values).
			bx := max(0, ob.minX-x, x-ob.maxX)
			by := max(0, ob.minY-y, y-ob.maxY)
			if bx*bx+by*by >= reach*reach {
				continue
			}
			clear := pointSegmentDistance(x, y, ob.x1, ob.y1, ob.x2, ob.y2) - ob.radius
			if clear < stepMin {
				stepMin = clear
			}
		}
		t := float64(step) * dt
		for i := range a.superDynamic {
			d := &a.superDynamic[i]
			ox := d.x + d.vx*t
			oy := d.y + d.vy*t
			clear := math.Hypot(x-ox, y-oy) - d.radius
			if clear < stepMin {
				stepMin = clear
			}
		}
		if stepMin < minClear {
			minClear = stepMin
		}
		if stepMin < superSafeMargin {
			deficit := superSafeMargin - stepMin
			riskSum += deficit * deficit
		}
		if wallClear < superWallMargin {
			deficit := superWallMargin - wallClear
			riskSum += deficit * deficit * superWallWeight
		}
	}
	return superPathEval{
		collision: minClear <= 0,
		minClear:  minClear,
		minWall:   minWall,
		risk:      riskSum / float64(superSimSteps),
	}
}

// superSteer runs the full-circle safety planner and picks the safest feasible
// steering target. Survival dominates when the current path is an emergency;
// otherwise the bot still prefers headings close to its desired hunting/food
// direction. Boost is allowed only when the same path is safe at boost speed.
func (a *Arena) superSteer(b *Bot, s *Snake, desired float64, wantBoost bool) {
	a.collectSuperObstacles(s)
	cur := a.evalSuperPath(s, s.TargetAngle, a.cfg.BaseSpeed)
	emergency := cur.collision || cur.minClear < superEmergencyClear || cur.minWall < superEmergencyWall
	alignWeight := superAlignWeight
	if emergency {
		alignWeight = 0
	}

	bestAngle := desired
	bestScore := -math.MaxFloat64
	for _, off := range superCandidateOffsets {
		cand := normalizeAngle(desired + off)
		ev := a.evalSuperPath(s, cand, a.cfg.BaseSpeed)
		var score float64
		if ev.collision {
			score = -1e9 + ev.minClear*1000 - ev.risk*1e-4
		} else {
			score = alignWeight*math.Cos(off) - ev.risk*superRiskWeight +
				0.4*math.Cos(angleDelta(cand, s.TargetAngle))
		}
		if score > bestScore {
			bestScore = score
			bestAngle = cand
		}
	}

	boost := false
	if wantBoost && !emergency && s.Mass > a.superBoostFloor() && s.Mass <= superBoostMaxMass {
		evBoost := a.evalSuperPath(s, bestAngle, a.cfg.BoostSpeed)
		if !evBoost.collision && evBoost.minClear >= superBoostMinClear && evBoost.minWall >= superBoostMinWall {
			boost = true
		}
	}
	b.WantAngle = bestAngle
	b.WantBoost = boost
	b.HasWant = true
	if cur.collision && math.Abs(angleDelta(s.Angle, bestAngle)) > 0.5 {
		a.botTrySlow(s)
	}
}

func (a *Arena) superBoostFloor() float64 {
	return math.Max(a.cfg.MinBoostMass*1.25, a.cfg.MinBoostMass+5)
}

func (a *Arena) superBoostAllowed(s *Snake) bool {
	return s != nil && s.Mass > a.superBoostFloor() && s.Mass <= superBoostMaxMass
}

// botTrySlow activates the same 1s half-speed ability a human gets from RMB.
func (a *Arena) botTrySlow(s *Snake) {
	if s == nil || a.snakeSlowed(s) || a.tick < s.StopReadyAt {
		return
	}
	s.StopUntil = a.tick + a.cfg.StopTicks()
	s.StopReadyAt = a.tick + a.cfg.StopCooldownTicks()
}

// superPrey picks the most attractive victim nearby, preferring weaker snakes
// while still hunting larger ones. It sticks to the current prey briefly to
// avoid target flicker, and penalizes prey near the arena wall where a chase
// would be riskier.
func (a *Arena) superPrey(b *Bot, s *Snake) *Snake {
	const huntRange = 650.0
	var best *Snake
	bestScore := math.MaxFloat64
	var cached *Snake
	cachedScore := math.MaxFloat64
	for _, other := range a.order {
		if other == nil || other.ID == s.ID || other.removed {
			continue
		}
		if a.tick < other.ProtectUntil {
			continue
		}
		if _, dead := a.deaths[other.ID]; dead {
			continue
		}
		d := math.Sqrt(dist2(s.Head, other.Head))
		if d > huntRange {
			continue
		}
		score := d
		if other.Mass > s.Mass*2 {
			score += 220
		} else if other.Mass < s.Mass*0.6 {
			score -= 160
		}
		if dCenter := math.Hypot(other.Head.X, other.Head.Y); dCenter > a.arenaRadius*0.78 {
			score += 600
		}
		if other.ID == b.TargetID {
			cached = other
			cachedScore = score
		}
		if score < bestScore {
			best = other
			bestScore = score
		}
	}
	if cached != nil && cachedScore <= bestScore+320 {
		return cached
	}
	return best
}

// thinkSuper is the super-bot brain: fast reactions, boost bursts, RMB slow
// for tighter cuts/escapes, prey interception/encircling, and above all a
// survival-first safety planner that checks every steering option against
// bodies, moving heads, bombs and the arena wall before committing.
func (a *Arena) thinkSuper(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	if s.ReversePending {
		b.WantAngle = s.Angle
		b.WantBoost = false
		b.HasWant = true
		return
	}
	radius := s.Radius(a.cfg)
	boostFloor := a.superBoostFloor()
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	toCenter := math.Atan2(-s.Head.Y, -s.Head.X)

	// Stay well away from the shrinking/expanding arena boundary.
	if distFromCenter > a.arenaRadius*0.72 {
		a.superSteer(b, s, toCenter, false)
		b.NextThink = a.tick
		return
	}

	// Early escape intent when something dangerous is near the current path;
	// the safety planner still picks the ultimately safest steered heading.
	if danger, ok := a.nearestDanger(s, 340, radius+200, 400); ok {
		escape := a.bestEscapeAngle(s, danger, 320, 300, 0.72, proEscapeOffsets[:])
		wantBoost := false
		if d := math.Hypot(danger.X-s.Head.X, danger.Y-s.Head.Y); d < radius+90 {
			wantBoost = a.superBoostAllowed(s)
		}
		a.superSteer(b, s, escape, wantBoost)
		b.NextThink = a.tick
		return
	}

	var prey *Snake
	if a.tick >= b.HuntCooldownUntil {
		if b.HuntUntil == 0 {
			prey = a.superPrey(b, s)
			if prey != nil {
				b.HuntUntil = a.tick + uint64(math.Round(float64(a.cfg.TickRate)*superHuntSeconds))
				b.TargetID = prey.ID
			}
		} else if a.tick < b.HuntUntil {
			prey = a.superPrey(b, s)
			if prey != nil {
				b.TargetID = prey.ID
			} else {
				b.HuntUntil = 0
				b.TargetID = 0
				b.LastTargetID = 0
				b.OrbitDir = 0
				b.HuntCooldownUntil = a.tick + uint64(a.cfg.TickRate*superHuntRestSeconds)
			}
		} else {
			b.HuntUntil = 0
			b.TargetID = 0
			b.LastTargetID = 0
			b.OrbitDir = 0
			b.HuntCooldownUntil = a.tick + uint64(a.cfg.TickRate*superHuntRestSeconds)
		}
	}
	if prey != nil {
		b.TargetID = prey.ID
		preyR := prey.Radius(a.cfg)
		orbitR := math.Max(150, preyR*3+radius*2)
		dx, dy := prey.Head.X-s.Head.X, prey.Head.Y-s.Head.Y
		d := math.Hypot(dx, dy)
		angleTo := math.Atan2(dy, dx)
		velX := math.Cos(prey.Angle) * prey.Speed
		velY := math.Sin(prey.Angle) * prey.Speed

		if d > orbitR*1.45 {
			// Hunt: steer toward a predicted intercept; boost only when the
			// safety planner confirms the boosted path is wide open.
			ownSpeed := a.cfg.BaseSpeed
			if s.Mass > boostFloor {
				ownSpeed = a.cfg.BoostSpeed
			}
			lead := math.Min(0.9, d/math.Max(1, ownSpeed))
			ix := prey.Head.X + velX*lead*0.85
			iy := prey.Head.Y + velY*lead*0.85
			desired := normalizeAngle(math.Atan2(iy-s.Head.Y, ix-s.Head.X))
			// With boost drain scaling up with size, super bots spend boost
			// only while the percentage cost is still low and save mass when big.
			wantBoost := a.superBoostAllowed(s) && d > orbitR*1.65 && d < 1650
			a.superSteer(b, s, desired, wantBoost)
			if math.Abs(angleDelta(s.Angle, b.WantAngle)) > 0.65 && d < 760 {
				a.botTrySlow(s)
			}
		} else {
			// Encircle: orbit the prey's projected head so the trailing body
			// closes a ring around it and blocks its escape routes.
			if b.OrbitDir == 0 || b.LastTargetID != prey.ID {
				longWay := normalizeAngle(angleTo + math.Pi/2)
				shortWay := normalizeAngle(angleTo - math.Pi/2)
				if math.Abs(angleDelta(s.Angle, longWay)) <= math.Abs(angleDelta(s.Angle, shortWay)) {
					b.OrbitDir = 1
				} else {
					b.OrbitDir = -1
				}
				b.LastTargetID = prey.ID
			}
			tx := prey.Head.X + velX*0.16
			ty := prey.Head.Y + velY*0.16
			rdx, rdy := tx-s.Head.X, ty-s.Head.Y
			rd := math.Hypot(rdx, rdy)
			radial := math.Atan2(rdy, rdx)
			bias := clamp((rd-orbitR)/orbitR, -0.9, 0.9)
			desired := normalizeAngle(radial + b.OrbitDir*(math.Pi/2-bias))
			wantBoost := a.superBoostAllowed(s) && rd > orbitR*1.35
			a.superSteer(b, s, desired, wantBoost)
			if !a.snakeSlowed(s) && a.tick >= s.StopReadyAt {
				turn := math.Abs(angleDelta(s.Angle, b.WantAngle))
				if rd < orbitR*1.1 || (rd < orbitR*1.6 && turn > 0.65) {
					a.botTrySlow(s)
				}
			}
		}
		b.NextThink = a.tick
		return
	}
	b.TargetID = 0
	b.LastTargetID = 0
	b.OrbitDir = 0

	if food := a.bestFood(s, 2600, true, a.arenaRadius*0.85); food != nil {
		d := math.Sqrt(dist2(s.Head, food.Pos))
		desired := normalizeAngle(math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X))
		wantBoost := a.superBoostAllowed(s) && d > 650 && food.Value >= botLargeFoodValue
		a.superSteer(b, s, desired, wantBoost)
		b.NextThink = a.tick
		return
	}

	desired := normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*0.8)
	a.superSteer(b, s, desired, false)
	b.NextThink = a.tick
}
