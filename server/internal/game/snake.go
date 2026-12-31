package game

import "math"

// Speed inertia: current speed eases toward the target (boost/base, halved by
// RMB slow) with this exponential rate instead of snapping on a tap. Keep in
// sync with SPEED_RESPONSE_RATE in client/src/game/predicted.ts.
const speedResponseRate = 6.0

type Snake struct {
	ID          uint32
	Name        string
	Skin        uint8
	IsBot       bool
	Head        Vec2
	Angle       float64
	TargetAngle float64
	Mass        float64
	// bankedMass is food mass clipped by the maxSnakeMass size cap. It does
	// not affect size, radius or physics, but still counts toward Score(), so
	// the score keeps growing past maxSnakeLength.
	bankedMass float64
	Boost      bool
	Boosting   bool
	Speed      float64
	// SpeedBonusKind/SpeedBonusUntil hold the timed orb speed modifier
	// (0 = none, 1 = +20% base speed, 2 = -20% base speed).
	SpeedBonusKind  uint8
	SpeedBonusUntil uint64
	// InvisUntil is the tick until which the snake renders 98% transparent.
	InvisUntil uint64
	// ZoomUntil is the tick until which the snake has the +50% zoom bonus.
	ZoomUntil uint64
	// AntiZoomUntil is the tick until which the snake has the anti-zoom
	// (narrow visibility, camera zoom in) bonus.
	AntiZoomUntil uint64
	// InvertUntil is the tick until which human left/right controls are swapped.
	InvertUntil uint64
	// MagnetUntil is the tick until which the snake eats food within
	// orbMagnetRadius around its head.
	MagnetUntil uint64
	Segments    []Vec2
	// BodyLen is the smoothed total spine length along Trail. It eases toward
	// bodyLengthForMass(Mass) so sudden mass gains grow the tail gradually.
	BodyLen float64
	// TurnVel is the smoothed angular velocity (rad/s): both humans and bots
	// ease heading changes through an angular-acceleration limit instead of
	// snapping between left/right turns.
	TurnVel float64

	// Trail is the head's travelled path, oldest -> newest (head). Body
	// segments are sampled along it, so the tail never sticks or snaps.
	Trail    []Vec2
	TrailLen float64
	// trailBuf is Trail's backing array. Trimming advances Trail inside it and
	// appends compact in place, so long-lived snakes do not reallocate and copy
	// their whole trail every few seconds.
	trailBuf []Vec2
	// trailSeq numbers trail points: Trail[len-1] is point trailSeq. Snapshot
	// body sync sends viewers only the points appended since their last frame.
	trailSeq uint64
	// bodyEpoch changes whenever Trail is replaced rather than extended (new
	// snake, reverse orb); viewers then need a full body seed.
	bodyEpoch uint32
	// segArc[i] is the arc length along Trail from the head to Segments[i].
	segArc []float64

	SpawnTick    uint64
	ProtectUntil uint64
	// Reverse orb: one-second animation before the head/tail swap completes.
	ReverseFromAngle float64
	ReverseAngle     float64
	ReverseStopUntil uint64
	ReversePending   bool
	// ReverseReach is the farthest body point from the head when the
	// reverse started: the client camera travels along the body, so the
	// view radius grows by this much instead of jumping to the maximum.
	ReverseReach float64
	// BoostAccum is a fractional crumb-spawn counter while Boosting.
	BoostAccum float64

	// BestRank is the best leaderboard position (1..10) reached while this
	// snake was alive. 0 means it never entered the top 10.
	BestRank uint8

	// RMB slow ability: movement speed is halved through tick StopUntil,
	// and the ability can be used again starting at tick StopReadyAt.
	StopUntil   uint64
	StopReadyAt uint64

	// Anti-spin detector state (see spin.go).
	spinSamples []spinSample
	spinHead    int
	spinLen     int
	spinActive  bool
	spinSince   uint64
	spinMouthAt uint64

	// Temporary emote shown above the head while EmoteUntil > arena.tick.
	Emote      uint8
	EmoteUntil uint64
	// Current 1-based place among all alive snakes (humans + bots).
	Rank uint16

	// netID is the owner's 16-bit wire ID (see netid.go).
	netID uint16
	// viewFactor is the eased camera zoom factor of a human snake (see
	// updateViewFactors); 0 until first computed.
	viewFactor float64

	// slot is the snake's index in Arena.order for the current tick; removed
	// marks snakes deleted mid-tick so stale order/grid entries are skipped.
	slot    int32
	removed bool
	// ident changes whenever the public identity (name/skin) of this ID may
	// have changed, telling snapshot encoders to resend it.
	ident uint32
	// bbMin/bbMax bound the body spine; refreshed whenever it is indexed.
	bbMin, bbMax Vec2
	// lod caches the simplified body outline per detail level for one tick.
	lod [lodLevels]bodyLOD
}

