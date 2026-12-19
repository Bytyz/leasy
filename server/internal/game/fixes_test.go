package game

import (
	"math"
	"sync"
	"testing"
	"time"

	"leasy/server/internal/protocol"
)

// ---- helpers ----

type recordingSink struct {
	mu      sync.Mutex
	results []GameResult
}

func (r *recordingSink) RecordGame(g GameResult) {
	r.mu.Lock()
	r.results = append(r.results, g)
	r.mu.Unlock()
}

// flakyConn refuses the next `fail` sends.
type flakyConn struct {
	fakeConn
	fail int
}

func (c *flakyConn) TrySend(msg []byte) bool {
	if c.fail > 0 {
		c.fail--
		return false
	}
	return c.fakeConn.TrySend(msg)
}

type decodedSnake struct {
	id       uint32
	flags    uint16
	name     string
	identity bool
	emote    uint8
	hasEmote bool
	points   int
}

type decodedOrb struct {
	id  uint32
	x   uint16
	y   uint16
	typ uint8
	vx  float64
	vy  float64
}

type decodedSnapshot struct {
	flags             uint8
	rank              uint16
	total             uint16
	realPlayers       uint16
	bonusRemaining    float32
	invisRemaining    float32
	zoomRemaining     float32
	antiZoomRemaining float32
	invertRemaining   float32
	magnetRemaining   float32
	snakes            []decodedSnake
	adds              []uint32
	addValues         map[uint32]uint16
	removes           []uint32
	updates           []foodRef
	orbs              []decodedOrb
	orbTotal          uint16
}

func decodeSnapshot(t *testing.T, msg []byte) decodedSnapshot {
	t.Helper()
	if len(msg) == 0 || msg[0] != protocol.MsgSnapshot {
		t.Fatalf("not a snapshot: %v", msg[:min(len(msg), 4)])
	}
	r := &protocol.Reader{B: msg, Off: 1}
	r.U32()
	r.U32()
	r.F32()
	timerMask := r.U8()
	var timers [8]float32
	for i := range timers {
		if timerMask&(1<<uint(i)) != 0 {
			timers[i] = r.F32()
		}
	}
	var out decodedSnapshot
	out.bonusRemaining = timers[2]
	out.invisRemaining = timers[3]
	out.zoomRemaining = timers[4]
	out.antiZoomRemaining = timers[5]
	out.invertRemaining = timers[6]
	out.magnetRemaining = timers[7]
	out.rank = r.U16()
	out.total = r.U16()
	out.realPlayers = r.U16()
	out.flags = r.U8()
	n := int(r.U16())
	for i := 0; i < n; i++ {
		var s decodedSnake
		s.id = r.U32()
		s.flags = r.U16()
		if s.flags&protocol.FlagIdentity != 0 {
			s.identity = true
			r.U8()
			s.name = r.Str()
		}
		if s.flags&protocol.FlagEmote != 0 {
			s.hasEmote = true
			s.emote = r.U8()
		}
		r.F32()
		hx := r.U16()
		hy := r.U16()
		r.U16() // angle
		s.points = int(r.Uvarint())
		prevX, prevY := int32(hx), int32(hy)
		for p := 0; p < s.points; p++ {
			prevX += r.SignedVarint()
			prevY += r.SignedVarint()
		}
		out.snakes = append(out.snakes, s)
	}
	adds := int(r.U16())
	out.addValues = make(map[uint32]uint16, adds)
	prevFoodID := uint32(0)
	for i := 0; i < adds; i++ {
		prevFoodID += uint32(r.Uvarint())
		id := prevFoodID
		out.adds = append(out.adds, id)
		r.U16()
		r.U16()
		r.U8()
		out.addValues[id] = uint16(r.Uvarint())
	}
	rem := int(r.U16())
	prevFoodID = 0
	for i := 0; i < rem; i++ {
		prevFoodID += uint32(r.Uvarint())
		out.removes = append(out.removes, prevFoodID)
	}
	ups := int(r.U16())
	for i := 0; i < ups; i++ {
		out.updates = append(out.updates, foodRef{id: r.U32(), value: r.U16()})
	}
	orbCount := int(r.U16())
	for i := 0; i < orbCount; i++ {
		o := decodedOrb{id: r.U32(), x: r.U16(), y: r.U16(), typ: r.U8()}
		angle := protocol.DequantizeAngle(r.U16())
		speed := float64(r.U8()) / 255 * orbSpeedMax
		o.vx = math.Cos(angle) * speed
		o.vy = math.Sin(angle) * speed
		out.orbs = append(out.orbs, o)
	}
	out.orbTotal = r.U16()
	if r.Remaining() != 0 {
		t.Fatalf("snapshot has %d trailing bytes", r.Remaining())
	}
	return out
}

