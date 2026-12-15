package game

import (
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"testing"

	"leasy/server/internal/protocol"
)

func testConfig() Config {
	c := DefaultConfig()
	c.MaxPlayers = 100
	c.Bots = 0
	c.ArenaRadius = 2000
	c.Seed = 42
	return c
}

func TestConfigValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	c := DefaultConfig()
	c.TickRate = 0
	if err := c.Validate(); err == nil {
		t.Fatal("expected error")
	}
}

func TestArenaStep(t *testing.T) {
	a := NewArena(testConfig(), nil)
	before := a.tick
	a.step()
	if a.tick != before+1 {
		t.Fatalf("tick = %d", a.tick)
	}
	if a.foodAlive == 0 {
		t.Fatal("arena has no food")
	}
}

func TestTurnToward(t *testing.T) {
	got := turnToward(0, math.Pi, 0.5)
	if math.Abs(math.Abs(angleDelta(0, got))-0.5) > 1e-9 {
		t.Fatalf("turn = %v", got)
	}
	got = turnToward(0, -0.2, 1)
	if math.Abs(angleDelta(0, got)-(-0.2)) > 1e-9 {
		t.Fatalf("turn = %v", got)
	}
}

type fakeConn struct {
	closed bool
	sent   int
	msgs   [][]byte
}

func (c *fakeConn) TrySend(msg []byte) bool {
	c.sent++
	c.msgs = append(c.msgs, append([]byte(nil), msg...))
	return true
}
func (c *fakeConn) Close() { c.closed = true }

func TestArenaRadiusScaling(t *testing.T) {
	c := testConfig()
	c.MaxPlayers = 1000
	c.Bots = 0
	c.ArenaRadius = 2000
	a := NewArena(c, nil)

	if math.Abs(a.arenaRadius-1000) > 1e-9 {
		t.Fatalf("initial radius = %v, want 1000", a.arenaRadius)
	}
	if got := a.targetArenaRadius(); math.Abs(got-1000) > 1e-9 {
		t.Fatalf("empty target = %v, want 1000", got)
	}
	if a.foodTarget != a.foodTargetForRadius(a.arenaRadius, 0) {
		t.Fatalf("food target = %d, want %d", a.foodTarget, a.foodTargetForRadius(a.arenaRadius, 0))
	}

	for i := 1; i <= 150; i++ {
		a.players[uint32(i)] = &Player{ID: uint32(i), Alive: true}
	}
	if got := a.targetArenaRadius(); math.Abs(got-1000) > 1e-9 {
		t.Fatalf("150 online target = %v, want 50%% of radius (1000)", got)
	}
	for i := 151; i <= 575; i++ {
		a.players[uint32(i)] = &Player{ID: uint32(i), Alive: true}
	}
	if got := a.targetArenaRadius(); math.Abs(got-1700) > 1e-9 {
		t.Fatalf("575 online target = %v, want 1700", got)
	}
	for i := 576; i <= 1000; i++ {
		a.players[uint32(i)] = &Player{ID: uint32(i), Alive: true}
	}
	if got := a.targetArenaRadius(); math.Abs(got-2400) > 1e-9 {
		t.Fatalf("1000 online target = %v, want 120%% of radius (2400)", got)
	}
	a.players[1001] = &Player{ID: 1001, Alive: true}
	if got := a.targetArenaRadius(); math.Abs(got-2400) > 1e-9 {
		t.Fatalf("over-capacity target = %v, want 2400", got)
	}
	delete(a.players, 1001)

	// Growth step is 10% of configured radius per second.
	a.arenaRadius = 1000
	a.updateArenaRadius(1.0)
	if math.Abs(a.arenaRadius-1200) > 1e-9 {
		t.Fatalf("radius after growth = %v, want 1200", a.arenaRadius)
	}
	for i := 0; i < 10; i++ {
		a.updateArenaRadius(1.0)
	}
	if math.Abs(a.arenaRadius-2400) > 1e-9 {
		t.Fatalf("radius at full online = %v, want 2400", a.arenaRadius)
	}

	for i := 1; i <= 1000; i++ {
		delete(a.players, uint32(i))
	}
	a.updateArenaRadius(1.0) // shrinks by 1% of configured radius per second
	if math.Abs(a.arenaRadius-2380) > 1e-9 {
		t.Fatalf("radius after shrink = %v, want 2380", a.arenaRadius)
	}
	for i := 0; i < 70; i++ {
		a.updateArenaRadius(1.0)
	}
	if math.Abs(a.arenaRadius-1000) > 1e-9 {
		t.Fatalf("radius after full shrink = %v, want 1000", a.arenaRadius)
	}
}

