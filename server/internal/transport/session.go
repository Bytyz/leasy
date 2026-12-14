package transport

import (
	"sync"
	"time"

	"leasy/server/internal/game"
)

type Session struct {
	ID   uint32
	Name string
	Skin uint8

	Send chan []byte
	Done chan struct{}

	closeOnce sync.Once
	onClose   func()

	windowStart time.Time
	windowCount int
}

func newSession(id uint32, name string, skin uint8, onClose func()) *Session {
	return &Session{
		ID:          id,
		Name:        name,
		Skin:        skin,
		Send:        make(chan []byte, 32),
		Done:        make(chan struct{}),
		onClose:     onClose,
		windowStart: time.Now(),
	}
}

func (s *Session) TrySend(data []byte) bool {
	select {
	case s.Send <- data:
		return true
	case <-s.Done:
		return false
	default:
		return false
	}
}

func (s *Session) Close() {
	s.closeOnce.Do(func() {
		close(s.Done)
		if s.onClose != nil {
			s.onClose()
		}
	})
}

// AllowMessage is a simple per-session message rate limit. Input at 30 Hz
// plus pings leaves plenty of headroom under 120 messages per second.
func (s *Session) AllowMessage(now time.Time) bool {
	if now.Sub(s.windowStart) >= time.Second {
		s.windowStart = now
		s.windowCount = 0
	}
	s.windowCount++
	return s.windowCount <= 120
}

var _ game.Conn = (*Session)(nil)