func lastSnapshot(t *testing.T, c *fakeConn) decodedSnapshot {
	t.Helper()
	for i := len(c.msgs) - 1; i >= 0; i-- {
		if c.msgs[i][0] == protocol.MsgSnapshot {
			return decodeSnapshot(t, c.msgs[i])
		}
	}
	t.Fatal("no snapshot received")
	return decodedSnapshot{}
}

func joinPlayer(a *Arena, id, profile uint32, conn Conn) *Player {
	a.handleJoin(Event{Type: EventJoin, ID: id, ProfileID: profile, Name: "p", Conn: conn, Input: &InputSlot{}})
	return a.players[id]
}

// ---- S1 / L9: food magnet ----

func TestEatRejectsPelletsOffTheHeadPath(t *testing.T) {
	a := NewArena(testConfig(), nil)
	p := joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	// Run a few ticks so the trail has real history.
	for i := 0; i < 10; i++ {
		a.step()
	}
	if !p.Alive {
		t.Fatal("player died during warm-up")
	}
	a.sendSnapshot(p) // refresh food subscriptions around the new position
	side := Vec2{X: -math.Sin(s.Angle), Y: math.Cos(s.Angle)}

	// 60 units to the side: far outside the mouth, accepted by the old +120
	// tolerance, must be rejected now.
	off := a.spawnFood(Vec2{X: s.Head.X + side.X*60, Y: s.Head.Y + side.Y*60}, 1, 0, FoodAmbient)
	a.sendSnapshot(p)
	before := s.Mass
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: off.ID})
	if !off.Alive || s.Mass != before {
		t.Fatal("pellet 60 units off the head path was eaten (magnet)")
	}

	// On the path the head travelled 3 ticks ago: accepted (lag tolerance).
	n := len(s.Trail)
	past := s.Trail[n-4]
	behind := a.spawnFood(past, 1, 0, FoodAmbient)
	a.sendSnapshot(p)
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: behind.ID})
	if behind.Alive {
		t.Fatal("pellet on the recent head path was rejected")
	}
}

func TestEatRateLimited(t *testing.T) {
	a := NewArena(testConfig(), nil)
	p := joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	accepted := 0
	for i := 0; i < 200; i++ {
		f := a.spawnFood(s.Head, 0.1, 0, FoodBoost)
		if f == nil {
			t.Fatal("spawn failed")
		}
		a.sendSnapshot(p)
		a.handleEat(Event{Type: EventEat, ID: 1, FoodID: f.ID})
		if !f.Alive {
			accepted++
		}
	}
	if limit := int(a.cfg.EatRatePerSec); accepted > limit {
		t.Fatalf("accepted %d eat requests in one tick, limit %d", accepted, limit)
	}
}

func TestFoodIsCollectedOnVisualContactInOnePass(t *testing.T) {
	a := NewArena(testConfig(), nil)
	joinPlayer(a, 1, 0, &fakeConn{})
	s := a.snakes[1]
	r := s.Radius(a.cfg)
	const value = 5.0 // largest corpse chunk: visual radius 25
	foodR := foodRadiusForValue(value)
	if foodR != 25 {
		t.Fatalf("max food radius = %v, want 25", foodR)
	}
	// Head contour just grazes the pellet's visual edge.
	dist := r + foodR - 0.5
	f := a.spawnFood(Vec2{X: s.Head.X + dist, Y: s.Head.Y}, value, 0, FoodAmbient)
	if f == nil {
		t.Fatal("food not spawned")
	}
	a.eatFood()
	if f.Alive {
		t.Fatal("pellet touched by the head contour was not eaten in one pass")
	}
}

func TestSnapshotRankAndTotalIncludeBots(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	joinPlayer(a, 2, 0, &fakeConn{})
	bot := a.newSnake(900, "bot", 0, true, Vec2{X: 500}, 0, 200)
	a.addSnake(bot)
	a.snakes[1].Mass = 30
	a.snakes[2].Mass = 100
	bot.Mass = 200
	a.updateRanks()
	a.sendSnapshot(a.players[1])
	snap := lastSnapshot(t, conn)
	if snap.rank != 3 || snap.total != 3 {
		t.Fatalf("viewer rank/total = %d/%d, want 3/3", snap.rank, snap.total)
	}
	if snap.realPlayers != 2 {
		t.Fatalf("snapshot real players = %d, want 2 (bot excluded)", snap.realPlayers)
	}
}

