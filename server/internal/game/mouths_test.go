package game

import (
	"math"
	"testing"

	"leasy/server/internal/protocol"
)

func TestMouthCountScalesWithLiveSnakes(t *testing.T) {
	a := &Arena{}
	cases := []struct {
		n     int
		total int
		real  int
		fake  int
	}{
		{0, 0, 0, 0}, {1, 1, 1, 0}, {10, 1, 1, 0}, {11, 3, 2, 1},
		{20, 3, 2, 1}, {21, 4, 3, 1}, {99, 15, 10, 5}, {100, 15, 10, 5},
		{101, 16, 11, 5}, {150, 22, 15, 7}, {1000, 150, 100, 50},
	}
	for _, tc := range cases {
		a.snakes = make(map[uint32]*Snake, tc.n)
		for i := 0; i < tc.n; i++ {
			a.snakes[uint32(i+1)] = &Snake{ID: uint32(i + 1)}
		}
		if got := a.targetTotalMouthCount(); got != tc.total {
			t.Fatalf("targetTotalMouthCount(%d) = %d, want %d", tc.n, got, tc.total)
		}
		if got := a.targetMouthCount(); got != tc.real {
			t.Fatalf("targetMouthCount(%d) = %d, want %d", tc.n, got, tc.real)
		}
		if got := a.targetFakeMouthCount(); got != tc.fake {
			t.Fatalf("targetFakeMouthCount(%d) = %d, want %d", tc.n, got, tc.fake)
		}
	}

	cfg := testConfig()
	cfg.Bots = 150
	arena := NewArena(cfg, nil)
	arena.updateMouths()
	if len(arena.mouths) != 22 {
		t.Fatalf("initial mouths = %d, want 22", len(arena.mouths))
	}
	realCount, fakeCount := 0, 0
	for _, m := range arena.mouths {
		if m.Fake {
			fakeCount++
		} else {
			realCount++
		}
		if m.State != mouthStateWarning {
			t.Fatalf("new mouth state = %d, want warning", m.State)
		}
		if dist := math.Hypot(m.Pos.X, m.Pos.Y); dist > arena.arenaRadius-arena.mouthRadius()+1e-6 {
			t.Fatalf("mouth spawned outside playable circle: dist=%v radius=%v mouthR=%v", dist, arena.arenaRadius, arena.mouthRadius())
		}
	}
	if realCount != 15 || fakeCount != 7 {
		t.Fatalf("initial mouths = %d real / %d fake, want 15 / 7", realCount, fakeCount)
	}
	minDist := math.MaxFloat64
	for i := range arena.mouths {
		for j := i + 1; j < len(arena.mouths); j++ {
			if d := math.Sqrt(dist2(arena.mouths[i].Pos, arena.mouths[j].Pos)); d < minDist {
				minDist = d
			}
		}
	}
	if minDist < 1000 {
		t.Fatalf("mouths spawned too close together: min distance = %v", minDist)
	}

	// Drop 10 snakes: 140 snakes -> 14 real + 7 fake = 21.
	removed := 0
	for id := range arena.snakes {
		arena.removeSnake(id)
		removed++
		if removed == 10 {
			break
		}
	}
	arena.updateMouths()
	if len(arena.mouths) != 21 {
		t.Fatalf("mouths after removing 10 snakes = %d, want 21", len(arena.mouths))
	}
}