func TestFoodTargetGrowsWithOnline(t *testing.T) {
	a := NewArena(testConfig(), nil)
	base := a.foodTargetForRadius(a.arenaRadius, 0)
	if base < 200 {
		t.Fatalf("base food target = %d, want >= 200", base)
	}
	prev := base
	for _, online := range []int{1, 10, 50, 100} {
		got := a.foodTargetForRadius(a.arenaRadius, online)
		if want := base + online*foodPerOnlinePlayer; got != want {
			t.Fatalf("food target for %d online = %d, want %d", online, got, want)
		}
		if got <= prev {
			t.Fatalf("food target did not grow with online at %d", online)
		}
		prev = got
	}
	// Online above MaxPlayers is clamped just like the arena radius.
	if got, want := a.foodTargetForRadius(a.arenaRadius, 500), base+100*foodPerOnlinePlayer; got != want {
		t.Fatalf("over-capacity food target = %d, want %d", got, want)
	}
}

func TestSimplifyBodyPreservesBends(t *testing.T) {
	straight := make([]Vec2, 100)
	for i := range straight {
		straight[i] = Vec2{X: float64(i) * 10, Y: 0}
	}
	_, idx := simplifyBodyIndices(straight, 88, 1.0, nil, nil)
	if len(idx) != 1 || idx[0] != len(straight)-1 {
		t.Fatalf("straight body indices = %v, want only the tail", idx)
	}

	curve := make([]Vec2, 100)
	for i := range curve {
		ang := float64(i) / float64(len(curve)-1) * 1.5
		curve[i] = Vec2{X: 500 * math.Cos(ang), Y: 500 * math.Sin(ang)}
	}
	_, idx = simplifyBodyIndices(curve, 88, 1.0, nil, nil)
	if len(idx) <= 2 || len(idx) > 88 {
		t.Fatalf("curved body indices = %d, want 3..88", len(idx))
	}
	if idx[len(idx)-1] != len(curve)-1 {
		t.Fatalf("tail index = %d, want %d", idx[len(idx)-1], len(curve)-1)
	}
	// Every dense spine point must stay within tolerance of the simplified
	// polyline (head + selected indices).
	pts := []Vec2{curve[0]}
	for _, id := range idx {
		pts = append(pts, curve[id])
	}
	for _, p := range curve {
		minDist := math.MaxFloat64
		for j := 1; j < len(pts); j++ {
			d := pointSegmentDistance(p.X, p.Y, pts[j-1].X, pts[j-1].Y, pts[j].X, pts[j].Y)
			if d < minDist {
				minDist = d
			}
		}
		if minDist > 1.0+1e-6 {
			t.Fatalf("simplified outline deviates by %v, tolerance 1.0", minDist)
		}
	}

	// A tight point cap must still be respected.
	_, idx = simplifyBodyIndices(curve, 8, 0.01, nil, nil)
	if len(idx) == 0 || len(idx) > 8 {
		t.Fatalf("capped curved body indices = %d, want 1..8", len(idx))
	}
	if idx[len(idx)-1] != len(curve)-1 {
		t.Fatalf("capped tail index = %d, want %d", idx[len(idx)-1], len(curve)-1)
	}
}

