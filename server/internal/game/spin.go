package game

import "math"

// Anti-spin detection: a short ring buffer of head samples per live snake.
// A snake that keeps looping in one direction for more than 5 seconds gets a
// mouth relocated to its position (see ensureSpinnerMouths).
const (
	spinWindowSeconds  = 4.0
	spinSampleHz       = 15
	spinTriggerSeconds = 5.0
	// Scale-independent loop gates (see isSpinning).
	spinMinTurns       = 0.75
	spinMinConsistency = 0.8
	spinMaxDrift       = 0.4
	spinMaxSamples     = 80
)

type spinSample struct {
	pos   Vec2
	angle float64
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

// isSpinning reports whether samples (ordered oldest->newest) form a loop:
// enough turning, mostly in one direction, ending near where it began. The
// turn gates come first: nearly every snake fails them, and the path length
// is only needed for the last one.
func isSpinning(samples []spinSample) bool {
	n := len(samples)
	if n < 2 {
		return false
	}
	var turnSum, absTurn float64
	for i := 1; i < n; i++ {
		da := wrapAngleDiff(samples[i].angle - samples[i-1].angle)
		turnSum += da
		absTurn += math.Abs(da)
	}
	turn := math.Abs(turnSum)
	if turn < spinMinTurns*2*math.Pi || turn < spinMinConsistency*absTurn {
		return false
	}
	var path float64
	for i := 1; i < n; i++ {
		path += samples[i].pos.Sub(samples[i-1].pos).Len()
	}
	return path > 0 && samples[n-1].pos.Sub(samples[0].pos).Len() <= spinMaxDrift*path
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
		older := copy(ring[:], s.spinSamples[s.spinHead:])
		copy(ring[older:], s.spinSamples[:s.spinHead])
		if !isSpinning(ring[:capacity]) {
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
