package game

import "math"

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
	Segments    []Vec2

	// Trail is the head's travelled path, oldest -> newest (head). Body
	// segments are sampled along it, so the tail never sticks or snaps.
	Trail    []Vec2
	TrailLen float64

	SpawnTick    uint64
	ProtectUntil uint64
	BoostAccum   float64

	// BestRank is the best leaderboard position (1..10) reached while this
	// snake was alive. 0 means it never entered the top 10.
	BestRank uint8

	// RMB stop ability: movement is frozen through tick StopUntil, and the
	// ability can be used again starting at tick StopReadyAt.
	StopUntil   uint64
	StopReadyAt uint64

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

func (a *Arena) snakeStopped(s *Snake) bool {
	return s != nil && s.StopUntil > 0 && a.tick <= s.StopUntil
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
	if a.snakeStopped(s) {
		// Frozen in place: no movement, boost or mass drain, but the player
		// may still aim the head while waiting.
		s.Angle = turnToward(s.Angle, s.TargetAngle, a.cfg.TurnRate*dt)
		s.Boosting = false
		return
	}
	s.Angle = turnToward(s.Angle, s.TargetAngle, a.cfg.TurnRate*dt)

	s.Boosting = s.Boost && s.Mass > a.cfg.MinBoostMass
	speed := a.cfg.BaseSpeed
	if s.Boosting {
		speed = a.cfg.BoostSpeed
		drain := a.cfg.BoostDrain * dt
		if s.Mass-drain < a.cfg.MinBoostMass {
			drain = s.Mass - a.cfg.MinBoostMass
		}
		if drain > 0 {
			s.Mass -= drain
			s.BoostAccum += drain
		}
	}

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

	target := a.segmentCountForMass(s.Mass)
	if len(s.Segments) == 0 {
		s.Segments = []Vec2{s.Head}
	}
	if target > len(s.Segments) {
		last := s.Segments[len(s.Segments)-1]
		for len(s.Segments) < target {
			s.Segments = append(s.Segments, last)
		}
	} else if target < len(s.Segments) {
		s.Segments = s.Segments[:target]
	}

	spacing := a.spacingForMass(s.Mass)
	s.sampleBody(spacing)

	// Keep enough history for the current body plus a small margin.
	maxKeep := spacing*float64(len(s.Segments)-1)*1.25 + 100
	s.trimTrail(maxKeep)
}

func (s *Snake) sampleBody(spacing float64) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	s.Segments[0] = s.Head
	if n == 1 || len(s.Trail) == 0 {
		return
	}

	j := len(s.Trail) - 1
	acc := 0.0
	target := spacing
	for i := 1; i < n; i++ {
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
				target += spacing
				placed = true
				break
			}
			acc += d
			j--
		}
		if !placed {
			// Not enough history (very fast growth). Continue straight behind
			// the tail until the path catches up on following ticks.
			dirX := -math.Cos(s.Angle)
			dirY := -math.Sin(s.Angle)
			if i >= 2 {
				dx := s.Segments[i-1].X - s.Segments[i-2].X
				dy := s.Segments[i-1].Y - s.Segments[i-2].Y
				if d := math.Hypot(dx, dy); d > 1e-9 {
					dirX = dx / d
					dirY = dy / d
				}
			}
			prev := s.Segments[i-1]
			for k := i; k < n; k++ {
				prev = Vec2{X: prev.X + dirX*spacing, Y: prev.Y + dirY*spacing}
				s.Segments[k] = prev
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
	s := &Snake{
		ID:           id,
		Name:         name,
		Skin:         skin,
		IsBot:        isBot,
		Head:         pos,
		Angle:        normalizeAngle(angle),
		TargetAngle:  normalizeAngle(angle),
		Mass:         mass,
		SpawnTick:    a.tick,
		ProtectUntil: a.tick + uint64(a.cfg.TickRate*3), // 3 seconds of ghost spawn protection
		slot:         -1,
		ident:        a.nextIdent(),
	}
	segments := a.segmentCountForMass(mass)
	spacing := a.spacingForMass(mass)
	s.Segments = make([]Vec2, segments)
	dirX := math.Cos(s.Angle)
	dirY := math.Sin(s.Angle)
	for i := 0; i < segments; i++ {
		s.Segments[i] = Vec2{X: pos.X - dirX*spacing*float64(i), Y: pos.Y - dirY*spacing*float64(i)}
	}

	bodyLen := spacing * float64(segments-1)
	step := math.Max(2, spacing*0.5)
	s.Trail = make([]Vec2, 0, int(bodyLen/step)+2)
	for d := bodyLen; d > 0; d -= step {
		s.Trail = append(s.Trail, Vec2{X: pos.X - dirX*d, Y: pos.Y - dirY*d})
	}
	s.Trail = append(s.Trail, pos)
	s.TrailLen = bodyLen
	return s
}
