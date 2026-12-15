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