func TestFakeMouthsWarnThenVanishWithoutActivating(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 20 // 2 real + 1 fake
	cfg.TickRate = 30
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	a.tick = 100
	a.updateMouths()

	var fake *Mouth
	for _, m := range a.mouths {
		if m.Fake {
			fake = m
		}
	}
	if fake == nil {
		t.Fatal("no fake mouth spawned")
	}
	if fake.State != mouthStateWarning {
		t.Fatalf("fake mouth state = %d, want warning", fake.State)
	}
	if fake.Until != a.tick+uint64(cfg.TickRate*mouthWarningSeconds) {
		t.Fatalf("fake mouth warning until = %d, want %d", fake.Until, a.tick+uint64(cfg.TickRate*mouthWarningSeconds))
	}
	oldID := fake.ID
	expiredAt := fake.Until
	a.tick = expiredAt
	a.updateMouths()
	visibleFakes := 0
	for _, m := range a.mouths {
		if m.Fake {
			visibleFakes++
		}
	}
	if visibleFakes != 0 {
		t.Fatalf("fake mouths visible right after vanishing = %d, want 0", visibleFakes)
	}
	if len(a.fakeMouthRespawns) != 1 {
		t.Fatalf("pending fake respawns = %d, want 1", len(a.fakeMouthRespawns))
	}
	deadline := a.fakeMouthRespawns[0]
	minDelay := uint64(cfg.TickRate * mouthFakeRespawnMinSeconds)
	maxDelay := uint64(cfg.TickRate * mouthFakeRespawnMaxSeconds)
	if delay := deadline - expiredAt; delay < minDelay || delay > maxDelay {
		t.Fatalf("fake respawn delay = %d ticks, want %d..%d", delay, minDelay, maxDelay)
	}
	a.tick = deadline - 1
	a.updateMouths()
	for _, m := range a.mouths {
		if m.Fake {
			t.Fatal("fake mouth reappeared before its 5..15 second pause ended")
		}
	}
	a.tick = deadline
	a.updateMouths()
	fakes := 0
	for _, m := range a.mouths {
		if !m.Fake {
			continue
		}
		fakes++
		if m.ID == oldID {
			t.Fatal("fake mouth kept its old ID after respawn")
		}
		if m.State != mouthStateWarning {
			t.Fatalf("respawned fake mouth state = %d, want warning", m.State)
		}
		if m.Until != a.tick+uint64(cfg.TickRate*mouthWarningSeconds) {
			t.Fatalf("new fake warning until = %d, want %d", m.Until, a.tick+uint64(cfg.TickRate*mouthWarningSeconds))
		}
	}
	if fakes != 1 {
		t.Fatalf("fake mouths after respawn = %d, want 1", fakes)
	}
	if len(a.fakeMouthRespawns) != 0 {
		t.Fatalf("pending fake respawns after respawn = %d, want 0", len(a.fakeMouthRespawns))
	}
}

func TestMouthRadiusMatchesHalfMaxMassSnakeHead(t *testing.T) {
	a := NewArena(testConfig(), nil)
	head := radiusForMass(a.cfg, maxSnakeMass)
	want := head * mouthRadiusScale
	if got := a.mouthRadius(); math.Abs(got-want) > 1e-12 {
		t.Fatalf("mouth radius = %v, want %v", got, want)
	}
	if math.Abs(want-40) > 1e-9 {
		t.Fatalf("mouth radius = %v, want 40", want)
	}
}

func TestMouthWarningAppearsAndRelocates(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 10 // one mouth (ceil(10/10))
	cfg.TickRate = 30
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	a.tick = 100
	a.updateMouths()
	if len(a.mouths) != 1 {
		t.Fatalf("mouths = %d, want 1", len(a.mouths))
	}
	m := a.mouths[0]
	if m.State != mouthStateWarning {
		t.Fatalf("initial state = %d, want warning", m.State)
	}
	if want := uint64(100 + 30*mouthWarningSeconds); m.Until != want {
		t.Fatalf("warning until = %d, want %d", m.Until, want)
	}
	firstID, firstPos := m.ID, m.Pos

	a.tick = m.Until - 1
	a.updateMouths()
	if a.mouths[0].State != mouthStateWarning {
		t.Fatal("mouth appeared before the 5-second warning ended")
	}
	a.tick = m.Until
	a.updateMouths()
	m = a.mouths[0]
	if m.State != mouthStateActive {
		t.Fatal("mouth did not activate after warning")
	}
	lifeTicks := m.Until - a.tick
	if lifeTicks < uint64(mouthLifeMinSeconds*cfg.TickRate) ||
		lifeTicks > uint64(mouthLifeMaxSeconds*cfg.TickRate) {
		t.Fatalf("active lifetime ticks = %d, want %d..%d", lifeTicks,
			mouthLifeMinSeconds*cfg.TickRate, mouthLifeMaxSeconds*cfg.TickRate)
	}
	activePos := m.Pos
	if activePos != firstPos {
		t.Fatal("mouth moved between warning and active phase")
	}

	a.tick = m.Until
	a.updateMouths()
	if len(a.mouths) != 1 {
		t.Fatalf("mouths after relocation = %d, want 1", len(a.mouths))
	}
	next := a.mouths[0]
	if next.State != mouthStateWarning {
		t.Fatalf("state after relocation = %d, want warning", next.State)
	}
	if next.ID == firstID {
		t.Fatal("relocated mouth kept its old ID")
	}
	if want := a.tick + uint64(cfg.TickRate*mouthWarningSeconds); next.Until != want {
		t.Fatalf("relocated warning until = %d, want %d", next.Until, want)
	}
}

