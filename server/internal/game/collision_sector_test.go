package game

import (
	"math"
	"testing"
)

func TestHeadSectorIs120DegreesTowardEyes(t *testing.T) {
	// Sector at the origin pointing along +X, radius 10.
	const r = 10.0
	if d := pointSectorDistance(8, 0, 0, 0, 1, 0, r); d != 0 {
		t.Fatalf("point straight ahead inside sector: distance = %v, want 0", d)
	}
	// 55° off heading: still inside the 120° sector.
	inside := 55 * math.Pi / 180
	if d := pointSectorDistance(8*math.Cos(inside), 8*math.Sin(inside), 0, 0, 1, 0, r); d != 0 {
		t.Fatalf("point 55° off heading should be inside: distance = %v", d)
	}
	// 70° off heading at distance 8: the old 180° front half included it,
	// the 120° sector does not. Nearest boundary is the +60° side ray.
	out := 70 * math.Pi / 180
	want := 8 * math.Sin(out-headSectorHalfAngle)
	if got := pointSectorDistance(8*math.Cos(out), 8*math.Sin(out), 0, 0, 1, 0, r); math.Abs(got-want) > 1e-9 {
		t.Fatalf("point 70° off heading: distance = %v, want %v", got, want)
	}
	// A segment lying fully to the side outside the sector must not collide,
	// even though the head's old front half-plane pointed at its start.
	px, py := 22*math.Cos(out), 22*math.Sin(out)
	if d := sectorSegmentDistance(0, 0, 1, 0, r, px, py, px, py); d <= 0 {
		t.Fatalf("side segment distance = %v, want > 0", d)
	}
}

func TestHeadOnHeavierAlwaysWins(t *testing.T) {
	cases := []struct {
		name             string
		leftMass         float64
		rightMass        float64
		wantLeftSurvivor bool
	}{
		{name: "left much heavier", leftMass: 500, rightMass: 30, wantLeftSurvivor: true},
		{name: "right much heavier", leftMass: 30, rightMass: 500, wantLeftSurvivor: false},
		{name: "right slightly heavier", leftMass: 40, rightMass: 60, wantLeftSurvivor: false},
		{name: "left slightly heavier", leftMass: 60, rightMass: 40, wantLeftSurvivor: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for seed := int64(1); seed <= 20; seed++ {
				cfg := testConfig()
				cfg.Seed = seed
				a := NewArena(cfg, nil)
				left := a.newSnake(1, "left", 0, false, Vec2{X: -5, Y: 0}, 0, tc.leftMass)
				right := a.newSnake(2, "right", 0, false, Vec2{X: 5, Y: 0}, math.Pi, tc.rightMass)
				left.ProtectUntil, right.ProtectUntil = 0, 0
				a.snakes = map[uint32]*Snake{1: left, 2: right}
				a.players = map[uint32]*Player{}
				a.bots = map[uint32]*Bot{}
				a.tick = 1
				a.rebuildOrder()
				a.segGrid.reset()
				a.indexSnake(left)
				a.indexSnake(right)
				clear(a.deaths)
				a.detectCollisions()
				a.applyDeaths()
				leftAlive, rightAlive := a.snakes[1] != nil, a.snakes[2] != nil
				if leftAlive == rightAlive {
					t.Fatalf("seed %d: alive left=%v right=%v, want exactly the heavier snake", seed, leftAlive, rightAlive)
				}
				if leftAlive != tc.wantLeftSurvivor {
					t.Fatalf("seed %d: leftAlive=%v, want %v (mass %.0f vs %.0f)", seed, leftAlive, tc.wantLeftSurvivor, tc.leftMass, tc.rightMass)
				}
			}
		})
	}
}