func TestHeadOnCollisionHasSingleWinner(t *testing.T) {
	cases := []struct {
		name     string
		mass1    float64
		mass2    float64
		winnerID uint32
	}{
		{name: "heavier first snake wins", mass1: 200, mass2: 30, winnerID: 1},
		{name: "heavier second snake wins", mass1: 30, mass2: 200, winnerID: 2},
		{name: "equal mass tie broken by lower id", mass1: 30, mass2: 30, winnerID: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := NewArena(testConfig(), nil)
			s1 := a.newSnake(1, "One", 0, false, Vec2{X: -1, Y: 0}, 0, tc.mass1)
			s2 := a.newSnake(2, "Two", 1, false, Vec2{X: 1, Y: 0}, math.Pi, tc.mass2)
			s1.Head = Vec2{X: -1, Y: 0}
			s2.Head = Vec2{X: 1, Y: 0}
			s1.Segments[0] = s1.Head
			s2.Segments[0] = s2.Head
			s1.ProtectUntil, s2.ProtectUntil = 0, 0
			conn1, conn2 := &fakeConn{}, &fakeConn{}
			a.snakes = map[uint32]*Snake{1: s1, 2: s2}
			a.players = map[uint32]*Player{
				1: {ID: 1, Name: "One", Conn: conn1, Alive: true},
				2: {ID: 2, Name: "Two", Conn: conn2, Alive: true},
			}
			a.rebuildOrder()
			a.segGrid.reset()
			a.indexSnake(s1)
			a.indexSnake(s2)

			a.tick = 1
			a.detectCollisions()
			a.applyDeaths()

			loserID := uint32(3) - tc.winnerID
			if len(a.snakes) != 1 || a.snakes[tc.winnerID] == nil {
				t.Fatalf("alive snakes = %d, want only winner %d", len(a.snakes), tc.winnerID)
			}
			if a.players[loserID].Alive {
				t.Fatalf("loser %d is still alive", loserID)
			}
			loserConn := conn1
			winnerConn := conn2
			if loserID == 2 {
				loserConn, winnerConn = conn2, conn1
			}

			wantName := "One"
			if tc.winnerID == 2 {
				wantName = "Two"
			}
			var killerID uint32
			sawDeath := false
			for _, msg := range loserConn.msgs {
				if len(msg) > 19 && msg[0] == protocol.MsgDeath {
					sawDeath = true
					killerID = binary.LittleEndian.Uint32(msg[5:9])
					nameLen := int(msg[18])
					if 19+nameLen > len(msg) {
						t.Fatalf("truncated killer name in death message")
					}
					if name := string(msg[19 : 19+nameLen]); name != wantName {
						t.Fatalf("killer name = %q, want %q", name, wantName)
					}
				}
			}
			if !sawDeath || killerID != tc.winnerID {
				t.Fatalf("loser death killer = %d (saw=%v), want %d", killerID, sawDeath, tc.winnerID)
			}

			sawPop := false
			for _, msg := range winnerConn.msgs {
				if len(msg) >= 5 && msg[0] == protocol.MsgRemoteDeath {
					sawPop = true
					if id := binary.LittleEndian.Uint32(msg[1:5]); id != loserID {
						t.Fatalf("remote death id = %d, want %d", id, loserID)
					}
				}
			}
			if !sawPop {
				t.Fatal("winner did not receive RemoteDeath pop notification")
			}
		})
	}
}

func TestBotsSeekFood(t *testing.T) {
	for _, difficulty := range []BotDifficulty{BotMedium, BotSmart, BotPro} {
		a := NewArena(testConfig(), nil)
		// Clear random ambient food so only the test pellet remains.
		a.foods = nil
		a.foodByID = make(map[uint32]*Food)
		a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
		a.foodAlive, a.ambientAlive = 0, 0
		if a.spawnFood(Vec2{X: 300, Y: 0}, 5, 0, FoodAmbient) == nil {
			t.Fatal("failed to spawn test food")
		}
		s := &Snake{ID: 1, Name: "bot", Head: Vec2{X: 0, Y: 0}, Angle: 0, TargetAngle: 0, Mass: a.cfg.StartMass}
		b := &Bot{ID: 1, Difficulty: difficulty}
		a.snakes = map[uint32]*Snake{1: s}
		a.bots = map[uint32]*Bot{1: b}
		a.botList = []*Bot{b}

		a.updateBots()

		if math.Abs(angleDelta(s.TargetAngle, 0)) > 1e-6 {
			t.Fatalf("%s bot target angle = %v, want 0 (toward food)", difficulty, s.TargetAngle)
		}
	}
}

func TestBotsPrioritizeNearbyLargeFood(t *testing.T) {
	for _, difficulty := range []BotDifficulty{BotMedium, BotSmart, BotPro} {
		a := NewArena(testConfig(), nil)
		a.foods = nil
		a.foodByID = make(map[uint32]*Food)
		a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
		a.foodAlive, a.ambientAlive = 0, 0
		if a.spawnFood(Vec2{X: 150, Y: 0}, 0.1, 0, FoodAmbient) == nil {
			t.Fatal("failed to spawn small food")
		}
		if a.spawnFood(Vec2{X: 300, Y: 150}, 1.0, 0, FoodCorpse) == nil {
			t.Fatal("failed to spawn large food")
		}
		s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 40)
		b := &Bot{ID: 1, Difficulty: difficulty}
		a.snakes = map[uint32]*Snake{1: s}
		a.bots = map[uint32]*Bot{1: b}
		a.botList = []*Bot{b}
		a.updateBots()
		want := math.Atan2(150, 300)
		if math.Abs(angleDelta(b.WantAngle, want)) > 1e-6 {
			t.Fatalf("%s bot target angle = %v, want toward large food %v", difficulty, b.WantAngle, want)
		}
	}
}

