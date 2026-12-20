package game

import (
	"math"
	"testing"
)

// Mouths are sent only to viewers near them: appearing, chewing and
// vanishing reach nearby players only, and the flags tell a real appearance
// or removal apart from a mouth that merely entered or left the view.
func TestMouthsAreSentOnlyToNearbyViewers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 10
	a := NewArena(cfg, nil)
	nearConn, farConn := &fakeConn{}, &fakeConn{}
	near := joinPlayer(a, 1, 0, nearConn)
	far := joinPlayer(a, 2, 0, farConn)
	a.arenaRadius = 8000
	place := func(p *Player, at Vec2) {
		s := a.snakes[p.ID]
		s.Head = at
		s.ProtectUntil = math.MaxUint64
	}
	place(near, Vec2{X: -3000})
	place(far, Vec2{X: 3000})
	nearDec, _ := decodeConn(t, cfg, nearConn.msgs)
	farDec, _ := decodeConn(t, cfg, farConn.msgs)
	nearSeen, farSeen := len(nearConn.msgs), len(farConn.msgs)
	snap := func() (decodedSnapshot, decodedSnapshot) {
		t.Helper()
		a.tick += 3
		a.sendSnapshot(near)
		a.sendSnapshot(far)
		if len(nearConn.msgs) != nearSeen+1 || len(farConn.msgs) != farSeen+1 {
			t.Fatalf("tick %d: expected one snapshot per viewer", a.tick)
		}
		n, err := nearDec.decode(nearConn.msgs[nearSeen])
		if err != nil {
			t.Fatal(err)
		}
		f, err := farDec.decode(farConn.msgs[farSeen])
		if err != nil {
			t.Fatal(err)
		}
		nearSeen, farSeen = nearSeen+1, farSeen+1
		return n, f
	}
	a.mouths = nil
	snap() // settle both viewers on an empty mouth table

	// A warning starts next to the near player: it appears in place for
	// them, the far player gets nothing.
	m := &Mouth{ID: 7, Pos: Vec2{X: -3000, Y: 300}, State: mouthStateWarning, Until: a.tick + 200, PhaseTick: a.tick + 1}
	a.mouths = []*Mouth{m}
	n, f := snap()
	if len(n.mouths) != 1 || n.mouths[0].entered {
		t.Fatalf("near viewer: %+v, want the new warning appearing in place", n.mouths)
	}
	if len(f.mouths) != 0 {
		t.Fatalf("far viewer sees %+v", f.mouths)
	}

	// Activation and chewing are updates for the near player only.
	m.State, m.PhaseTick, m.ChewSeq = mouthStateActive, a.tick+1, 1
	n, f = snap()
	if len(n.mouths) != 1 || n.mouths[0].state != mouthStateActive || n.mouths[0].chew != 1 {
		t.Fatalf("near viewer after chew: %+v", n.mouths)
	}
	if len(f.mouths) != 0 || len(f.mouthsLeft)+len(f.mouthsRemoved) != 0 {
		t.Fatalf("far viewer heard the chew: %+v", f)
	}

	// The far player walks up to the mouth: it enters their view mid-life.
	place(far, Vec2{X: -2800})
	_, f = snap()
	if len(f.mouths) != 1 || !f.mouths[0].entered {
		t.Fatalf("far viewer walking up: %+v, want the mouth flagged as entered view", f.mouths)
	}
	// ...and walks away again: it leaves the view, it is not removed.
	place(far, Vec2{X: 3000})
	_, f = snap()
	if len(f.mouths) != 0 || len(f.mouthsLeft) != 1 || len(f.mouthsRemoved) != 0 {
		t.Fatalf("far viewer walking away: %+v", f)
	}

	// Within the hysteresis band a known mouth stays in the table.
	viewR := a.viewRadiusForSnake(a.snakes[near.ID])
	place(near, Vec2{X: -3000 + viewR + a.mouthRadius() + mouthViewHysteresis/2, Y: 300})
	n, _ = snap()
	if len(n.mouths) != 1 || len(n.mouthsLeft) != 0 {
		t.Fatalf("near viewer inside the hysteresis band: %+v", n)
	}
	place(near, Vec2{X: -3000})

	// A dead player keeps the view of where they died: the mouth that ate
	// them still chews on their screen.
	near.Alive = false
	m.ChewSeq = 2
	n, _ = snap()
	if len(n.mouths) != 1 || n.mouths[0].chew != 2 {
		t.Fatalf("dead near viewer: %+v, want the chew", n.mouths)
	}
	near.Alive = true

	// Removing the mouth is a removal for the viewer that had it.
	a.mouths = nil
	n, f = snap()
	if len(n.mouthsRemoved) != 1 || len(n.mouthsLeft) != 0 {
		t.Fatalf("near viewer on removal: %+v", n)
	}
	if len(f.mouthsRemoved)+len(f.mouthsLeft) != 0 {
		t.Fatalf("far viewer on removal: %+v", f)
	}
}
