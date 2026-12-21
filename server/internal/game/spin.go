package game

import "math"

// Anti-spin detection: a short ring buffer of head samples per live snake.
// A snake that keeps looping in one direction for more than 5 seconds gets a
// mouth relocated to its position (see ensureSpinnerMouths).
const (
	spinWindowSeconds  = 4.0
	spinSampleHz       = 15
	spinTriggerSeconds = 5.0
	// Scale-independent loop gates: reuse depends on where the grid cell
	// boundaries fall, so wide circles can show reuse ~1 despite looping.
	spinMinTurns       = 0.75
	spinMinConsistency = 0.8
	spinMaxDrift       = 0.4
	spinMaxSamples     = 80
)

type spinSample struct {
	pos   Vec2
	angle float64
}

type spinMetrics struct {
	turns       float64
	consistency float64
	reuse       float64
	drift       float64
}

type spinCell struct {
	x, y int
}

func wrapAngleDiff(d float64) float64 {
	for d > math.Pi {
		d -= 2 * math.Pi
	}
	for d < -math.Pi {
		d += 2 * math.Pi
	}
	return d
}

func (a *Arena) spinSampleStride() int {
	stride := a.cfg.TickRate / spinSampleHz
	if stride < 1 {
		stride = 1
	}
	return stride
}

func (a *Arena) spinSampleCap() int {
	stride := a.spinSampleStride()
	ticks := int(math.Ceil(spinWindowSeconds * float64(a.cfg.TickRate)))
	capacity := (ticks + stride - 1) / stride
	if capacity < 2 {
		capacity = 2
	}
	if capacity > spinMaxSamples {
		capacity = spinMaxSamples
	}
	return capacity
}

func (a *Arena) spinWindowTicks() uint64 {
	return uint64(math.Round(spinWindowSeconds * float64(a.cfg.TickRate)))
}

func (a *Arena) spinTriggerTicks() uint64 {
	return uint64(math.Round(spinTriggerSeconds * float64(a.cfg.TickRate)))
}

// spinMetricsFor computes the window metrics on samples ordered oldest->newest.
func spinMetricsFor(samples []spinSample, radius float64) spinMetrics {
	if len(samples) < 2 {
		return spinMetrics{}
	}
	var path, turnSum, absTurn float64
	for i := 1; i < len(samples); i++ {
		dx := samples[i].pos.X - samples[i-1].pos.X
		dy := samples[i].pos.Y - samples[i-1].pos.Y
		path += math.Hypot(dx, dy)
		da := wrapAngleDiff(samples[i].angle - samples[i-1].angle)
		turnSum += da
		absTurn += math.Abs(da)
	}
	if path <= 0 || absTurn <= 0 {
		return spinMetrics{drift: 1}
	}
	drift := math.Hypot(
		samples[len(samples)-1].pos.X-samples[0].pos.X,
		samples[len(samples)-1].pos.Y-samples[0].pos.Y,
	) / path

	cell := math.Max(2.5*radius, 60)
	var cells [spinMaxSamples]spinCell
	unique := 0
	for _, sm := range samples {
		c := spinCell{
			x: int(math.Floor(sm.pos.X / cell)),
			y: int(math.Floor(sm.pos.Y / cell)),
		}
		found := false
		for i := 0; i < unique; i++ {
			if cells[i] == c {
				found = true
				break
			}
		}
		if !found {
			cells[unique] = c
			unique++
		}
	}
	reuse := 0.0
	if unique > 0 {
		reuse = path / (float64(unique) * cell)
	}
	return spinMetrics{
		turns:       math.Abs(turnSum) / (2 * math.Pi),
		consistency: math.Abs(turnSum) / absTurn,
		reuse:       reuse,
		drift:       drift,
	}
}

func (m spinMetrics) spinning() bool {
	return m.turns >= spinMinTurns &&
		m.consistency >= spinMinConsistency &&
		m.drift <= spinMaxDrift
}

// updateSpinTracking appends head samples at ~15 Hz and maintains spinSince
// for each live snake. Continuous spinning is counted from the start of the
// window (backdated) so the 5-second trigger matches the actual spin time.
func (a *Arena) updateSpinTracking() {
	stride := uint64(a.spinSampleStride())
	if a.tick%stride != 0 {
		return
	}
	capacity := a.spinSampleCap()
	windowTicks := a.spinWindowTicks()
	for _, s := range a.order {
		if s == nil || s.removed || a.snakes[s.ID] != s {
			continue
		}
		if len(s.spinSamples) != capacity {
			s.spinSamples = make([]spinSample, capacity)
			s.spinHead, s.spinLen = 0, 0
		}
		s.spinSamples[s.spinHead] = spinSample{pos: s.Head, angle: s.Angle}
		s.spinHead = (s.spinHead + 1) % capacity
		if s.spinLen < capacity {
			s.spinLen++
		}
		if s.spinLen < capacity {
			s.spinActive = false
			s.spinSince = 0
			continue
		}
		var ring [spinMaxSamples]spinSample
		for i := 0; i < capacity; i++ {
			ring[i] = s.spinSamples[(s.spinHead+i)%capacity]
		}
		metrics := spinMetricsFor(ring[:capacity], a.radiusOf(s))
		if !metrics.spinning() {
			s.spinActive = false
			s.spinSince = 0
			continue
		}
		if s.spinActive {
			continue
		}
		s.spinActive = true
		start := uint64(0)
		if a.tick > windowTicks {
			start = a.tick - windowTicks
		}
		if start < s.SpawnTick {
			start = s.SpawnTick
		}
		s.spinSince = start
	}
}