func TestBotActionsLimitedToThreePerSecond(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "bot", 0, true, Vec2{}, 0, 100)
	b := &Bot{ID: 1, Difficulty: BotPro}
	a.snakes = map[uint32]*Snake{1: s}
	a.bots = map[uint32]*Bot{1: b}
	a.botList = []*Bot{b}
	const ticks = 90
	acts := make([]bool, ticks)
	a.tick = 100
	for i := 0; i < ticks; i++ {
		prev := b.NextThink
		a.tick = 100 + uint64(i)
		a.updateBots()
		if b.NextThink != prev {
			acts[i] = true
		}
	}
	total := 0
	for i := 0; i < ticks; i++ {
		if acts[i] {
			total++
		}
	}
	if total < 3 {
		t.Fatalf("bot made only %d actions in 3s, expected regular decisions", total)
	}
	for start := 0; start+a.cfg.TickRate <= ticks; start++ {
		n := 0
		for i := start; i < start+a.cfg.TickRate; i++ {
			if acts[i] {
				n++
			}
		}
		if n > 3 {
			t.Fatalf("bot made %d actions within 1 second at tick %d", n, 100+start)
		}
	}
}

func TestSlowAbility(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "slower", Conn: &fakeConn{}})
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	a.tick = 10
	s.TargetAngle = s.Angle
	s.Boost = false

	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 || s.StopReadyAt != 190 {
		t.Fatalf("slow ticks = %d/%d, want 40/190", s.StopUntil, s.StopReadyAt)
	}
	if !a.snakeSlowed(s) {
		t.Fatal("snake should be slowed")
	}

	// Slowed base tick: speed eases toward half speed with inertia, no drain.
	start := s.Head
	massBefore := s.Mass
	speedBefore := s.Speed
	a.tick = 11
	a.moveSnake(s, 1.0/30.0)
	if !(s.Speed < speedBefore && s.Speed > a.cfg.BaseSpeed*0.5) {
		t.Fatalf("slowed base speed = %v, want between half and base", s.Speed)
	}
	if d := math.Hypot(s.Head.X-start.X, s.Head.Y-start.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("slowed base step = %v, want %v", d, s.Speed/30.0)
	}
	if s.Boosting || s.Mass != massBefore {
		t.Fatalf("slowed snake boosted=%v mass=%v, want %v", s.Boosting, s.Mass, massBefore)
	}

	// Slowed boost tick: boost stays active, speed eases toward half boost and
	// mass drain starts immediately.
	s.Boost = true
	a.tick = 12
	prev := s.Head
	massBefore = s.Mass
	speedBefore = s.Speed
	a.moveSnake(s, 1.0/30.0)
	wantBoost := a.cfg.BoostSpeed * 0.5
	if !(s.Speed < speedBefore && s.Speed > wantBoost) {
		t.Fatalf("slowed boost speed = %v, want easing toward %v", s.Speed, wantBoost)
	}
	if d := math.Hypot(s.Head.X-prev.X, s.Head.Y-prev.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("slowed boost step = %v, want %v", d, s.Speed/30.0)
	}
	if !s.Boosting {
		t.Fatal("boost should stay active while slowed")
	}
	if want := massBefore - a.cfg.BoostDrain/30.0; math.Abs(s.Mass-want) > 1e-6 {
		t.Fatalf("mass after slowed boost = %v, want %v", s.Mass, want)
	}

	// Finish the remaining 28 slowed ticks (1..30 total = 1 second).
	for tick := 13; tick <= 40; tick++ {
		a.tick = uint64(tick)
		a.moveSnake(s, 1.0/30.0)
	}
	if math.Abs(s.Speed-wantBoost) > 0.5 {
		t.Fatalf("slowed boost speed = %v, want ~%v", s.Speed, wantBoost)
	}

	// Still slowed at tick 40; ability cannot be reused during cooldown.
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 {
		t.Fatalf("reactivated while slowed: StopUntil=%d", s.StopUntil)
	}

	// Tick 41 eases back toward full base speed, not snapping instantly.
	s.Boost = false
	a.tick = 41
	prev = s.Head
	a.moveSnake(s, 1.0/30.0)
	if !(s.Speed > a.cfg.BaseSpeed*0.5 && s.Speed < a.cfg.BaseSpeed) {
		t.Fatalf("speed after slow = %v, want between half and full base", s.Speed)
	}
	if d := math.Hypot(s.Head.X-prev.X, s.Head.Y-prev.Y); math.Abs(d-s.Speed/30.0) > 1e-6 {
		t.Fatalf("full speed step after slow = %v, want %v", d, s.Speed/30.0)
	}

	// Cooldown ends 6 seconds after activation (tick 190).
	a.tick = 189
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 40 {
		t.Fatalf("reactivated before cooldown: StopUntil=%d", s.StopUntil)
	}
	a.tick = 190
	a.handleStop(Event{Type: EventStop, ID: 1})
	if s.StopUntil != 220 || s.StopReadyAt != 370 {
		t.Fatalf("second slow ticks = %d/%d, want 220/370", s.StopUntil, s.StopReadyAt)
	}
}