func (a *Arena) snakeSlowed(s *Snake) bool {
	return s != nil && s.StopUntil > 0 && a.tick <= s.StopUntil
}

// Boost drain starts at 5% of current mass per second at mass 20, falls
// linearly to 2% at mass 100, then falls linearly to 0.5% at mass 2000 and
// stays there. The absolute loss is capped at 20 mass per second.
const (
	boostDrainMidMass       = 100.0
	boostDrainHighMass      = 2000.0
	boostDrainMidRate       = 0.02
	boostDrainMinRate       = 0.005
	boostDrainMaxMassPerSec = 20.0
)

func (a *Arena) boostDrainRate(s *Snake) float64 {
	if s == nil || a.cfg.BoostDrain <= 0 {
		return 0
	}
	maxRate := a.cfg.BoostDrain
	if s.Mass <= a.cfg.MinBoostMass {
		return maxRate
	}
	if s.Mass <= boostDrainMidMass {
		span := boostDrainMidMass - a.cfg.MinBoostMass
		if span <= 0 {
			return boostDrainMidRate
		}
		t := (s.Mass - a.cfg.MinBoostMass) / span
		return maxRate + (boostDrainMidRate-maxRate)*t
	}
	if s.Mass >= boostDrainHighMass {
		return boostDrainMinRate
	}
	t := (s.Mass - boostDrainMidMass) / (boostDrainHighMass - boostDrainMidMass)
	return boostDrainMidRate + (boostDrainMinRate-boostDrainMidRate)*t
}

func (a *Arena) boostDrainPerSecond(s *Snake) float64 {
	if s == nil {
		return 0
	}
	drain := s.Mass * a.boostDrainRate(s)
	if drain > boostDrainMaxMassPerSec {
		drain = boostDrainMaxMassPerSec
	}
	return drain
}

func (s *Snake) Radius(cfg Config) float64 {
	return radiusForMass(cfg, s.Mass)
}

func (s *Snake) Score() uint32 {
	return scoreForMass(s.Mass + s.bankedMass)
}

