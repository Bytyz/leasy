package transport

import (
	"sync"
	"sync/atomic"
	"time"

	"leasy/server/internal/game"
)

type Session struct {
	ID   uint32
	Name string
	Skin uint8

	Send  chan []byte
	Done  chan struct{}
	Input game.InputSlot

	closeOnce sync.Once
	restart   atomic.Bool // closing because the server restarts
	onClose   func()

	// token bucket for inbound messages
	tokens float64
	last   time.Time
}

const (
	sessionMsgRate  = 120.0 // sustained messages per second
	sessionMsgBurst = 180.0
)

func newSession(id uint32, name string, skin uint8, onClose func()) *Session {
	return &Session{
		ID:      id,
		Name:    name,
		Skin:    skin,
		Send:    make(chan []byte, 32),
		Done:    make(chan struct{}),
		onClose: onClose,
		tokens:  sessionMsgBurst,
		last:    time.Now(),
	}
}

func (s *Session) TrySend(data []byte) bool {
	select {
	case <-s.Done:
		return false
	default:
	}
	select {
	case s.Send <- data:
		return true
	default:
		return false
	}
}

// Backlogged reports a full send queue: the next snapshot would be dropped,
// so the arena skips encoding it (S11).
func (s *Session) Backlogged() bool { return len(s.Send) >= cap(s.Send) }

// Close is idempotent and never blocks (onClose only queues a leave), so it
// is safe to call from the arena goroutine.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		close(s.Done)
		if s.onClose != nil {
			s.onClose()
		}
	})
}

// CloseForRestart is Close telling the client that the server restarts.
func (s *Session) CloseForRestart() {
	s.restart.Store(true)
	s.Close()
}

// AllowMessage is a per-session token bucket. Input (only sent on change,
// ≤ 30 Hz), pings and eat requests stay well under it; a client that keeps
// exceeding it is disconnected.
func (s *Session) AllowMessage(now time.Time) bool {
	s.tokens += now.Sub(s.last).Seconds() * sessionMsgRate
	if s.tokens > sessionMsgBurst {
		s.tokens = sessionMsgBurst
	}
	s.last = now
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	return true
}

var _ game.Conn = (*Session)(nil)