func TestBotRoster(t *testing.T) {
	c := testConfig()
	c.Bots = 150
	a := NewArena(c, nil)
	if len(a.bots) != 150 {
		t.Fatalf("bots = %d, want 150", len(a.bots))
	}
	if len(a.snakes) != 150 {
		t.Fatalf("bot snakes = %d, want 150", len(a.snakes))
	}

	counts := map[BotDifficulty]int{}
	names := make(map[string]bool, 150)
	for _, b := range a.bots {
		counts[b.Difficulty]++
		if b.Name == "" || strings.HasPrefix(b.Name, "Bot ") {
			t.Fatalf("bot name %q does not look like a player", b.Name)
		}
		if len(b.Name) > maxBotNameLen {
			t.Fatalf("bot name %q is longer than %d", b.Name, maxBotNameLen)
		}
		if names[b.Name] {
			t.Fatalf("duplicate bot name %q", b.Name)
		}
		names[b.Name] = true
	}
	for _, d := range []BotDifficulty{BotMedium, BotSmart, BotPro} {
		if counts[d] != 50 {
			t.Fatalf("%s bots = %d, want 50", d, counts[d])
		}
	}
}

func TestProfileTakeover(t *testing.T) {
	a := NewArena(testConfig(), nil)
	first := &fakeConn{}
	a.handleJoin(Event{Type: EventJoin, ID: 1, ProfileID: 77, Name: "A", Conn: first})
	if a.players[1] == nil {
		t.Fatal("first player not joined")
	}
	second := &fakeConn{}
	a.handleJoin(Event{Type: EventJoin, ID: 2, ProfileID: 77, Name: "A", Conn: second})
	if !first.closed {
		t.Fatal("old session was not closed")
	}
	if a.players[1] != nil {
		t.Fatal("old player still present")
	}
	if a.players[2] == nil {
		t.Fatal("second player not joined")
	}
	if a.activeProfiles[77] != 2 {
		t.Fatalf("active profile = %d", a.activeProfiles[77])
	}
	if a.snakes[2] == nil || a.snakes[1] != nil {
		t.Fatal("live snake was not resumed under the new player ID")
	}
	a.handleLeave(1, first)
	if a.activeProfiles[77] != 2 {
		t.Fatal("stale leave removed the new mapping")
	}
}

func TestCorpseFoodIsBigCluster(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 2, false, Vec2{}, 0, 500)
	if a.ambientAlive != a.foodTarget {
		t.Fatalf("ambient food = %d, target = %d", a.ambientAlive, a.foodTarget)
	}
	ambientBefore := a.ambientAlive
	before := a.foodAlive
	a.spawnCorpseFood(s)
	drops := 0
	total := 0.0
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive {
			drops++
			total += f.Value
		}
	}
	if drops < 50 {
		t.Fatalf("corpse drops = %d, want a dense cluster", drops)
	}
	if a.foodAlive-before != drops {
		t.Fatalf("food alive delta = %d, drops = %d", a.foodAlive-before, drops)
	}
	if a.ambientAlive != ambientBefore {
		t.Fatalf("ambient count changed by corpse food")
	}
	want := 500 * 0.85
	if maxTotal := float64(drops) * corpseFoodMaxValue; want > maxTotal {
		want = maxTotal
	}
	if total < want*0.9 || total > want*1.1 {
		t.Fatalf("corpse mass = %.1f, want ~%.1f", total, want)
	}
}

func TestCorpseFoodEvenlySpacedAlongBody(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 12, false, Vec2{}, 0, 500) // Candy Cane striped skin
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.spawnCorpseFood(s)
	var xs []float64
	parts := map[uint8]int{}
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive {
			xs = append(xs, f.Pos.X)
			if f.Color != 24 && f.Color != 25 {
				t.Fatalf("corpse colour code = %d, want 24/25 for skin 12", f.Color)
			}
			parts[f.Color]++
		}
	}
	if parts[24] == 0 || parts[25] == 0 {
		t.Fatalf("striped corpse did not use both bright colours: %v", parts)
	}
	if len(xs) != len(s.Segments) {
		t.Fatalf("corpse drops = %d, want one per spine segment %d", len(xs), len(s.Segments))
	}
	if len(xs) < 3 {
		t.Fatal("not enough corpse drops")
	}
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
	gap := xs[1] - xs[0]
	for i := 2; i < len(xs); i++ {
		d := xs[i] - xs[i-1]
		if math.Abs(d-gap) > 1e-6 {
			t.Fatalf("corpse drop gap %v != %v at %d", d, gap, i)
		}
	}
}

