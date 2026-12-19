package game

import "math"

type Vec2 struct {
	X, Y float64
}

func (v Vec2) Add(o Vec2) Vec2 { return Vec2{v.X + o.X, v.Y + o.Y} }
func (v Vec2) Sub(o Vec2) Vec2 { return Vec2{v.X - o.X, v.Y - o.Y} }
func (v Vec2) Len() float64    { return math.Sqrt(v.X*v.X + v.Y*v.Y) }
func (v Vec2) Len2() float64   { return v.X*v.X + v.Y*v.Y }

func dist2(a, b Vec2) float64 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	return dx*dx + dy*dy
}

// pointSegmentDistance returns the distance from p to the capsule spine
// segment a-b. This is the exact boundary used by the client's thick stroke.
func pointSegmentDistance(px, py, ax, ay, bx, by float64) float64 {
	dx := bx - ax
	dy := by - ay
	if dx == 0 && dy == 0 {
		ex, ey := px-ax, py-ay
		return math.Sqrt(ex*ex + ey*ey)
	}
	t := ((px-ax)*dx + (py-ay)*dy) / (dx*dx + dy*dy)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	// Coordinates are bounded by the arena, so the overflow-safe (and much
	// slower) math.Hypot is unnecessary here; this is the hottest function.
	ex := px - (ax + dx*t)
	ey := py - (ay + dy*t)
	return math.Sqrt(ex*ex + ey*ey)
}

// closestPointOnSegment returns the point on segment a-b nearest to p.
func closestPointOnSegment(px, py, ax, ay, bx, by float64) (float64, float64) {
	dx := bx - ax
	dy := by - ay
	if dx == 0 && dy == 0 {
		return ax, ay
	}
	t := ((px-ax)*dx + (py-ay)*dy) / (dx*dx + dy*dy)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return ax + dx*t, ay + dy*t
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func normalizeAngle(a float64) float64 {
	a = math.Mod(a, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	return a
}

// angleDelta returns the shortest signed difference from a to b.
func angleDelta(a, b float64) float64 {
	d := math.Mod(b-a+math.Pi, 2*math.Pi)
	if d < 0 {
		d += 2 * math.Pi
	}
	return d - math.Pi
}

func turnToward(current, target, maxStep float64) float64 {
	d := angleDelta(current, target)
	if d > maxStep {
		d = maxStep
	} else if d < -maxStep {
		d = -maxStep
	}
	return normalizeAngle(current + d)
}

// turnTowardBot is the bot variant of turnToward: heading turn rate is eased
// through an angular acceleration limit, so bots draw smooth arcs instead of
// snapping between full-rate left/right turns whenever their target changes.
func turnTowardBot(current, target float64, vel *float64, maxRate, dt float64) float64 {
	const response = 7.0  // 1/s, heading convergence
	const maxAccel = 26.0 // rad/s^2
	diff := angleDelta(current, target)
	desired := clamp(diff*response, -maxRate, maxRate)
	maxDV := maxAccel * dt
	dv := clamp(desired-*vel, -maxDV, maxDV)
	*vel += dv
	return normalizeAngle(current + *vel*dt)
}

// turnTowardPlayer gives human steering a ~0.1s response delay and angular
// inertia: the turn rate ramps up to maxRate in ~0.1s and reverses through
// zero instead of snapping when the pointer swings left/right. Keep the
// constants in sync with turnTowardPlayer in client/src/game/predicted.ts.
func turnTowardPlayer(current, target float64, vel *float64, maxRate, dt float64) float64 {
	const response = 10.0 // 1/s, heading convergence (~0.1s)
	const maxAccel = 42.0 // rad/s^2, full turn rate in ~0.1s
	diff := angleDelta(current, target)
	desired := clamp(diff*response, -maxRate, maxRate)
	maxDV := maxAccel * dt
	dv := clamp(desired-*vel, -maxDV, maxDV)
	*vel += dv
	return normalizeAngle(current + *vel*dt)
}

const (
	// maxSnakeMass caps both snake length (HUD length = mass * 10, so 50,000)
	// and growth beyond which food/cake no longer increase mass. Radius and
	// segment count are additionally capped at maxBodyRadius and MaxSegments.
	maxSnakeMass   = 5000.0
	maxSnakeLength = maxSnakeMass * 10
)

func radiusForMass(cfg Config, mass float64) float64 {
	if mass < 0 {
		mass = 0
	}
	r := cfg.RadiusBase + cfg.RadiusScale*math.Sqrt(mass)
	if r > maxBodyRadius {
		r = maxBodyRadius
	}
	return r
}

func scoreForMass(mass float64) uint32 {
	if mass < 0 {
		mass = 0
	}
	return uint32(mass * 10)
}

func (a *Arena) segmentCountForMass(mass float64) int {
	n := a.cfg.BaseSegments + int(mass*a.cfg.SegmentsPerMass)
	if n > a.cfg.MaxSegments {
		n = a.cfg.MaxSegments
	}
	if n < 8 {
		n = 8
	}
	return n
}

func (a *Arena) spacingForMass(mass float64) float64 {
	s := radiusForMass(a.cfg, mass) * a.cfg.SpacingFactor
	if s < 4 {
		s = 4
	}
	return s
}

// Tail growth is smoothed in world length so eating a big pellet / corpse
// chunk never teleports the tail backwards. Keep these constants in sync with
// client/src/game/predicted.ts. Beyond the stored trail history the tail is
// pinned at the oldest trail point instead of being extrapolated.
const (
	tailGrowRate     = 8.0
	tailShrinkRate   = 12.0
	tailGrowMaxSpeed = 600.0 // world units per second
)

func (a *Arena) bodyLengthForMass(mass float64) float64 {
	n := a.segmentCountForMass(mass)
	if n <= 1 {
		return 0
	}
	return a.spacingForMass(mass) * float64(n-1)
}

func smoothBodyLength(current, target, dt float64) float64 {
	if current <= 0 {
		return target
	}
	diff := target - current
	if diff > 0 {
		step := diff * (1 - math.Exp(-dt*tailGrowRate))
		if maxStep := tailGrowMaxSpeed * dt; step > maxStep {
			step = maxStep
		}
		if step > diff {
			step = diff
		}
		return current + step
	}
	if diff < 0 {
		step := -diff * (1 - math.Exp(-dt*tailShrinkRate))
		if maxStep := tailGrowMaxSpeed * dt; step > maxStep {
			step = maxStep
		}
		if step > -diff {
			step = -diff
		}
		return current - step
	}
	return current
}

// viewRadiusForMass matches the client camera: a small snake sees a smaller
// slice of the world, which cuts snapshot cost dramatically at high CCU.
func (a *Arena) viewRadiusForMass(mass float64) float64 {
	r := 1200 + 20*math.Sqrt(math.Max(0, mass))
	if r > a.cfg.ViewRadius {
		r = a.cfg.ViewRadius
	}
	if r < 1200 {
		r = 1200
	}
	return r
}

// viewRadiusForSnake returns the mass-based interest radius. The zoom bonus is
// a camera zoom-in (+50% capped at +50%), so it never needs a wider snapshot
// subscription radius.
func (a *Arena) viewRadiusForSnake(s *Snake) float64 {
	if s == nil {
		return a.cfg.ViewRadius
	}
	return a.viewRadiusForMass(s.Mass)
}