func TestRankRefreshesEverySecond(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 0, conn)
	joinPlayer(a, 2, 0, &fakeConn{})
	a.snakes[1].Mass = 100
	a.snakes[2].Mass = 50
	a.updateRanks()
	if a.snakes[1].Rank != 1 || a.snakes[2].Rank != 2 {
		t.Fatalf("initial ranks = %d/%d, want 1/2", a.snakes[1].Rank, a.snakes[2].Rank)
	}
	// Masses swap, but cached ranks must not change before the 1-second tick.
	a.snakes[1].Mass = 10
	a.snakes[2].Mass = 500
	a.tick = 1
	a.step() // tick 2
	if a.snakes[1].Rank != 1 || a.snakes[2].Rank != 2 {
		t.Fatalf("ranks updated before 1s interval: %d/%d", a.snakes[1].Rank, a.snakes[2].Rank)
	}
	a.tick = uint64(a.cfg.TickRate*rankUpdateSeconds) - 1
	a.step() // tick 30 = 1s
	if a.snakes[1].Rank != 2 || a.snakes[2].Rank != 1 {
		t.Fatalf("ranks after 1s = %d/%d, want 2/1", a.snakes[1].Rank, a.snakes[2].Rank)
	}
	a.sendSnapshot(a.players[1])
	snap := lastSnapshot(t, conn)
	if snap.rank != 2 || snap.total != 2 {
		t.Fatalf("snapshot rank/total = %d/%d, want 2/2", snap.rank, snap.total)
	}
}

func TestEmoteSnapshotRateLimitAndExpiry(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 3, 0, conn)
	a.tick = 10
	selfEmote := func() (decodedSnake, bool) {
		a.sendSnapshot(p)
		snap := lastSnapshot(t, conn)
		for _, s := range snap.snakes {
			if s.id == 3 {
				return s, true
			}
		}
		return decodedSnake{}, false
	}

	a.handleEmote(Event{Type: EventEmote, ID: 3, Emote: 7})
	s, ok := selfEmote()
	if !ok || !s.hasEmote || s.emote != 7 || s.flags&protocol.FlagEmote == 0 {
		t.Fatalf("emote not in snapshot: %+v", s)
	}

	// Immediate second emote is rate-limited and cannot replace the active one.
	a.handleEmote(Event{Type: EventEmote, ID: 3, Emote: 2})
	s, _ = selfEmote()
	if s.emote != 7 {
		t.Fatalf("rate-limited emote changed id to %d", s.emote)
	}

	// After cooldown an out-of-range id is ignored.
	a.tick += a.cfg.secondsToTicks(emoteCooldownSeconds) + 1
	a.handleEmote(Event{Type: EventEmote, ID: 3, Emote: 12})
	s, _ = selfEmote()
	if s.emote != 7 {
		t.Fatalf("invalid emote changed id to %d", s.emote)
	}

	// After the display duration the flag disappears from the snapshot.
	a.tick += a.cfg.secondsToTicks(emoteDurationSeconds) + 1
	s, _ = selfEmote()
	if s.hasEmote || s.flags&protocol.FlagEmote != 0 {
		t.Fatalf("expired emote still sent: %+v", s)
	}
}

// ---- L3 / S6: duplicate token must not kick the live session ----

func TestDuplicateJoinDoesNotKickLiveSession(t *testing.T) {
	a := NewArena(testConfig(), nil)
	first := &fakeConn{}
	joinPlayer(a, 5, 0, first)
	dup := &fakeConn{}
	a.handleJoin(Event{Type: EventJoin, ID: 5, Name: "dup", Conn: dup, Input: &InputSlot{}})
	if !dup.closed {
		t.Fatal("duplicate connection was not rejected")
	}
	// The rejected socket reports its close; it must be ignored.
	a.PostLeave(5, dup)
	a.processLeaves()
	if p := a.players[5]; p == nil || p.Conn != first || a.snakes[5] == nil {
		t.Fatal("duplicate token kicked the original session")
	}
}

// ---- L1 / S9: leaving is not a way out ----