func TestMouthWireReportsRemainingPhaseTime(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.tick = 100
	m := &Mouth{ID: 1, Pos: Vec2{}, State: mouthStateActive, Until: 160}
	a.mouths = []*Mouth{m}
	a.prepareMouthWire()
	if len(a.mouthWire) != 1 || a.mouthWire[0].remain != 60 {
		t.Fatalf("active mouth remain = %+v, want 60 ticks", a.mouthWire)
	}
	m.State = mouthStateWarning
	a.tick = 130
	a.prepareMouthWire()
	if len(a.mouthWire) != 1 || a.mouthWire[0].remain != 30 {
		t.Fatalf("warning mouth remain = %+v, want 30 ticks", a.mouthWire)
	}
}

func TestMouthKillsTouchingSnakeAndChews(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	s := a.snakes[1]
	s.ProtectUntil = 0
	a.tick = 10
	mouth := &Mouth{ID: 77, Pos: Vec2{X: 0, Y: 0}, State: mouthStateActive, Until: 1000}
	a.mouths = []*Mouth{mouth}

	// Body-only contact: the head is far outside the mouth, a middle segment
	// crosses it. The mouth only kills on head contact, so the snake survives.
	s.Head = Vec2{X: 400, Y: 0}
	s.Segments = []Vec2{s.Head, {X: 210, Y: 0}, {X: 0, Y: 0}, {X: -200, Y: 0}}
	a.segGrid.reset()
	a.rebuildOrder()
	a.indexSnake(s)
	clear(a.deaths)
	a.detectMouthHits()
	if _, dead := a.deaths[1]; dead {
		t.Fatal("snake died when only its body touched the mouth")
	}
	if mouth.ChewSeq != 0 {
		t.Fatal("mouth chewed without head contact")
	}

	// Head contact kills and starts the chewing animation.
	s.Head = Vec2{X: a.mouthRadius() + s.Radius(a.cfg) - 0.5, Y: 0}
	s.Segments = []Vec2{s.Head}
	a.segGrid.reset()
	a.rebuildOrder()
	a.indexSnake(s)
	clear(a.deaths)
	a.detectMouthHits()
	if _, dead := a.deaths[1]; !dead {
		t.Fatal("snake touching a mouth with its head did not die")
	}
	if got := a.deathCauses[1]; got != protocol.DeathCauseMouth {
		t.Fatalf("death cause = %d, want mouth", got)
	}
	if mouth.ChewSeq != 1 {
		t.Fatalf("chew sequence = %d, want 1", mouth.ChewSeq)
	}

	// Resolve the death through the normal pipeline and check the Death
	// message carries the mouth cause and label.
	a.applyDeaths()
	if p.Alive {
		t.Fatal("victim still marked alive after applyDeaths")
	}
	var deathMsg []byte
	for _, msg := range conn.msgs {
		if len(msg) > 0 && msg[0] == protocol.MsgDeath {
			deathMsg = msg
		}
	}
	if deathMsg == nil {
		t.Fatal("no Death message sent to the victim")
	}
	r := &protocol.Reader{B: deathMsg, Off: 1}
	r.U16() // victim net id
	r.U16() // killer net id
	r.U32() // score
	r.U32() // best score
	r.U8()  // new record
	name := r.Str()
	r.U8() // rank
	cause := r.U8()
	if name != "Mouth" || cause != protocol.DeathCauseMouth {
		t.Fatalf("Death message name=%q cause=%d, want Mouth/%d", name, cause, protocol.DeathCauseMouth)
	}
}

