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

func radiusForMass(cfg Config, mass float64) float64 {
	if mass < 0 {
		mass = 0
	}
	r := cfg.RadiusBase + cfg.RadiusScale*math.Sqrt(mass)
	if r > 80 {
		r = 80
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