func TestLeaveKeepsSnakeForGraceThenDies(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	sink := &recordingSink{}
	a.SetStatsSink(sink)
	conn := &fakeConn{}
	joinPlayer(a, 9, 42, conn)
	a.snakes[9].Mass = 200
	a.PostLeave(9, conn)
	a.step()
	if a.snakes[9] == nil {
		t.Fatal("snake vanished immediately on disconnect")
	}
	foodBefore := a.foodAlive
	grace := int(cfg.secondsToTicks(cfg.DisconnectGrace))
	for i := 0; i < grace+2 && a.snakes[9] != nil; i++ {
		a.step()
	}
	if a.snakes[9] != nil {
		t.Fatal("disconnected snake still alive after grace period")
	}
	if a.players[9] != nil {
		t.Fatal("disconnected player not dropped after death")
	}
	if a.foodAlive <= foodBefore {
		t.Fatal("no corpse food from the disconnected snake")
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.results) != 1 || sink.results[0].ProfileID != 42 || sink.results[0].Score == 0 {
		t.Fatalf("game result not recorded: %+v", sink.results)
	}
}

func TestReconnectResumesSnake(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	joinPlayer(a, 1, 7, conn)
	s := a.snakes[1]
	s.Mass = 321
	a.PostLeave(1, conn)
	a.step()
	head := s.Head

	next := &fakeConn{}
	joinPlayer(a, 2, 7, next)
	if a.snakes[2] != s || a.snakes[1] != nil {
		t.Fatal("snake not resumed under the new ID")
	}
	if s.Mass != 321 || s.Head != head {
		t.Fatal("resumed snake lost its state")
	}
	snap := lastSnapshot(t, next)
	if len(snap.snakes) == 0 || snap.snakes[0].id != 2 || !snap.snakes[0].identity {
		t.Fatalf("resumed snapshot self record = %+v", snap.snakes)
	}
	if a.resumes != 1 {
		t.Fatalf("resumes = %d", a.resumes)
	}
}

// ---- S5 / L4: arena must never block on its own queue ----

type leavingConn struct {
	fakeConn
	a  *Arena
	id uint32
}

func (c *leavingConn) Close() {
	c.fakeConn.Close()
	c.a.PostLeave(c.id, c) // what transport.Session does
}

func TestCloseFromArenaNeverBlocks(t *testing.T) {
	a := NewArena(testConfig(), nil)
	for len(a.events) < cap(a.events) {
		a.events <- Event{Type: EventStop, ID: 999}
	}
	conn := &leavingConn{a: a, id: 3}
	joinPlayer(a, 3, 0, conn)
	start := time.Now()
	a.players[3].Alive = false
	a.players[3].DiedAt = 0
	a.tick = a.cfg.secondsToTicks(a.cfg.IdleKick) + 1
	a.kickIdle() // closes the connection from the arena goroutine
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("closing from the arena blocked for %v", d)
	}
	if !conn.closed || a.players[3] != nil {
		t.Fatal("idle player was not kicked")
	}
}

func TestInputSlotAppliesLatestOnly(t *testing.T) {
	a := NewArena(testConfig(), nil)
	p := joinPlayer(a, 1, 0, &fakeConn{})
	p.Input.Store(5, QuantizeInputAngle(1.0), true)
	a.applyInputs()
	if math.Abs(p.InputAngle-1.0) > 1e-3 || !p.InputBoost || p.LastSeq != 5 {
		t.Fatalf("input not applied: %v %v %d", p.InputAngle, p.InputBoost, p.LastSeq)
	}
	p.Input.Store(4, QuantizeInputAngle(2.0), false) // stale
	a.applyInputs()
	if math.Abs(p.InputAngle-1.0) > 1e-3 {
		t.Fatal("stale input applied")
	}
}

// ---- L8: idle dead players free their slot ----

func TestIdleDeadPlayerKicked(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	p.Alive = false
	a.removeSnake(1)
	p.DiedAt = a.tick
	a.tick += a.cfg.secondsToTicks(a.cfg.IdleKick) - 1
	a.kickIdle()
	if a.players[1] == nil {
		t.Fatal("kicked too early")
	}
	a.tick += 2
	a.kickIdle()
	if a.players[1] != nil || !conn.closed {
		t.Fatal("idle dead player still holds a slot")
	}
	if got := a.targetArenaRadius(); got != a.cfg.ArenaRadius*arenaMinRadiusRatio {
		t.Fatalf("radius target counts non-playing players: %v", got)
	}
}

// ---- L2: no invisible snakes nearby ----

