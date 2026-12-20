package game

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"maps"
	"math"
	"os"
	"slices"
	"sync"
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
// over every message each player received (combined in player order), then
// over the world state: snakes by ID (net ID, head, mass, length) and the
// food counters. It runs off the test goroutine, so it reports no errors.
func runSnapshotHash(players, ticks int) (digest string, msgs int) {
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
	for _, c := range conns {
		total.Write(c.h.Sum(nil))
		msgs += c.n
	}
	ids := slices.Sorted(maps.Keys(a.snakes))
	for _, id := range ids {
		s := a.snakes[id]
		fmt.Fprintf(total, "%d %d %.9f %.9f %.9f %.9f|", id, s.netID, s.Head.X, s.Head.Y, s.Mass, s.BodyLen)
	}
	fmt.Fprintf(total, "food=%d next=%d deaths=%d", a.foodAlive, a.nextFoodID, a.deathsTotal)
	return hex.EncodeToString(total.Sum(nil)), msgs
}

// A seeded arena is deterministic: the same session gives the same snapshot
// bytes and the same world. SNAPSHOT_HASH=<digest> additionally pins the
// digest, to check that an optimization changed nothing (compare before and
// after; the value changes legitimately with any wire or gameplay change).
func TestSnapshotBytesDeterministic(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	// The two runs are independent arenas: run them side by side.
	var wg sync.WaitGroup
	var digests [2]string
	var msgs [2]int
	for i := range digests {
		wg.Go(func() { digests[i], msgs[i] = runSnapshotHash(120, 300) })
	}
	wg.Wait()
	if msgs[0] == 0 {
		t.Fatal("no messages sent")
	}
	if digests[0] != digests[1] || msgs[0] != msgs[1] {
		t.Fatalf("identical runs differ: %s (%d msgs) vs %s (%d msgs)", digests[0], msgs[0], digests[1], msgs[1])
	}
	if want := os.Getenv("SNAPSHOT_HASH"); want != "" && want != digests[0] {
		t.Fatalf("digest %s, want %s", digests[0], want)
	}
	t.Logf("snapshot digest %s", digests[0])
}