// move advances the snake by dt seconds. Body points are sampled along the
// head's travelled path at a fixed spacing: this avoids the classic "tail
// stuck then snapped" artifact of a segment-follows-segment chain.
func (a *Arena) moveSnake(s *Snake, dt float64) {
	if s.Mass > maxSnakeMass {
		s.Mass = maxSnakeMass
	}
	if s.ReversePending {
		if a.tick < s.ReverseStopUntil {
			// Hold the old pose while clients animate the head moving along
			// the body towards the tail.
			s.Angle = s.ReverseFromAngle
			s.TargetAngle = s.ReverseFromAngle
			s.TurnVel = 0
			s.Speed = 0
			s.Boosting = false
			return
		}
		a.finishReverse(s)
	}
	if s.IsBot {
		s.Angle = turnTowardBot(s.Angle, s.TargetAngle, &s.TurnVel, a.cfg.TurnRate, dt)
	} else {
		s.Angle = turnTowardPlayer(s.Angle, s.TargetAngle, &s.TurnVel, a.cfg.TurnRate, dt)
	}

	s.Boosting = s.Boost && s.Mass > a.cfg.MinBoostMass
	targetSpeed := a.cfg.BaseSpeed
	if s.Boosting {
		targetSpeed = a.cfg.BoostSpeed
		// Boost drains 5% of current mass per second at mass 20, falls
		// linearly to 2% at mass 100, then linearly to 0.5% at mass 2000,
		// and is capped at 20 mass per second.
		drain := a.boostDrainPerSecond(s) * dt
		if s.Mass-drain < a.cfg.MinBoostMass {
			drain = s.Mass - a.cfg.MinBoostMass
		}
		if drain > 0 {
			s.Mass -= drain
		}
	}
	if factor := a.snakeSpeedFactor(s); factor != 1 {
		targetSpeed += (factor - 1) * a.cfg.BaseSpeed
	}
	// RMB slow: all movement (base or boost) is half speed for 1 second.
	// Boost stays active and keeps draining mass if the player holds LMB.
	if a.snakeSlowed(s) {
		targetSpeed *= 0.5
	}
	if s.Speed <= 0 {
		s.Speed = a.cfg.BaseSpeed
	}
	f := a.factors(dt)
	s.Speed += (targetSpeed - s.Speed) * f.speed
	speed := s.Speed

	oldHead := s.Head
	s.Head.X += math.Cos(s.Angle) * speed * dt
	s.Head.Y += math.Sin(s.Angle) * speed * dt

	if len(s.Trail) == 0 {
		s.appendTrail(oldHead)
	}
	if d := oldHead.Sub(s.Head).Len(); d > 1e-9 {
		s.TrailLen += d
	}
	s.appendTrail(s.Head)

	targetLen := a.bodyLengthForMass(s.Mass)
	if s.BodyLen <= 0 {
		s.BodyLen = targetLen
	} else {
		s.BodyLen = smoothBodyLengthK(s.BodyLen, targetLen, dt, f.tailGrow, f.tailShrink)
	}

	// Keep the spine anchored at fixed arc-length steps from the head while the
	// smoothed body length changes, so mass drain/gain does not slide the whole
	// sampled polygon along the trail. A final tail point covers the remainder.
	spacing := a.spacingForMass(s.Mass)
	maxInterior := a.cfg.MaxSegments - 2
	if maxInterior < 1 {
		maxInterior = 1
	}
	kInterior := int(math.Floor(s.BodyLen / spacing))
	if kInterior < 1 {
		kInterior = 1
	}
	if kInterior > maxInterior {
		kInterior = maxInterior
	}
	tailGap := s.BodyLen - float64(kInterior)*spacing
	hasTail := tailGap > 1e-6
	count := kInterior + 1
	if hasTail {
		count++
	}
	if count < 2 {
		count = 2
	}
	if len(s.Segments) == 0 {
		s.Segments = []Vec2{s.Head}
	}
	if count > len(s.Segments) {
		last := s.Segments[len(s.Segments)-1]
		for len(s.Segments) < count {
			s.Segments = append(s.Segments, last)
		}
	} else if count < len(s.Segments) {
		s.Segments = s.Segments[:count]
	}
	tailIndex := -1
	if hasTail {
		tailIndex = len(s.Segments) - 1
	}
	s.sampleBody(spacing, tailIndex, s.BodyLen)

	// Keep enough history for the current body plus a small margin.
	maxKeep := math.Max(s.BodyLen, targetLen)*1.25 + 100
	s.trimTrail(maxKeep)
}

// appendTrail adds the newest head position. When the slice is full and its
// backing array has room left at the front (trimTrail advanced past it), the
// live points are moved back to the start instead of growing a new array.
func (s *Snake) appendTrail(p Vec2) {
	if len(s.Trail) == cap(s.Trail) {
		if s.trailOwned() && len(s.Trail) <= cap(s.trailBuf)*3/4 {
			n := copy(s.trailBuf, s.Trail)
			s.Trail = s.trailBuf[:n]
		} else {
			grown := make([]Vec2, len(s.Trail), max(16, len(s.Trail)*2))
			copy(grown, s.Trail)
			s.Trail = grown
			s.trailBuf = grown[:cap(grown)]
		}
	}
	s.Trail = append(s.Trail, p)
	s.trailSeq++
}

// trailOwned reports whether Trail is a window into trailBuf (false after
// something replaced Trail with a fresh slice).
func (s *Snake) trailOwned() bool {
	if len(s.Trail) == 0 || len(s.trailBuf) == 0 {
		return false
	}
	off := cap(s.trailBuf) - cap(s.Trail)
	return off >= 0 && off < len(s.trailBuf) && &s.trailBuf[off] == &s.Trail[0]
}

