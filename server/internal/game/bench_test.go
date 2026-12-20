package game

import (
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"testing"

	"leasy/server/internal/protocol"
)

// driveHumans gives every connected player a changing steering input (some
// boosting) and respawns dead players after a short pause, like real clients.
func driveHumans(a *Arena, step int) {
	ids := make([]uint32, 0, len(a.players))
	for id := range a.players {
		ids = append(ids, id)
	}
	slices.Sort(ids) // respawns draw from the arena RNG
	for _, id := range ids {
		p := a.players[id]
		if p.Conn == nil {
			continue
		}
		if !p.Alive {
			if a.tick-p.DiedAt > uint64(a.cfg.TickRate/2) {
				a.handleRespawn(Event{Type: EventRespawn, ID: id, Skin: uint8(id)})
			}
			continue
		}
		angle := float64(id)*0.37 + math.Sin(float64(step+int(id))*0.05)*1.5
		p.Input.Store(uint32(step+1), QuantizeInputAngle(angle), (step+int(id))%120 < 15)
	}
}

// BenchmarkStep1000 measures one full tick (simulation + parallel snapshots)
// with 1000 connected players that steer, boost, die and respawn, so the
// snapshot phase sees moving viewers and real seeds/deltas. Track it with
// benchstat to catch regressions.
func BenchmarkStep1000(b *testing.B) {
	cfg := DefaultConfig()
	cfg.Bots = 150
	cfg.Seed = 7
	a := NewArena(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for i := 0; i < 1000; i++ {
		a.handleJoin(Event{Type: EventJoin, ID: uint32(i + 1), Name: fmt.Sprint(i), Conn: discard{}, Input: &InputSlot{}})
	}
	for i := 0; i < 90; i++ { // let the arena grow and settle
		driveHumans(a, i)
		a.step()
	}
	sent0, bytes0 := a.snapshotsSent, a.snapshotBytes
	alive := 0.0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		driveHumans(a, 90+i)
		a.step()
		alive += float64(a.aliveHumans)
	}
	b.StopTimer()
	b.ReportMetric(alive/float64(b.N), "alive_humans")
	if n := a.snapshotsSent - sent0; n > 0 {
		b.ReportMetric(float64(a.snapshotBytes-bytes0)/float64(n), "B/snapshot")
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