func TestCorpseFoodEvictsWhenFoodAtHardCap(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 2, false, Vec2{}, 0, 500)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.foodTarget = 10
	a.maxFood = 1000
	for i := 0; i < a.foodHardCap(); i++ {
		if a.spawnFood(Vec2{X: float64(i % 500), Y: float64(i/500)*100 - 300}, 0.1, 0, FoodAmbient) == nil {
			t.Fatalf("failed to fill food at %d", i)
		}
	}
	a.spawnCorpseFood(s)
	drops := 0
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive {
			drops++
		}
	}
	if drops != len(s.Segments) {
		t.Fatalf("corpse drops at hard cap = %d, want full trail %d", drops, len(s.Segments))
	}
	if a.foodAlive != a.foodHardCap() {
		t.Fatalf("food alive = %d, want capped at %d", a.foodAlive, a.foodHardCap())
	}
}

func TestCorpseFoodSkipsDarkAccents(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "corpse", 14, false, Vec2{}, 0, 500) // Wasp: yellow + near-black accent
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.spawnCorpseFood(s)
	for _, f := range a.foods {
		if f.Kind == FoodCorpse && f.Alive && f.Color != 28 {
			t.Fatalf("dark skin accent leaked into corpse pellet: colour=%d", f.Color)
		}
	}
}

func TestBoostFoodUsesSkinColours(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "booster", Skin: 12, Conn: &fakeConn{}, Input: &InputSlot{}})
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	s.Mass = 500
	a.players[1].Input.Store(1, QuantizeInputAngle(0), true)
	colors := map[uint8]bool{}
	seen := 0
	for i := 0; i < 60; i++ {
		a.step()
		for _, f := range a.foods {
			if f.Kind == FoodBoost && f.Alive {
				if f.Color != 24 && f.Color != 25 {
					t.Fatalf("boost crumb colour = %d, want skin 12 codes 24/25", f.Color)
				}
				if !colors[f.Color] {
					colors[f.Color] = true
					seen++
				}
			}
		}
	}
	if seen == 0 || !colors[24] || !colors[25] {
		t.Fatalf("boost crumbs did not use both bright skin colours: %v", colors)
	}
}

func TestBoostFoodSkipsDarkAccents(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "booster", Skin: 15, Conn: &fakeConn{}, Input: &InputSlot{}}) // Ember
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	s.Mass = 500
	a.players[1].Input.Store(1, QuantizeInputAngle(0), true)
	seen := 0
	for i := 0; i < 60; i++ {
		a.step()
		for _, f := range a.foods {
			if f.Kind == FoodBoost && f.Alive {
				if f.Color != 30 {
					t.Fatalf("dark skin accent leaked into boost crumb: colour=%d", f.Color)
				}
				seen++
			}
		}
	}
	if seen == 0 {
		t.Fatal("no boost crumbs were spawned")
	}
}

func TestFoodValueDecaysToFloor(t *testing.T) {
	cases := []struct {
		in      float64
		want    float64
		changed bool
	}{
		{5.0, 4.9, true},
		{1.1, 1.0, true},
		{1.0, 1.0, false},
		{0.5, 0.5, false},
		{0.1, 0.1, false},
	}
	for _, tc := range cases {
		got, changed := decayFoodValue(tc.in)
		if changed != tc.changed || math.Abs(got-tc.want) > 1e-9 {
			t.Fatalf("decayFoodValue(%v) = %v,%v want %v,%v", tc.in, got, changed, tc.want, tc.changed)
		}
	}
	v := 2.0
	for i := 0; i < 30; i++ {
		v, _ = decayFoodValue(v)
	}
	if math.Abs(v-1.0) > 1e-9 {
		t.Fatalf("repeated decay stopped at %v, want 1.0", v)
	}
}

func TestFoodDecaySendsSnapshotUpdate(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	p := joinPlayer(a, 1, 0, conn)
	f := a.spawnFood(Vec2{X: a.snakes[1].Head.X + 40, Y: a.snakes[1].Head.Y}, 5.0, 4, FoodCorpse)
	if f == nil {
		t.Fatal("food not spawned")
	}
	a.sendSnapshot(p)
	snap := lastSnapshot(t, conn)
	if got := snap.addValues[f.ID]; got != 50 {
		t.Fatalf("initial food value10 = %d, want 50", got)
	}
	a.decayFoods()
	a.sendSnapshot(p)
	snap = lastSnapshot(t, conn)
	found := false
	for _, u := range snap.updates {
		if u.id == f.ID && u.value == 49 {
			found = true
		}
	}
	if !found {
		t.Fatalf("decayed food update missing: %+v", snap.updates)
	}
}

