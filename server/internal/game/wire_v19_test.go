package game

import (
	"math"
	"testing"

	"leasy/server/internal/protocol"
)

// v19 edge cases: more snakes in one snapshot than there are viewer slots
// (records fall back to SlotUnbound with an inline net ID, then LRU slots
// are rebound) and grouped food adds that need the absolute escape.
func TestWireV19SlotOverflowAndFoodEscape(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 10
	cfg.MaxVisibleSnakes = 400
	cfg.SnapshotBudget = 1 << 20
	a := NewArena(cfg, nil)
	a.foodPosBits = 6 // tiny window: most grouped pellets need the escape
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	self := a.snakes[1]
	for i := 0; i < 300; i++ {
		ang := float64(i) * 0.7
		r := 40 + float64(i)*1.5
		s := a.newSnake(uint32(1000+i), "b", uint8(i%SkinCount), true,
			Vec2{X: self.Head.X + math.Cos(ang)*r, Y: self.Head.Y + math.Sin(ang)*r}, ang, 12)
		a.addSnake(s)
	}
	for i := 0; i < 8; i++ {
		a.tick += 3
		if i == 4 {
			// Half of them leave, the others come back next time: slots
			// get rebound to new net IDs.
			for id := uint32(1000); id < 1150; id++ {
				a.removeSnake(id)
			}
			a.rebuildOrder()
		}
		a.sendSnapshot(p)
	}
	_, snaps := decodeConn(t, cfg, conn.msgs)
	maxSnakes := 0
	for _, s := range snaps {
		maxSnakes = max(maxSnakes, len(s.snakes))
	}
	if maxSnakes <= protocol.SlotUnbound {
		t.Fatalf("at most %d snakes per snapshot, want more than %d", maxSnakes, protocol.SlotUnbound)
	}
	if len(snaps[0].adds) == 0 {
		t.Fatal("no food in the first snapshot")
	}
}
