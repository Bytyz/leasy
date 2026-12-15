package game

import (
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
		if names[b.Name] {
			t.Fatalf("duplicate bot name %q", b.Name)
		}
		names[b.Name] = true
	}
	for _, d := range []BotDifficulty{BotDumb, BotMedium, BotSmart} {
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
	a.handleLeave(1)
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
	if total < want*0.9 || total > want*1.1 {
		t.Fatalf("corpse mass = %.1f, want ~%.1f", total, want)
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