func TestFoodOverflowTrimSlowThenFast(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 4000
	a := NewArena(cfg, nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 100

	for i := 0; i < 101; i++ {
		a.spawnFood(Vec2{X: float64(i%20)*10 - 100, Y: float64(i/20)*10 - 30}, 0.5, 0, FoodCorpse)
	}
	a.trimExcessFood()
	if a.foodAlive != 101 {
		t.Fatalf("slow trim removed immediately: alive=%d, want 101", a.foodAlive)
	}
	for i := 0; i < 60; i++ {
		a.trimExcessFood()
	}
	if a.foodAlive != 100 {
		t.Fatalf("slow trim did not clear the 1-pellet excess: alive=%d, want 100", a.foodAlive)
	}

	// At the +20% ceiling excess must be removed immediately.
	for i := 0; i < 20; i++ {
		a.spawnFood(Vec2{X: 500 + float64(i)*20, Y: 500}, 0.5, 0, FoodCorpse)
	}
	if a.foodAlive != 120 {
		t.Fatalf("setup alive=%d, want 120", a.foodAlive)
	}
	a.trimExcessFood()
	if a.foodAlive != 100 {
		t.Fatalf("fast trim at +20%% left alive=%d, want 100", a.foodAlive)
	}
}

func TestFoodOverflowTrimRemovesVisibleAtCeiling(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 4000
	a := NewArena(cfg, nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 100
	p := joinPlayer(a, 1, 0, &fakeConn{})
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	for i := 0; i < 120; i++ {
		ang := float64(i) * 0.37
		r := 20 + float64(i%5)*30
		if a.spawnFood(Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}, 0.5, 0, FoodCorpse) == nil {
			t.Fatalf("spawn %d failed", i)
		}
	}
	a.sendSnapshot(p)
	a.trimExcessFood()
	if a.foodAlive != 100 {
		t.Fatalf("visible food overflow left alive=%d, want 100", a.foodAlive)
	}
}

func TestAmbientSpawnAvoidsDenseCenter(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, a.cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 1000
	a.foodTarget = 5
	a.maxFood = 200
	for i := 0; i < 100; i++ {
		if a.spawnFood(Vec2{X: float64(i%10) - 5, Y: float64(i/10) - 5}, 0.5, 0, FoodCorpse) == nil {
			t.Fatalf("dense spawn %d failed", i)
		}
	}
	a.fillFoodToTarget()
	spawned := 0
	for _, f := range a.foods {
		if f.Kind != FoodAmbient {
			continue
		}
		spawned++
		if dist := math.Hypot(f.Pos.X, f.Pos.Y); dist < 450 {
			t.Fatalf("ambient pellet spawned too close to dense center: dist=%v", dist)
		}
	}
	if spawned != 5 {
		t.Fatalf("spawned %d ambient pellets, want 5", spawned)
	}
}

func TestExcessFoodTrimRemovesUnseenAndEdge(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 10000
	a := NewArena(cfg, nil)
	// Clear generated food for a controlled setup.
	a.foods = nil
	a.foodByID = make(map[uint32]*Food)
	a.foodGrid = newFoodGrid(400, cfg.ArenaRadius*arenaMaxRadiusRatio*1.05+200)
	a.foodAlive, a.ambientAlive = 0, 0
	a.arenaRadius = 5000

	p1 := joinPlayer(a, 1, 0, &fakeConn{})
	p2 := joinPlayer(a, 2, 0, &fakeConn{})
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	a.snakes[2].Head = Vec2{X: 3800, Y: 0}
	a.sendSnapshot(p1)
	a.sendSnapshot(p2)
	// Snapshot before food exists so foodSubs are empty; spawn then refresh.
	a.snakes[1].Head = Vec2{X: 0, Y: 0}
	a.snakes[2].Head = Vec2{X: 3800, Y: 0}
	fA := a.spawnFood(Vec2{X: 10, Y: 0}, 1, 0, FoodCorpse)      // visible to p1, center
	fB := a.spawnFood(Vec2{X: 20, Y: 0}, 1, 0, FoodCorpse)      // visible to p1, center
	fC := a.spawnFood(Vec2{X: 2500, Y: 2000}, 1, 0, FoodCorpse) // unseen by both
	fE := a.spawnFood(Vec2{X: 4600, Y: 0}, 1, 0, FoodCorpse)    // visible to p2 but near map edge
	if fA == nil || fB == nil || fC == nil || fE == nil {
		t.Fatal("failed to spawn test food")
	}
	a.sendSnapshot(p1)
	a.sendSnapshot(p2)
	a.foodTarget = 2 // total 4 -> excess 2
	a.trimExcessFood()
	if !fA.Alive || !fB.Alive {
		t.Fatal("visible central food was removed")
	}
	if fC.Alive {
		t.Fatal("unseen food was not removed")
	}
	if fE.Alive {
		t.Fatal("edge food was not removed after unseen excess was trimmed")
	}
	if a.foodAlive != 2 {
		t.Fatalf("food alive = %d, want 2", a.foodAlive)
	}
}

func TestEatRequest(t *testing.T) {
	a := NewArena(testConfig(), nil)
	a.handleJoin(Event{Type: EventJoin, ID: 1, Name: "eater", Conn: &fakeConn{}})
	s := a.snakes[1]
	if s == nil {
		t.Fatal("snake missing")
	}
	r := s.Radius(a.cfg)
	foodR := foodRadiusForValue(1)
	f := a.spawnFood(Vec2{X: s.Head.X + r + foodR, Y: s.Head.Y}, 1, 0, FoodAmbient)
	if f == nil {
		t.Fatal("food not spawned")
	}
	before := s.Mass
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: f.ID})
	if s.Mass <= before {
		t.Fatal("valid eat request was not applied")
	}
	if f.Alive {
		t.Fatal("food still alive after eat")
	}

	far := a.spawnFood(Vec2{X: s.Head.X + 2000, Y: s.Head.Y}, 1, 0, FoodAmbient)
	if far == nil {
		t.Fatal("far food not spawned")
	}
	before = s.Mass
	a.handleEat(Event{Type: EventEat, ID: 1, FoodID: far.ID})
	if s.Mass != before || !far.Alive {
		t.Fatal("far eat request should be rejected")
	}
}