// setTrail replaces the whole trail (new snake, reverse orb).
func (s *Snake) setTrail(t []Vec2) {
	s.Trail = t
	s.trailBuf = t[:cap(t)]
}

func (s *Snake) sampleBody(spacing float64, tailIndex int, bodyLen float64) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	if cap(s.segArc) < n {
		s.segArc = make([]float64, n, max(n, 32))
	}
	s.segArc = s.segArc[:n]
	s.Segments[0] = s.Head
	s.segArc[0] = 0
	if n == 1 {
		return
	}
	if len(s.Trail) == 0 {
		for i := 1; i < n; i++ {
			s.Segments[i] = s.Head
			s.segArc[i] = 0
		}
		return
	}

	j := len(s.Trail) - 1
	acc := 0.0
	for i := 1; i < n; i++ {
		target := float64(i) * spacing
		if i == tailIndex {
			target = bodyLen
		}
		placed := false
		for j > 0 {
			a := s.Trail[j]
			b := s.Trail[j-1]
			d := a.Sub(b).Len()
			if d < 1e-9 {
				j--
				continue
			}
			if acc+d >= target {
				t := (target - acc) / d
				s.Segments[i] = Vec2{
					X: a.X + (b.X-a.X)*t,
					Y: a.Y + (b.Y-a.Y)*t,
				}
				s.segArc[i] = target
				placed = true
				break
			}
			acc += d
			j--
		}
		if !placed {
			// Not enough trail history after a burst of growth: pin the
			// remaining tail at the oldest known trail point. Never
			// extrapolate a straight tail backwards; it just stays put until
			// the snake has actually travelled enough path.
			tail := s.Trail[0]
			for k := i; k < n; k++ {
				s.Segments[k] = tail
				s.segArc[k] = acc
			}
			return
		}
	}
}

func (s *Snake) trimTrail(maxLen float64) {
	drop := 0
	for s.TrailLen > maxLen && len(s.Trail)-drop > 2 {
		s.TrailLen -= s.Trail[drop].Sub(s.Trail[drop+1]).Len()
		drop++
	}
	if drop > 0 {
		s.Trail = s.Trail[drop:]
	}
	if s.TrailLen < 0 {
		s.TrailLen = 0
	}
}

func (a *Arena) newSnake(id uint32, name string, skin uint8, isBot bool, pos Vec2, angle float64, mass float64) *Snake {
	if mass < a.cfg.StartMass {
		mass = a.cfg.StartMass
	}
	if mass > maxSnakeMass {
		mass = maxSnakeMass
	}
	segments := a.segmentCountForMass(mass)
	spacing := a.spacingForMass(mass)
	bodyLen := a.bodyLengthForMass(mass)
	s := &Snake{
		ID:           id,
		Name:         name,
		Skin:         skin,
		IsBot:        isBot,
		Head:         pos,
		Angle:        normalizeAngle(angle),
		TargetAngle:  normalizeAngle(angle),
		Mass:         mass,
		Speed:        a.cfg.BaseSpeed,
		SpawnTick:    a.tick,
		ProtectUntil: a.tick + uint64(a.cfg.TickRate*3), // 3 seconds of ghost spawn protection
		slot:         -1,
		ident:        a.nextIdent(),
		BodyLen:      bodyLen,
	}
	s.Segments = make([]Vec2, segments)
	dirX := math.Cos(s.Angle)
	dirY := math.Sin(s.Angle)
	for i := 0; i < segments; i++ {
		s.Segments[i] = Vec2{X: pos.X - dirX*spacing*float64(i), Y: pos.Y - dirY*spacing*float64(i)}
	}

	bodyLen = spacing * float64(segments-1)
	step := math.Max(2, spacing*0.5)
	s.setTrail(make([]Vec2, 0, 2*(int(bodyLen/step)+2)))
	for d := bodyLen; d > 0; d -= step {
		s.appendTrail(Vec2{X: pos.X - dirX*d, Y: pos.Y - dirY*d})
	}
	s.appendTrail(pos)
	s.TrailLen = bodyLen
	s.bodyEpoch = a.nextBodyEpoch()
	return s
}