func TestAllSnakesInDangerRadiusAreSent(t *testing.T) {
	cfg := testConfig()
	cfg.MaxVisibleSnakes = 10
	cfg.SnapshotBudget = 512 // tiny budget: only danger-zone snakes may pass it
	a := NewArena(cfg, nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	self := a.snakes[1]
	const ring = 30
	for i := 0; i < ring; i++ {
		ang := float64(i) / ring * 2 * math.Pi
		pos := Vec2{X: self.Head.X + math.Cos(ang)*400, Y: self.Head.Y + math.Sin(ang)*400}
		a.addSnake(a.newSnake(uint32(100+i), "n", 0, true, pos, ang, 30))
	}
	far := Vec2{X: self.Head.X + 1100, Y: self.Head.Y}
	a.addSnake(a.newSnake(500, "far", 0, true, far, 0, 30))
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	seen := map[uint32]bool{}
	for _, s := range snap.snakes {
		seen[s.id] = true
	}
	for i := 0; i < ring; i++ {
		if !seen[uint32(100+i)] {
			t.Fatalf("snake %d inside the danger radius was not sent (%d snakes sent)", 100+i, len(snap.snakes))
		}
	}
	if seen[500] {
		t.Fatal("far snake should have been cut by cap/budget")
	}
}

func TestIdentitySentOnceAndOnChange(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	self := a.snakes[1]
	other := a.newSnake(200, "Other", 3, true, Vec2{X: self.Head.X + 300, Y: self.Head.Y}, 0, 30)
	a.addSnake(other)
	a.sendSnapshot(p)
	first := lastSnapshot(t, conn)
	a.sendSnapshot(p)
	second := lastSnapshot(t, conn)
	find := func(s decodedSnapshot, id uint32) decodedSnake {
		for _, x := range s.snakes {
			if x.id == id {
				return x
			}
		}
		t.Fatalf("snake %d missing", id)
		return decodedSnake{}
	}
	if o := find(first, 200); !o.identity || o.name != "Other" {
		t.Fatal("first sighting must carry the identity")
	}
	if find(second, 200).identity {
		t.Fatal("identity resent although unchanged")
	}
	other.ident = a.nextIdent() // e.g. respawn with a new skin
	a.sendSnapshot(p)
	if !find(lastSnapshot(t, conn), 200).identity {
		t.Fatal("changed identity not resent")
	}
}

// ---- food sync correctness (cells + versions + resync) ----

func TestFoodSyncMatchesWorldAndRecoversFromDrops(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &flakyConn{}
	p := joinPlayer(a, 1, 0, conn)
	client := map[uint32]bool{}
	apply := func() {
		for _, msg := range conn.msgs {
			if msg[0] != protocol.MsgSnapshot {
				continue
			}
			snap := decodeSnapshot(t, msg)
			if snap.flags&protocol.SnapFoodReset != 0 {
				clear(client)
			}
			for _, id := range snap.removes {
				if !client[id] {
					t.Fatalf("remove of unknown pellet %d", id)
				}
				delete(client, id)
			}
			for _, id := range snap.adds {
				if client[id] {
					t.Fatalf("duplicate add of pellet %d", id)
				}
				client[id] = true
			}
		}
		conn.msgs = conn.msgs[:0]
	}
	for tick := 0; tick < 300; tick++ {
		if tick == 100 || tick == 101 || tick == 200 {
			conn.fail = 1 // lose a snapshot to backpressure
		}
		p.Input.Store(uint32(tick+1), QuantizeInputAngle(float64(tick)*0.02), tick%40 < 10)
		a.step()
		apply()
		if !p.Alive {
			a.handleRespawn(Event{Type: EventRespawn, ID: 1})
			apply()
		}
	}
	a.sendSnapshot(p)
	apply()
	self := a.snakes[1]
	if self == nil {
		t.Skip("player dead at the end")
	}
	// Every pellet in a subscribed cell must be known, and nothing else.
	want := map[uint32]bool{}
	for idx := range p.foodSubs {
		for _, f := range a.foodGrid.cells[idx].foods {
			want[f.ID] = true
		}
	}
	if len(want) != len(client) {
		t.Fatalf("client knows %d pellets, server view has %d", len(client), len(want))
	}
	for id := range want {
		if !client[id] {
			t.Fatalf("client misses pellet %d", id)
		}
	}
	if a.foodResyncs == 0 {
		t.Fatal("dropped snapshots did not trigger a resync")
	}
}

// ---- P1: parallel snapshot encoding is race free (run with -race) ----

func TestParallelSnapshotsManyPlayers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPlayers = 400
	cfg.ArenaRadius = 4000
	a := NewArena(cfg, nil)
	conns := make([]*fakeConn, 300)
	for i := range conns {
		conns[i] = &fakeConn{}
		joinPlayer(a, uint32(i+1), 0, conns[i])
	}
	for tick := 0; tick < 12; tick++ {
		for i := range conns {
			if p := a.players[uint32(i+1)]; p != nil {
				p.Input.Store(uint32(tick+1), QuantizeInputAngle(float64(i)), false)
			}
		}
		a.step()
	}
	if a.snapshotsSent < 300*3 {
		t.Fatalf("snapshots sent = %d", a.snapshotsSent)
	}
	for i, c := range conns {
		for _, m := range c.msgs {
			if m[0] == protocol.MsgSnapshot {
				decodeSnapshot(t, m)
			}
		}
		_ = i
	}
}

