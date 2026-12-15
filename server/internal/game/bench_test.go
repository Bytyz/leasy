package game

import (
	"fmt"
	"io"
	"log/slog"
	"testing"

	"leasy/server/internal/protocol"
)

// BenchmarkStep1000 measures one full tick (simulation + parallel snapshots)
// with 1000 connected players. Track it with benchstat to catch regressions.
func BenchmarkStep1000(b *testing.B) {
	cfg := DefaultConfig()
	cfg.Bots = 150
	cfg.Seed = 7
	a := NewArena(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for i := 0; i < 1000; i++ {
		a.handleJoin(Event{Type: EventJoin, ID: uint32(i + 1), Name: fmt.Sprint(i), Conn: discard{}, Input: &InputSlot{}})
	}
	for i := 0; i < 60; i++ { // let the arena grow and settle
		a.step()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.step()
	}
}

type discard struct{}

// TrySend recycles snapshot buffers exactly like the real connection writer.
func (discard) TrySend(b []byte) bool {
	if protocol.IsPooled(b) {
		protocol.PutBuffer(b)
	}
	return true
}
func (discard) Close() {}
