package game

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// panicConn panics when the server sends it a snapshot.
type panicConn struct {
	armed  bool
	closed bool
}

func (c *panicConn) TrySend([]byte) bool {
	if c.armed {
		panic("boom")
	}
	return true
}
func (c *panicConn) Close() { c.closed = true }

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// A panic while building one viewer's snapshot disconnects that viewer only.
func TestSnapshotPanicDisconnectsOnlyThatViewer(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	a := NewArena(cfg, quietLogger())
	bad, good := &panicConn{}, &fakeConn{}
	joinPlayer(a, 1, 0, bad)
	joinPlayer(a, 2, 0, good)
	for i := 0; i < 5; i++ {
		a.step()
	}
	bad.armed = true
	before := good.sent
	for i := 0; i < 2*a.snapshotEvery; i++ {
		a.step()
	}
	if !bad.closed {
		t.Fatal("the viewer whose snapshot panicked is still connected")
	}
	if p := a.players[1]; p == nil || p.Conn != nil || !p.Alive {
		t.Fatalf("the snake must stay in the arena for the grace period: %+v", p)
	}
	if good.closed || good.sent == before {
		t.Fatalf("the other viewer was affected: closed=%v, %d messages before, %d after", good.closed, before, good.sent)
	}
}

// A panic in the tick itself ends Run with an error instead of the process.
func TestRunReturnsTickPanic(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	a := NewArena(cfg, quietLogger())
	a.segGrid = nil // every tick dereferences it
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background()) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "arena panic at tick") {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}
