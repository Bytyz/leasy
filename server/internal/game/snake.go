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
	Boost       bool
	Boosting    bool
	Speed       float64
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

	SpawnTick    uint64
	ProtectUntil uint64
	// Reverse orb: one-second animation before the head/tail swap completes.
	ReverseFromAngle float64
	ReverseAngle     float64
	ReverseStopUntil uint64
	ReversePending   bool
	// BoostAccum is a fractional crumb-spawn counter while Boosting.
	BoostAccum float64

	// BestRank is the best leaderboard position (1..10) reached while this
	// snake was alive. 0 means it never entered the top 10.
	BestRank uint8

	// RMB slow ability: movement speed is halved through tick StopUntil,
	// and the ability can be used again starting at tick StopReadyAt.
	StopUntil   uint64
	StopReadyAt uint64

	// Temporary emote shown above the head while EmoteUntil > arena.tick.
	Emote      uint8
	EmoteUntil uint64
	// Current 1-based place among all alive snakes (humans + bots).
	Rank uint16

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

// Boost drain grows by 0.5 percentage points for every 1000 length units
// (mass * 10) from length 1000 to 9000: up to 1000 -> 1%, 2000 -> 1.5%,
// 3000 -> 2%, 4000 -> 2.5%, ..., 9000+ -> 5% (the BoostDrain cap).
// The absolute loss is also capped at boostDrainMaxMassPerSec regardless of
// mass.
const (
	boostDrainLengthStep    = 1000
	boostDrainRateStep      = 0.005
	boostDrainMinRate       = 0.01
	boostDrainMaxMassPerSec = 100.0
)

func (a *Arena) boostDrainRate(s *Snake) float64 {
	if s == nil || a.cfg.BoostDrain <= 0 {
		return 0
	}
	tier := uint64(s.Score()) / boostDrainLengthStep
	rate := boostDrainMinRate
	if tier > 1 {
		rate += float64(tier-1) * boostDrainRateStep
	}
	if rate > a.cfg.BoostDrain {
		rate = a.cfg.BoostDrain
	}
	return rate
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
	return scoreForMass(s.Mass)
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
		// Boost drain grows as the snake grows: 1% up to length 1000,
		// +0.5% for every 1000 length up to 5% at 9000+, with an absolute
		// cap of 100 mass per second.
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
	s.Speed += (targetSpeed - s.Speed) * (1 - math.Exp(-dt*speedResponseRate))
	speed := s.Speed

	oldHead := s.Head
	s.Head.X += math.Cos(s.Angle) * speed * dt
	s.Head.Y += math.Sin(s.Angle) * speed * dt

	if len(s.Trail) == 0 {
		s.Trail = append(s.Trail, oldHead)
	}
	if d := oldHead.Sub(s.Head).Len(); d > 1e-9 {
		s.TrailLen += d
	}
	s.Trail = append(s.Trail, s.Head)

	targetLen := a.bodyLengthForMass(s.Mass)
	if s.BodyLen <= 0 {
		s.BodyLen = targetLen
	} else {
		s.BodyLen = smoothBodyLength(s.BodyLen, targetLen, dt)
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

func (s *Snake) sampleBody(spacing float64, tailIndex int, bodyLen float64) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	s.Segments[0] = s.Head
	if n == 1 {
		return
	}
	if len(s.Trail) == 0 {
		for i := 1; i < n; i++ {
			s.Segments[i] = s.Head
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
			}
			return
		}
	}
}

func (s *Snake) trimTrail(maxLen float64) {
	for s.TrailLen > maxLen && len(s.Trail) > 2 {
		s.TrailLen -= s.Trail[0].Sub(s.Trail[1]).Len()
		s.Trail = s.Trail[1:]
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
	s.Trail = make([]Vec2, 0, int(bodyLen/step)+2)
	for d := bodyLen; d > 0; d -= step {
		s.Trail = append(s.Trail, Vec2{X: pos.X - dirX*d, Y: pos.Y - dirY*d})
	}
	s.Trail = append(s.Trail, pos)
	s.TrailLen = bodyLen
	return s
}
