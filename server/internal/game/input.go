package game

import (
	"math"
	"sync/atomic"
)

// InputSlot holds the latest steering input of one connection. The transport
// goroutine overwrites it on every input message and the arena reads it once
// per tick. Steering therefore never queues behind other events and can never
// be dropped because an event queue is full: only the newest value matters.
type InputSlot struct{ v atomic.Uint64 }

// Store records input seq with a quantized angle (0..65535 = 0..2π).
func (s *InputSlot) Store(seq uint32, angleQ uint16, boost bool) {
	b := uint64(0)
	if boost {
		b = 1
	}
	s.v.Store(uint64(seq)<<32 | uint64(angleQ)<<16 | b)
}

// Load returns the latest input. seq 0 means nothing was received yet.
func (s *InputSlot) Load() (seq uint32, angle float64, boost bool) {
	v := s.v.Load()
	return uint32(v >> 32), float64(uint16(v>>16)) / 65536 * 2 * math.Pi, v&1 != 0
}

// QuantizeInputAngle maps radians to the input wire format.
func QuantizeInputAngle(a float64) uint16 {
	a = normalizeAngle(a)
	return uint16(uint32(math.Round(a/(2*math.Pi)*65536)) & 0xffff)
}

// steerAngle turns a player's raw input angle into the snake's steering
// target. While the inversion debuff is active left and right are swapped by
// mirroring across the vertical axis (pi - angle), authoritatively on the
// server (S5); the client only mirrors its own prediction the same way.
// The mirror is its own inverse, so it also maps a heading back to input.
//
// When the debuff starts or ends the stored input is mirrored once
// (reanchorInput), so the steering target does not jump: the snake keeps its
// course until the next input. The client re-anchors its pointer the same
// way when it learns of the change.
func (a *Arena) steerAngle(s *Snake, input float64) float64 {
	if s != nil && a.tick < s.InvertUntil {
		return normalizeAngle(math.Pi - input)
	}
	return input
}

// reanchorInput mirrors a player's stored input angle at an inversion
// boundary (see steerAngle). Bots steer directly and are not affected.
func (a *Arena) reanchorInput(s *Snake) {
	if p := a.players[s.ID]; p != nil {
		p.InputAngle = normalizeAngle(math.Pi - p.InputAngle)
	}
}

// expireControlInversion ends every inversion whose deadline is this tick and
// re-anchors the stored input to keep the course. It runs before applyInputs,
// so a post-inversion input that arrives for the expiry tick overwrites the
// re-anchored value instead of being mirrored a second time.
func (a *Arena) expireControlInversion() {
	for _, s := range a.order {
		if s == nil || s.removed || s.InvertUntil == 0 || a.tick < s.InvertUntil {
			continue
		}
		s.InvertUntil = 0
		a.reanchorInput(s)
	}
}