func TestMouthSkipsProtectedAndDistantSnakes(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	cfg.Seed = 42
	a := NewArena(cfg, nil)
	safe := joinPlayer(a, 1, 0, &fakeConn{})
	prot := joinPlayer(a, 2, 0, &fakeConn{})
	safeSnake, protSnake := a.snakes[1], a.snakes[2]
	safeSnake.ProtectUntil = 0
	protSnake.ProtectUntil = a.tick + 999
	safeSnake.Head = Vec2{X: 500, Y: 0}
	safeSnake.Segments = []Vec2{safeSnake.Head}
	protSnake.Head = Vec2{X: 0, Y: 0}
	protSnake.Segments = []Vec2{protSnake.Head}
	_ = safe
	_ = prot
	a.mouths = []*Mouth{{ID: 1, Pos: Vec2{X: 0, Y: 0}, State: mouthStateActive, Until: 1000}}
	a.segGrid.reset()
	a.rebuildOrder()
	a.indexSnake(safeSnake)
	a.indexSnake(protSnake)
	clear(a.deaths)
	a.detectMouthHits()
	if len(a.deaths) != 0 {
		t.Fatalf("deaths = %v, want none (safe=distant, protected=protected)", a.deaths)
	}
	if a.mouths[0].ChewSeq != 0 {
		t.Fatal("mouth chewed without a victim")
	}
}

func TestMouthsOnlyKillDuringActivePhase(t *testing.T) {
	a := NewArena(testConfig(), nil)
	p := joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	s.Head = Vec2{}
	s.Segments = []Vec2{{}}
	a.mouths = []*Mouth{{ID: 1, Pos: Vec2{}, State: mouthStateWarning, Until: a.tick + 100}}
	a.segGrid.reset()
	a.rebuildOrder()
	a.indexSnake(s)
	clear(a.deaths)
	a.detectMouthHits()
	if p == nil || len(a.deaths) != 0 {
		t.Fatalf("warning mouth killed snake: deaths=%v", a.deaths)
	}
}

func TestMouthDoesNotKillUntilAppearAnimationEnds(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 0
	a := NewArena(cfg, nil)
	p := joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	s.ProtectUntil = 0
	s.Head = Vec2{}
	s.Segments = []Vec2{{}}
	a.tick = 100
	m := &Mouth{ID: 1, Pos: Vec2{}, State: mouthStateWarning, Until: a.tick, PhaseTick: a.tick}
	a.mouths = []*Mouth{m}
	a.updateMouths()
	if m.State != mouthStateActive {
		t.Fatalf("state = %d, want active", m.State)
	}
	if m.DangerTick <= a.tick {
		t.Fatalf("DangerTick = %d, want > activation tick %d", m.DangerTick, a.tick)
	}
	retry := func() {
		t.Helper()
		a.segGrid.reset()
		a.rebuildOrder()
		a.indexSnake(s)
		clear(a.deaths)
		a.detectMouthHits()
	}
	// Activation tick: active mouth is appearing, no collision yet.
	retry()
	if _, dead := a.deaths[p.ID]; dead {
		t.Fatal("active mouth killed during its appear animation")
	}
	// One tick before DangerTick: still harmless.
	a.tick = m.DangerTick - 1
	retry()
	if _, dead := a.deaths[p.ID]; dead {
		t.Fatal("mouth killed before its appear animation finished")
	}
	// From DangerTick onward the active mouth kills a touching snake.
	a.tick = m.DangerTick
	retry()
	if _, dead := a.deaths[p.ID]; !dead {
		t.Fatal("mouth did not kill after its appear animation finished")
	}
}

// An active mouth is never cut off mid-life when the snake count drops: it
// finishes its life and is retired without a replacement. Pending warnings
// above the target are dropped at once.
func TestActiveMouthFinishesLifeWhenCountDrops(t *testing.T) {
	cfg := testConfig()
	cfg.Bots = 30 // total 30 snakes: 3 real + 1 fake
	a := NewArena(cfg, nil)
	a.tick = 100
	a.updateMouths()
	realMouths := func() []*Mouth {
		var out []*Mouth
		for _, m := range a.mouths {
			if !m.Fake {
				out = append(out, m)
			}
		}
		return out
	}
	reals := realMouths()
	if len(reals) != 3 {
		t.Fatalf("real mouths = %d, want 3", len(reals))
	}
	a.tick = reals[0].Until
	a.updateMouths()
	reals = realMouths()
	if len(reals) != 3 || reals[0].State != mouthStateActive || reals[1].State != mouthStateActive || reals[2].State != mouthStateActive {
		t.Fatal("real mouths did not activate")
	}
	first, second, third := reals[0], reals[1], reals[2]
	first.Until, second.Until, third.Until = a.tick+100, a.tick+200, a.tick+300

	removed := 0
	for id := range a.snakes {
		a.removeSnake(id)
		if removed++; removed == 20 {
			break
		}
	}
	a.updateMouths()
	reals = realMouths()
	if len(reals) != 3 || reals[0] != first || reals[1] != second || reals[2] != third {
		t.Fatal("an active mouth was removed mid-life when the target dropped")
	}
	a.tick = first.Until
	a.updateMouths()
	reals = realMouths()
	if len(reals) != 2 || reals[0] != second || reals[1] != third {
		t.Fatalf("expired excess mouth was not retired without replacement: %d real mouths", len(reals))
	}
	a.tick = second.Until
	a.updateMouths()
	reals = realMouths()
	if len(reals) != 1 || reals[0] != third {
		t.Fatalf("second expired excess mouth was not retired: %d real mouths", len(reals))
	}
	a.tick = third.Until
	a.updateMouths()
	reals = realMouths()
	if len(reals) != 1 || reals[0].ID == third.ID || reals[0].State != mouthStateWarning {
		t.Fatal("the last real mouth was not relocated as a warning at the end of its life")
	}

	// A pending real warning above the target goes at once.
	a.mouths = append(a.mouths, a.newMouthWarning())
	a.updateMouths()
	if got := len(realMouths()); got != 1 {
		t.Fatalf("excess real warning kept: %d real mouths", got)
	}
}

