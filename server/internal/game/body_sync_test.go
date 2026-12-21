package game

import (
	"math"
	"slices"
	"testing"
)

// TestBodySyncMatchesServer runs a busy arena and checks, after every
// snapshot, that the remote bodies a client rebuilds from trail deltas and
// seeds match the server's collision spine.
func TestBodySyncMatchesServer(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Bots = 40
	cfg.ArenaRadius = 2500
	a := NewArena(cfg, nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	// The join snapshot was encoded before the first step: decode it without
	// comparing against the (already moved) world.
	dec, _ := decodeConn(t, cfg, conn.msgs)
	seen := len(conn.msgs)
	var errs, tailErrs []float64
	seeds, deltas := 0, 0
	worst := 0.0
	for tick := 0; tick < 30*40; tick++ {
		if s := a.snakes[1]; s != nil {
			p.Input.Store(uint32(tick+1), QuantizeInputAngle(float64(tick)*0.01), tick%90 < 20)
		} else if !p.Alive && a.tick-p.DiedAt > 10 {
			a.handleRespawn(Event{Type: EventRespawn, ID: 1})
		}
		a.step()
		for ; seen < len(conn.msgs); seen++ {
			m := conn.msgs[seen]
			switch m[0] {
			case 0x81:
				if err := dec.welcome(m); err != nil {
					t.Fatal(err)
				}
			case 0x82:
				snap, err := dec.decode(m)
				if err != nil {
					t.Fatalf("tick %d: %v", a.tick, err)
				}
				for _, ds := range snap.snakes {
					if ds.flags&2 != 0 { // self
						continue
					}
					var s *Snake
					for _, cand := range a.snakes {
						if uint32(cand.netID) == ds.id {
							s = cand
						}
					}
					if s == nil {
						t.Fatalf("decoded unknown snake %d", ds.id)
					}
					if ds.seed {
						seeds++
					} else {
						deltas++
					}
					tol := 0.75
					if lvl := int(p.known[s.netID].level); lvl >= 0 {
						_, tol = lodBudget(lvl, s.Radius(a.cfg))
					}
					spine := append([]Vec2{ds.head}, ds.pts...)
					if d := s.Head.Sub(ds.head).Len(); d > 0.1 {
						n := len(s.Trail)
						t.Fatalf("snake %d head off by %.3f seed=%v head=%v trail[-1]=%v trail[-2]=%v client=%v rev=%v", ds.id, d, ds.seed, s.Head, s.Trail[n-1], s.Trail[n-2], ds.head, s.ReversePending)
					}
					for _, q := range s.Segments[1:] {
						d := distToPolyline(q, spine)
						errs = append(errs, d)
						if d-tol > worst {
							worst = d - tol
						}
					}
					tail := s.Segments[len(s.Segments)-1]
					te := tail.Sub(spine[len(spine)-1]).Len()
					tailErrs = append(tailErrs, te)
					if te > 5 {
						st := dec.snakes[uint16(ds.id)]
						tot := 0.0
						for _, v := range st.body.arc {
							tot += v
						}
						t.Logf("tail outlier %.1f: seed=%v srvLen=%.2f cliLen=%.2f srvTrail=%.2f cliTrail=%.2f segs=%d pts=%d mass=%.2f/%.2f rev=%v epoch=%d",
							te, ds.seed, s.BodyLen, st.bodyLen, s.TrailLen, tot, len(s.Segments), len(ds.pts), s.Mass, st.mass, s.ReversePending, s.bodyEpoch)
					}
				}
			}
		}
	}
	slices.Sort(errs)
	slices.Sort(tailErrs)
	pct := func(v []float64, q float64) float64 { return v[min(len(v)-1, int(q*float64(len(v))))] }
	t.Logf("records: seeds=%d deltas=%d; spine error p50=%.3f p99=%.3f max=%.3f (max over LOD tolerance %.3f); tail p50=%.3f p99=%.3f max=%.3f",
		seeds, deltas, pct(errs, 0.5), pct(errs, 0.99), errs[len(errs)-1], worst, pct(tailErrs, 0.5), pct(tailErrs, 0.99), tailErrs[len(tailErrs)-1])
	if seeds == 0 || deltas < seeds*5 {
		t.Fatalf("expected mostly deltas: seeds=%d deltas=%d", seeds, deltas)
	}
	// The decoded spine is sampled from the Q2 seed outline (plus its arc
	// rounding), so allow a small quantization/arc margin over the RDP budget.
	// With the lower large-snake boost drain snakes boost longer and bend a
	// few trails a little more (worst observed ~0.92 beyond the LOD tolerance).
	if worst > 1.0 {
		t.Fatalf("spine deviates from the server by %.3f beyond the seed tolerance", worst)
	}
	if p99 := pct(tailErrs, 0.99); p99 > 3 {
		t.Fatalf("tail p99 error %.3f", p99)
	}
}

func distToPolyline(q Vec2, line []Vec2) float64 {
	best := math.MaxFloat64
	for i := 0; i+1 < len(line); i++ {
		if d := pointSegmentDistance(q.X, q.Y, line[i].X, line[i].Y, line[i+1].X, line[i+1].Y); d < best {
			best = d
		}
	}
	if len(line) == 1 {
		best = q.Sub(line[0]).Len()
	}
	return best
}