// ---- L5: deaths are only announced to viewers that could see them ----

func TestRemoteDeathOnlyToNearbyViewers(t *testing.T) {
	a := NewArena(testConfig(), nil)
	nearConn, farConn := &fakeConn{}, &fakeConn{}
	joinPlayer(a, 1, 0, nearConn)
	joinPlayer(a, 2, 0, farConn)
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	a.snakes[2].Head = Vec2{X: 0, Y: 1900}
	for _, s := range []*Snake{a.snakes[1], a.snakes[2]} {
		for i := range s.Segments {
			s.Segments[i] = s.Head
		}
	}
	victim := a.newSnake(300, "v", 0, true, Vec2{X: 100, Y: 0}, 0, 30)
	a.addSnake(victim)
	a.deaths[300] = 0
	a.applyDeaths()
	count := func(c *fakeConn) int {
		n := 0
		for _, m := range c.msgs {
			if m[0] == protocol.MsgRemoteDeath {
				n++
			}
		}
		return n
	}
	if count(nearConn) != 1 || count(farConn) != 0 {
		t.Fatalf("remote death near=%d far=%d, want 1/0", count(nearConn), count(farConn))
	}
}

// ---- L6: killer is the deepest contact, deterministically ----

func TestKillerIsDeepestContact(t *testing.T) {
	a := NewArena(testConfig(), nil)
	victim := a.newSnake(1, "v", 0, false, Vec2{}, 0, 30)
	shallow := a.newSnake(2, "shallow", 0, false, Vec2{X: 0, Y: 22}, 0, 30)
	deep := a.newSnake(3, "deep", 0, false, Vec2{X: 0, Y: -12}, 0, 30)
	for _, s := range []*Snake{victim, shallow, deep} {
		s.ProtectUntil = 0
	}
	// Bodies only: move the other heads far away along their bodies.
	shallow.Head = Vec2{X: -400, Y: 22}
	deep.Head = Vec2{X: -400, Y: -12}
	for i := range shallow.Segments {
		shallow.Segments[i] = Vec2{X: 60 - float64(i)*8, Y: 22}
		deep.Segments[i] = Vec2{X: 60 - float64(i)*8, Y: -12}
	}
	shallow.Segments[0], deep.Segments[0] = shallow.Head, deep.Head
	a.snakes = map[uint32]*Snake{1: victim, 2: shallow, 3: deep}
	a.rebuildOrder()
	a.segGrid.reset()
	for _, s := range a.order {
		a.indexSnake(s)
	}
	a.tick = 1
	a.detectCollisions()
	if k, ok := a.deaths[1]; !ok || k != 3 {
		t.Fatalf("killer = %d (dead=%v), want deepest contact 3", k, ok)
	}
}

func TestWallShrinkNeverOutrunsSnakes(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 100000 // 1%/s would be 1000 u/s, far faster than snakes
	a := NewArena(cfg, nil)
	a.arenaRadius = cfg.ArenaRadius
	before := a.arenaRadius
	a.updateArenaRadius(1)
	if shrink := before - a.arenaRadius; shrink > cfg.BaseSpeed*0.5 {
		t.Fatalf("wall closed in by %v per second, base speed %v", shrink, cfg.BaseSpeed)
	}
}

func TestCorpseFoodNotLostAtAmbientCap(t *testing.T) {
	a := NewArena(testConfig(), nil)
	for a.spawnFood(a.randomFoodPos(), 1, 0, FoodAmbient) != nil {
	}
	s := a.newSnake(1, "big", 0, false, Vec2{}, 0, 400)
	before := a.foodAlive
	a.spawnCorpseFood(s)
	if a.foodAlive == before {
		t.Fatal("corpse food dropped because ambient food reached its cap")
	}
}