func TestVisibleOverlapCapAtContact(t *testing.T) {
	type tc struct {
		name        string
		setup       func(a *Arena, d float64, massA, massB float64) (*Snake, *Snake)
		massA       float64
		massB       float64
		wantOverlap float64
	}
	makeHeadHead := func(angleA, angleB float64) func(a *Arena, d float64, massA, massB float64) (*Snake, *Snake) {
		return func(a *Arena, d float64, massA, massB float64) (*Snake, *Snake) {
			s1 := a.newSnake(1, "a", 0, false, Vec2{X: -d / 2}, angleA, massA)
			s2 := a.newSnake(2, "b", 0, false, Vec2{X: d / 2}, angleB, massB)
			s1.Segments = []Vec2{s1.Head}
			s2.Segments = []Vec2{s2.Head}
			return s1, s2
		}
	}
	makeHeadBody := func() func(a *Arena, d float64, massA, massB float64) (*Snake, *Snake) {
		return func(a *Arena, d float64, massA, massB float64) (*Snake, *Snake) {
			head := a.newSnake(1, "a", 0, false, Vec2{X: 0}, 0, massA)
			head.Segments = []Vec2{head.Head}
			body := a.newSnake(2, "b", 0, false, Vec2{X: d, Y: -200}, math.Pi/2, massB)
			body.Segments = []Vec2{{X: d, Y: -200}, {X: d, Y: -100}, {X: d, Y: 0}, {X: d, Y: 100}, {X: d, Y: 200}}
			return head, body
		}
	}
	cases := []tc{
		{name: "heads 1deg 500", setup: makeHeadHead(-math.Pi/2+math.Pi/180, -math.Pi/2-math.Pi/180), massA: 500, massB: 500, wantOverlap: 10},
		{name: "heads direct 30", setup: makeHeadHead(0, math.Pi), massA: 30, massB: 30, wantOverlap: 5.1},
		{name: "heads direct max", setup: makeHeadHead(0, math.Pi), massA: 5000, massB: 5000, wantOverlap: 10},
		{name: "head into body 500", setup: makeHeadBody(), massA: 500, massB: 500, wantOverlap: 10},
		{name: "head into body 30", setup: makeHeadBody(), massA: 30, massB: 30, wantOverlap: 5.1},
		{name: "head into body max", setup: makeHeadBody(), massA: 5000, massB: 5000, wantOverlap: 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.ArenaRadius = 16000
			a := NewArena(cfg, nil)
			ra := radiusForMass(cfg, tc.massA)
			rb := radiusForMass(cfg, tc.massB)
			hit := func(d float64) bool {
				s1, s2 := tc.setup(a, d, tc.massA, tc.massB)
				s1.ProtectUntil, s2.ProtectUntil = 0, 0
				a.snakes = map[uint32]*Snake{1: s1, 2: s2}
				a.players = map[uint32]*Player{}
				a.bots = map[uint32]*Bot{}
				a.tick++
				a.rebuildOrder()
				a.segGrid.reset()
				a.indexSnake(s1)
				a.indexSnake(s2)
				clear(a.deaths)
				a.detectCollisions()
				return len(a.deaths) > 0
			}
			lo, hi := 0.0, ra+rb+5
			if hit(hi) {
				t.Fatal("collision triggered before visible contact")
			}
			for i := 0; i < 40; i++ {
				mid := (lo + hi) / 2
				if hit(mid) {
					lo = mid
				} else {
					hi = mid
				}
			}
			overlap := ra + rb - lo
			if overlap < -0.05 || overlap > maxVisibleOverlap+0.05 {
				t.Fatalf("contact visible overlap = %.3f, want within [0, %.1f]", overlap, maxVisibleOverlap)
			}
			if math.Abs(overlap-tc.wantOverlap) > 0.15 {
				t.Fatalf("contact visible overlap = %.3f, want ~%.1f", overlap, tc.wantOverlap)
			}
		})
	}
}

func TestBodyOverlapAloneDoesNotKill(t *testing.T) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	// Two horizontal bodies overlap between x=100..400 with a vertical gap
	// well below two collision radii, while both heads point away from the
	// overlap and never touch the other's body with their head sector.
	left := a.newSnake(1, "left", 0, false, Vec2{X: 0, Y: 0}, math.Pi, 30)
	left.Head = Vec2{X: 0, Y: 0}
	left.Segments = []Vec2{{X: 0, Y: 0}, {X: 150, Y: 0}, {X: 300, Y: 0}, {X: 400, Y: 0}}
	right := a.newSnake(2, "right", 0, false, Vec2{X: 500, Y: 15}, 0, 30)
	right.Head = Vec2{X: 500, Y: 15}
	right.Segments = []Vec2{{X: 500, Y: 15}, {X: 400, Y: 15}, {X: 250, Y: 15}, {X: 100, Y: 15}}
	left.ProtectUntil, right.ProtectUntil = 0, 0
	r := radiusForMass(cfg, 30) * snakeCollisionScale
	if gap := 15.0; gap >= 2*r {
		t.Fatalf("test setup: body spines gap %.2f must be < 2r=%.2f to overlap", gap, 2*r)
	}
	a.snakes = map[uint32]*Snake{1: left, 2: right}
	a.players = map[uint32]*Player{}
	a.bots = map[uint32]*Bot{}
	a.tick = 1
	a.rebuildOrder()
	a.segGrid.reset()
	a.indexSnake(left)
	a.indexSnake(right)
	clear(a.deaths)
	a.detectCollisions()
	if len(a.deaths) != 0 {
		t.Fatalf("body-body overlap killed snakes: %v", a.deaths)
	}
}

