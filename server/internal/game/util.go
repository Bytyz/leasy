package game

import "math"

type Vec2 struct {
	X, Y float64
}

func (v Vec2) Sub(o Vec2) Vec2 { return Vec2{v.X - o.X, v.Y - o.Y} }
func (v Vec2) Len() float64    { return math.Sqrt(v.X*v.X + v.Y*v.Y) }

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

// Steering response: the heading's angular velocity eases toward
// diff*response (capped at the turn rate) through an angular acceleration
// limit, so heading changes draw smooth arcs instead of snapping between
// full-rate left/right turns.
const (
	botTurnResponse    = 7.0  // 1/s, heading convergence
	botTurnMaxAccel    = 26.0 // rad/s^2
	playerTurnResponse = 10.0 // 1/s, ~0.1s response; keep in sync with predicted.ts
	playerTurnMaxAccel = 42.0 // rad/s^2, full turn rate in ~0.1s
)

func turnTowardEased(current, target float64, vel *float64, maxRate, dt, response, maxAccel float64) float64 {
	diff := angleDelta(current, target)
	desired := clamp(diff*response, -maxRate, maxRate)
	maxDV := maxAccel * dt
	dv := clamp(desired-*vel, -maxDV, maxDV)
	*vel += dv
	return normalizeAngle(current + *vel*dt)
}

// turnTowardBot steers bots (softer than humans).
func turnTowardBot(current, target float64, vel *float64, maxRate, dt float64) float64 {
	return turnTowardEased(current, target, vel, maxRate, dt, botTurnResponse, botTurnMaxAccel)
}

// turnTowardPlayer gives human steering a ~0.1s response delay and angular
// inertia. Keep the constants in sync with client/src/game/predicted.ts.
func turnTowardPlayer(current, target float64, vel *float64, maxRate, dt float64) float64 {
	return turnTowardEased(current, target, vel, maxRate, dt, playerTurnResponse, playerTurnMaxAccel)
}

const (
	// maxSnakeMass caps snake size: length (HUD length = mass * 10, so 50,000)
	// and growth beyond which food/cake no longer increase mass. Radius and
	// segment count are additionally capped at maxBodyRadius and MaxSegments.
	// This cap applies to size only: food clipped past it is banked in
	// Snake.bankedMass and still adds to the score, so score is not capped at
	// 50,000.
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
	if mass <= 0 {
		return 0
	}
	points := mass * 10
	if points >= float64(math.MaxUint32) {
		return math.MaxUint32
	}
	return uint32(points)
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
	return smoothBodyLengthK(current, target, dt, 1-math.Exp(-dt*tailGrowRate), 1-math.Exp(-dt*tailShrinkRate))
}

