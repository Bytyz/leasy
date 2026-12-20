package game

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"math"
	"os"
	"testing"
)

// hashConn hashes everything sent to one player.
type hashConn struct {
	h hash.Hash
	n int
}

func (c *hashConn) TrySend(msg []byte) bool {
	c.h.Write(msg)
	c.n++
	return true
}
func (c *hashConn) Close() {}

// runSnapshotHash plays a busy deterministic session and returns one digest
// over every message each player received (combined in player order).
func runSnapshotHash(t *testing.T, players, ticks int) string {
	t.Helper()
	cfg := testConfig()
	cfg.MaxPlayers = players
	cfg.Bots = 60
	cfg.ArenaRadius = 6000
	cfg.Seed = 99
	a := NewArena(cfg, nil)
	conns := make([]*hashConn, players)
	inputs := make([]*InputSlot, players)
	for i := range conns {
		conns[i] = &hashConn{h: sha256.New()}
		inputs[i] = &InputSlot{}
		a.handleEvent(Event{Type: EventJoin, ID: uint32(i + 1), Name: "p", Skin: uint8(i % SkinCount), Conn: conns[i], Input: inputs[i]})
	}
	for tick := 0; tick < ticks; tick++ {
		for i, in := range inputs {
			ang := math.Sin(float64(i)*0.37+float64(tick)*0.05) * 2.5
			in.Store(uint32(tick+1), QuantizeInputAngle(ang), (tick/45+i)%7 == 0)
		}
		if tick%90 == 89 {
			for i := range conns {
				a.handleEvent(Event{Type: EventRespawn, ID: uint32(i + 1), Skin: uint8(i % SkinCount)})
			}
		}
		a.step()
	}
	total := sha256.New()
	msgs := 0
	for _, c := range conns {
		total.Write(c.h.Sum(nil))
		msgs += c.n
	}
	if msgs == 0 {
		t.Fatal("no messages sent")
	}
	return hex.EncodeToString(total.Sum(nil))
}

// The snapshot encoder must be deterministic for a seeded arena: the same
// session gives the same bytes. SNAPSHOT_HASH=<digest> additionally pins the
// digest, to check that an optimization changed no byte (compare before and
// after; the value changes legitimately with any wire or gameplay change).
func TestSnapshotBytesDeterministic(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	first := runSnapshotHash(t, 120, 300)
	if second := runSnapshotHash(t, 120, 300); first != second {
		t.Fatalf("snapshot bytes differ between identical runs: %s vs %s", first, second)
	}
	if want := os.Getenv("SNAPSHOT_HASH"); want != "" && want != first {
		t.Fatalf("snapshot digest %s, want %s", first, want)
	}
	t.Logf("snapshot digest %s", first)
}