func TestNoseSectorsTouchAtArcTips(t *testing.T) {
	const r = 10.0
	// Two 120° sectors facing each other along X: their forward arc tips
	// meet at center distance 2r.
	if !noseSectorsOverlap(0, 0, 1, 0, r, 19.5, 0, -1, 0, r) {
		t.Fatal("facing sectors at distance 19.5 should overlap")
	}
	if noseSectorsOverlap(0, 0, 1, 0, r, 20.5, 0, -1, 0, r) {
		t.Fatal("facing sectors at distance 20.5 should not overlap")
	}
}

func TestDeep120HeadOnLeftSnakeAlwaysWins(t *testing.T) {
	cfg := testConfig()
	cfg.ArenaRadius = 16000
	cfg.Bots = 0
	const mass = 500.0
	const sep = 80.0
	const startY = 620.0
	thetaLeft := -math.Pi/2 + math.Pi/180
	thetaRight := -math.Pi/2 - math.Pi/180
	dt := 1.0 / float64(cfg.TickRate)
	rFull := radiusForMass(cfg, mass)

	for _, tc := range []struct {
		name      string
		leftID    uint32
		rightID   uint32
		leftMass  float64
		rightMass float64
		seed      int64
	}{
		{name: "left lower id", leftID: 1, rightID: 2, leftMass: mass, rightMass: mass, seed: 1},
		{name: "left higher id", leftID: 2, rightID: 1, leftMass: mass, rightMass: mass, seed: 7},
		{name: "repeat", leftID: 1, rightID: 2, leftMass: mass, rightMass: mass, seed: 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cfg
			c.Seed = tc.seed
			a := NewArena(c, nil)
			left := a.newSnake(tc.leftID, "left", 0, false, Vec2{X: -sep / 2, Y: startY}, thetaLeft, tc.leftMass)
			right := a.newSnake(tc.rightID, "right", 0, false, Vec2{X: sep / 2, Y: startY}, thetaRight, tc.rightMass)
			for _, s := range []*Snake{left, right} {
				s.ProtectUntil = 0
				s.Speed = c.BaseSpeed
			}
			a.snakes = map[uint32]*Snake{tc.leftID: left, tc.rightID: right}
			a.players = map[uint32]*Player{}
			a.bots = map[uint32]*Bot{}
			a.botList = nil

			var deathTick uint64
			var deathDist, deathDX, deathY float64
			for tick := 1; tick <= 600; tick++ {
				a.tick++
				a.rebuildOrder()
				for _, s := range a.order {
					a.moveSnake(s, dt)
				}
				a.rebuildOrder()
				a.segGrid.reset()
				for _, s := range a.order {
					a.indexSnake(s)
				}
				clear(a.deaths)
				a.detectCollisions()
				if len(a.deaths) == 0 {
					continue
				}
				if len(a.deaths) != 1 {
					t.Fatalf("tick %d: %d deaths, want exactly one winner", tick, len(a.deaths))
				}
				deathTick = a.tick
				deathDist = math.Hypot(right.Head.X-left.Head.X, right.Head.Y-left.Head.Y)
				deathDX = right.Head.X - left.Head.X
				deathY = left.Head.Y
				a.applyDeaths()
				break
			}
			if deathTick == 0 {
				t.Fatal("snakes never collided")
			}
			if a.snakes[tc.leftID] == nil || a.snakes[tc.rightID] != nil {
				t.Fatalf("survivors: leftAlive=%v rightAlive=%v, want left snake to win",
					a.snakes[tc.leftID] != nil, a.snakes[tc.rightID] != nil)
			}
			// The hit is registered by the visible-overlap cap: the drawn
			// heads overlap by about 10 world units (plus up to one tick of
			// movement overshoot).
			visualOverlap := 2*rFull - deathDist
			if visualOverlap <= 0 || visualOverlap > maxVisibleOverlap+0.35 {
				t.Fatalf("visual overlap = %.3f (center dist %.3f), want 0 < overlap <= %.1f", visualOverlap, deathDist, maxVisibleOverlap)
			}
			// The visible-overlap guard triggers at center distance
			// 2*R - maxVisibleOverlap; the death tick can overshoot by one
			// horizontal step (closure ~0.21 units/tick).
			wantDist := 2*rFull - maxVisibleOverlap
			if deathDist > wantDist+1e-6 || deathDist < wantDist-0.35 {
				t.Fatalf("contact center distance = %.4f, want just below %.4f", deathDist, wantDist)
			}
			if deathDX <= 0 {
				t.Fatalf("left snake is not left of right snake at contact: dx=%.3f", deathDX)
			}
			wantY := startY - 6*math.Cos(math.Pi/180)*float64(deathTick)
			if math.Abs(deathY-wantY) > 1 {
				t.Fatalf("contact Y = %.1f, want around %.1f at tick %d", deathY, wantY, deathTick)
			}
		})
	}
}
