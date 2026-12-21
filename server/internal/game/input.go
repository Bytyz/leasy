package game

import (
	"math"
	"sync"
)

// Input scheduling (protocol v22). Each input message carries the server
// tick it is meant for: the client predicts its own snake ahead of the
// server and tags every input with the tick at which its prediction applied
// it. The transport goroutine queues inputs here and the arena takes, once
// per tick, the newest input that is due, so server and client step the
// snake with the same input on the same tick and the client's replay of its
// unacknowledged ticks lands exactly on the server's state.
const (
	inputQueueSize = 32
	// maxInputLead bounds how far ahead of the current tick an input may be
	// scheduled: one tagged further ahead is applied at once. A client can
	// therefore only delay its own steering a little, never hold it back.
	maxInputLead = 45 // 1.5 s at 30 Hz
)

type inputEntry struct {
	tag    uint32
	angleQ uint16
	boost  bool
}

// InputSlot is one connection's queue of scheduled steering inputs. Tags
// only grow: a reordered or stale input is dropped, and an input with the
// newest tag replaces the queued one (a heartbeat repeats the last input).
// An input tagged at or before the current tick (late, or from a client that
// does not know the tick yet) is applied on the next tick.
type InputSlot struct {
	mu   sync.Mutex
	q    [inputQueueSize]inputEntry
	head int
	n    int
	last uint32
}

// Store queues an input for tick tag with a quantized angle (0..65535 =
// 0..2π). Tag 0 is ignored. When the queue is full the oldest input is
// dropped: a newer one supersedes it anyway.
func (s *InputSlot) Store(tag uint32, angleQ uint16, boost bool) {
	if tag == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tag < s.last {
		return
	}
	e := inputEntry{tag: tag, angleQ: angleQ, boost: boost}
	if s.n > 0 && tag == s.last {
		s.q[(s.head+s.n-1)%inputQueueSize] = e
		return
	}
	if s.n == inputQueueSize {
		s.head = (s.head + 1) % inputQueueSize
		s.n--
	}
	s.q[(s.head+s.n)%inputQueueSize] = e
	s.n++
	s.last = tag
}

// Take removes every input due at tick and returns the newest of them; ok is
// false when none is due.
func (s *InputSlot) Take(tick uint64) (tag uint32, angle float64, boost bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var e inputEntry
	for s.n > 0 {
		next := s.q[s.head]
		if t := uint64(next.tag); t > tick && t <= tick+maxInputLead {
			break
		}
		e, ok = next, true
		s.head = (s.head + 1) % inputQueueSize
		s.n--
	}
	if !ok {
		return 0, 0, false, false
	}
	return e.tag, float64(e.angleQ) / 65536 * 2 * math.Pi, e.boost, true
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