// smoothBodyLengthK is smoothBodyLength with precomputed response factors.
func smoothBodyLengthK(current, target, dt, growK, shrinkK float64) float64 {
	if current <= 0 {
		return target
	}
	diff := target - current
	if diff > 0 {
		step := diff * growK
		if maxStep := tailGrowMaxSpeed * dt; step > maxStep {
			step = maxStep
		}
		if step > diff {
			step = diff
		}
		return current + step
	}
	if diff < 0 {
		step := -diff * shrinkK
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

// The server's interest radius follows the client camera (S3): the client
// shows a world width of min(1600, max(650, 0.9*screenWidth)) divided by a
// zoom factor that depends on mass and the zoom/anti-zoom bonuses
// (targetZoomForMass in client/src/game/game.ts), and eases toward it at
// cameraZoomRate. viewHalfDiag is the half-diagonal of the widest supported
// view at factor 1 (1600x1200, 4:3; 16:9 is 918); the client zooms in a
// little on even taller windows so it never shows more than that. The margin
// covers bodies just off-screen, camera follow lag and a boost burst.
const (
	viewHalfDiag   = 1000.0
	viewMargin     = 250.0
	cameraZoomRate = 3.0 // 1/s, the camera easing in game.ts (CAMERA_ZOOM_RATE)
	// minViewRadius is the smallest valid Config.ViewRadius (the cap).
	minViewRadius = 1200.0
)

// cameraFactorAnchors maps body length (mass*10) to the camera zoom factor;
// the first anchor is replaced by the configured start length.
var cameraFactorAnchors = [...][2]float64{{0, 1.5}, {5000, 1.0}, {10000, 0.9}, {50000, 0.5}}

// cameraFactor mirrors the client's targetZoomForMass factor for s now.
func (a *Arena) cameraFactor(s *Snake) float64 {
	anchors := cameraFactorAnchors
	anchors[0][0] = a.cfg.StartMass * 10
	size := math.Max(0, s.Mass*10)
	f := anchors[len(anchors)-1][1]
	if size <= anchors[0][0] {
		f = anchors[0][1]
	} else {
		for i := 1; i < len(anchors); i++ {
			if size <= anchors[i][0] {
				t := (size - anchors[i-1][0]) / math.Max(1, anchors[i][0]-anchors[i-1][0])
				f = anchors[i-1][1] + (anchors[i][1]-anchors[i-1][1])*t
				break
			}
		}
	}
	delta := 0.0
	if a.tick < s.AntiZoomUntil {
		delta += 0.5
	}
	if a.tick < s.ZoomUntil {
		delta -= 0.5
	}
	if delta != 0 {
		f = clamp(f+delta, 0.5, 1.5)
	}
	return f
}

// updateViewFactors eases each human snake's camera factor like the client
// camera does, so a view that is shrinking (zoom bonus ending, anti-zoom
// starting, mass lost) keeps the wider radius until the client's camera has
// actually zoomed in.
func (a *Arena) updateViewFactors(dt float64) {
	k := a.factors(dt).camera
	for id, p := range a.players {
		s := a.snakes[id]
		if s == nil || !p.Alive {
			continue
		}
		target := a.cameraFactor(s)
		if s.viewFactor <= 0 {
			s.viewFactor = target
		} else {
			s.viewFactor += (target - s.viewFactor) * k
		}
	}
}

// viewRadiusForSnake returns the viewer's interest radius: the camera's
// half-diagonal for the widest of its target and current (eased) zoom, plus
// the margin, capped at Config.ViewRadius.
func (a *Arena) viewRadiusForSnake(s *Snake) float64 {
	if s == nil {
		return a.cfg.ViewRadius
	}
	f := a.cameraFactor(s)
	if s.viewFactor > 0 && s.viewFactor < f {
		f = s.viewFactor
	}
	r := viewHalfDiag/f + viewMargin
	if s.ReversePending {
		// The client camera travels along the body to the old tail during
		// the reverse animation: every camera position is within
		// ReverseReach of the head, so this circle covers all of them.
		r += s.ReverseReach
	}
	return math.Min(a.cfg.ViewRadius, r)
}

// tickFactors caches exponential response factors that depend only on dt.
// Every tick uses the same dt, so math.Exp runs once per tick value instead of
// once per snake/orb/bot; the factors are bit-identical to inline calls.
type tickFactors struct {
	dt         float64
	botSteer   float64 // 1 - exp(-dt/botSteerTau)
	speed      float64 // 1 - exp(-dt*speedResponseRate)
	tailGrow   float64 // 1 - exp(-dt*tailGrowRate)
	tailShrink float64 // 1 - exp(-dt*tailShrinkRate)
	orbTurn    float64 // 1 - exp(-dt*orbTurnResponseRate)
	orbSpeed   float64 // 1 - exp(-dt*orbSpeedResponseRate)
	camera     float64 // 1 - exp(-dt*cameraZoomRate)
}

func (a *Arena) factors(dt float64) *tickFactors {
	f := &a.tickFactors
	if f.dt != dt || f.dt == 0 {
		*f = tickFactors{
			dt:         dt,
			botSteer:   1 - math.Exp(-dt/botSteerTau),
			speed:      1 - math.Exp(-dt*speedResponseRate),
			tailGrow:   1 - math.Exp(-dt*tailGrowRate),
			tailShrink: 1 - math.Exp(-dt*tailShrinkRate),
			orbTurn:    1 - math.Exp(-dt*orbTurnResponseRate),
			orbSpeed:   1 - math.Exp(-dt*orbSpeedResponseRate),
			camera:     1 - math.Exp(-dt*cameraZoomRate),
		}
	}
	return f
}