// The viewer's decoded mouth table matches the server after every snapshot
// while mouths activate, relocate and chew, and unchanged batches keep the
// same generation, so most snapshots skip the per-viewer mouth diff.
func TestMouthSnapshotsMatchServerAndSkipUnchanged(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Bots = 12 // two mouths with the player
	cfg.ArenaRadius = 3000
	a := NewArena(cfg, nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	dec, _ := decodeConn(t, cfg, conn.msgs)
	seen := len(conn.msgs)
	snaps, compared := 0, 0
	gens := map[uint64]bool{}
	for tick := 0; tick < 30*45; tick++ {
		if s := a.snakes[1]; s != nil {
			s.ProtectUntil = math.MaxUint64 // keep the viewer alive
		}
		if tick%200 == 150 && len(a.mouths) > 0 {
			a.mouths[0].ChewSeq++ // as if it caught someone
		}
		a.step()
		for ; seen < len(conn.msgs); seen++ {
			m := conn.msgs[seen]
			if m[0] != protocol.MsgSnapshot {
				continue
			}
			snap, err := dec.decode(m)
			if err != nil {
				t.Fatalf("tick %d: %v", a.tick, err)
			}
			snaps++
			gens[a.mouthGen] = true
			if p.sync.mouthGen != a.mouthGen {
				t.Fatalf("viewer mouth generation %d, arena %d", p.sync.mouthGen, a.mouthGen)
			}
			// Only mouths near the viewer are sent: every mouth within the
			// enter radius must be there, none beyond the keep radius.
			enter := p.sync.mouthViewR + a.mouthRadius()
			keep := enter + mouthViewHysteresis
			got := map[uint32]decodedMouth{}
			for _, dm := range snap.mouths {
				got[dm.id] = dm
			}
			for _, mw := range a.mouthWire {
				d := math.Sqrt(dist2(mw.mouth.Pos, p.sync.mouthCenter))
				dm, ok := got[mw.mouth.ID]
				if d <= enter && !ok {
					t.Fatalf("tick %d: mouth %d at %.0f (enter %.0f) not sent", a.tick, mw.mouth.ID, d, enter)
				}
				if ok && d > keep {
					t.Fatalf("tick %d: mouth %d at %.0f sent beyond keep radius %.0f", a.tick, mw.mouth.ID, d, keep)
				}
				if ok && (dm.x != mw.x || dm.y != mw.y || dm.state != mw.state || dm.chew != mw.chew) {
					t.Fatalf("tick %d: decoded mouth %+v, server %+v", a.tick, dm, mw)
				}
				if ok {
					delete(got, mw.mouth.ID)
				}
			}
			if len(got) != 0 {
				t.Fatalf("tick %d: decoded mouths not on the server: %v", a.tick, got)
			}
			compared++
		}
	}
	if compared < 400 {
		t.Fatalf("only %d snapshots compared", compared)
	}
	if len(gens)*3 > snaps {
		t.Fatalf("mouth generation changed in %d of %d snapshots; expected most to skip", len(gens), snaps)
	}
	t.Logf("snapshots=%d mouth generations=%d", snaps, len(gens))
}