func TestBestRankTracking(t *testing.T) {
	a := NewArena(testConfig(), nil)
	snakes := make([]*Snake, 0, 12)
	for i := 0; i < 12; i++ {
		snakes = append(snakes, &Snake{ID: uint32(i + 1), Mass: float64(i + 1)})
	}
	sort.Slice(snakes, func(i, j int) bool { return snakes[i].Mass > snakes[j].Mass })
	a.trackBestRanks(snakes[:10])
	if snakes[0].BestRank != 1 {
		t.Fatalf("leader rank = %d, want 1", snakes[0].BestRank)
	}
	if snakes[9].BestRank != 10 {
		t.Fatalf("tenth rank = %d, want 10", snakes[9].BestRank)
	}
	if snakes[10].BestRank != 0 {
		t.Fatalf("eleventh snake rank = %d, want 0", snakes[10].BestRank)
	}

	climber := snakes[9]
	a.trackBestRanks([]*Snake{climber, snakes[0]})
	if climber.BestRank != 1 {
		t.Fatalf("climber rank = %d, want 1", climber.BestRank)
	}
}

func TestDeathMessageCauseAndRank(t *testing.T) {
	a := NewArena(testConfig(), nil)
	conn := &fakeConn{}
	victim := &Snake{ID: 1, Name: "Victim", Mass: 100}
	killer := &Snake{ID: 2, Name: "Killer", Mass: 200}
	high := &Snake{ID: 3, Name: "High", Mass: 300}
	a.snakes = map[uint32]*Snake{1: victim, 2: killer, 3: high}
	a.players = map[uint32]*Player{1: {ID: 1, Conn: conn, Alive: true}}
	a.deaths = map[uint32]uint32{1: 2}

	a.applyDeaths()

	if len(conn.msgs) != 1 {
		t.Fatalf("death messages = %d, want 1", len(conn.msgs))
	}
	msg := conn.msgs[0]
	if msg[0] != protocol.MsgDeath {
		t.Fatalf("message type = %d, want death", msg[0])
	}
	off := 1 + 4 + 4 + 4 + 4 + 1 // type, victim, killer, score, best, newRecord
	nameLen := int(msg[off])
	off++
	name := string(msg[off : off+nameLen])
	off += nameLen
	if name != "Killer" {
		t.Fatalf("killer name = %q, want Killer", name)
	}
	if rank := msg[off]; rank != 3 {
		t.Fatalf("rank = %d, want 3", rank)
	}
}

func TestCurrentRank(t *testing.T) {
	a := NewArena(testConfig(), nil)
	low := &Snake{ID: 1, Mass: 100}
	mid := &Snake{ID: 2, Mass: 200}
	high := &Snake{ID: 3, Mass: 300}
	a.snakes = map[uint32]*Snake{1: low, 2: mid, 3: high}
	if got := a.currentRank(low); got != 3 {
		t.Fatalf("low rank = %d, want 3", got)
	}
	if got := a.currentRank(high); got != 1 {
		t.Fatalf("high rank = %d, want 1", got)
	}
}

func TestNewSnakeBody(t *testing.T) {
	a := NewArena(testConfig(), nil)
	s := a.newSnake(1, "test", 0, false, Vec2{}, 0, a.cfg.StartMass)
	if len(s.Segments) < 8 {
		t.Fatalf("segments = %d", len(s.Segments))
	}
	spacing := a.spacingForMass(s.Mass)
	for i := 1; i < len(s.Segments); i++ {
		d := s.Segments[i-1].Sub(s.Segments[i]).Len()
		if math.Abs(d-spacing) > 1e-6 {
			t.Fatalf("segment %d spacing = %v, want %v", i, d, spacing)
		}
	}
}
