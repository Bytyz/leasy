package game

import (
	"math"
	"testing"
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
}

func (c *fakeConn) TrySend([]byte) bool { c.sent++; return true }
func (c *fakeConn) Close()              { c.closed = true }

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
