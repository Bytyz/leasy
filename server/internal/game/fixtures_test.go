package game

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"leasy/server/internal/protocol"
)

// Wire fixtures shared with the TypeScript client test
// (client/tests/protocol.test.ts). They are produced by the real server
// encoders and decoded by the reference decoder (wire_decoder_test.go); the
// TypeScript decoder must reproduce every expectation, including rebuilt
// remote bodies, from the same byte stream.
//
// Regenerate after a protocol change: UPDATE_FIXTURES=1 go test ./internal/game -run Fixtures

type fixturePoint [2]float64

type fixtureSnake struct {
	ID        uint32         `json:"id"`
	Name      string         `json:"name"`
	Self      bool           `json:"self"`
	Seed      bool           `json:"seed,omitempty"`
	Emote     *uint8         `json:"emote,omitempty"`
	Invisible bool           `json:"invisible,omitempty"`
	Inverted  bool           `json:"inverted,omitempty"`
	Magnet    bool           `json:"magnet,omitempty"`
	Boost     bool           `json:"boost,omitempty"`
	Mass      float64        `json:"mass"`
	Score     uint32         `json:"score,omitempty"`
	Angle     float64        `json:"angle"`
	Head      fixturePoint   `json:"head"`
	TurnVel   float64        `json:"turnVel,omitempty"`
	Speed     float64        `json:"speed,omitempty"`
	Points    []fixturePoint `json:"points"`
}

type fixtureOrb struct {
	ID           uint32  `json:"id"`
	Type         uint8   `json:"type"`
	X            uint16  `json:"x"`
	Y            uint16  `json:"y"`
	VX           float64 `json:"vx"`
	VY           float64 `json:"vy"`
	ArmRemaining float64 `json:"armRemaining,omitempty"`
}

type fixtureMouth struct {
	ID        uint32  `json:"id"`
	X         uint16  `json:"x"`
	Y         uint16  `json:"y"`
	Warning   bool    `json:"warning,omitempty"`
	Remaining float64 `json:"remaining,omitempty"`
	Chew      uint8   `json:"chew,omitempty"`
	Entered   bool    `json:"entered,omitempty"`
}

type fixtureLeader struct {
	ID     uint16 `json:"id"`
	Score  uint32 `json:"score"`
	Hidden bool   `json:"hidden,omitempty"`
	X      uint16 `json:"x,omitempty"`
	Y      uint16 `json:"y,omitempty"`
	Name   string `json:"name"`
}

type fixtureMsg struct {
	Kind string `json:"kind"`
	Data string `json:"data"` // base64

	// welcome
	PlayerID     uint16  `json:"playerId,omitempty"`
	Version      uint8   `json:"protocolVersion,omitempty"`
	ArenaRadius  float64 `json:"arenaRadius,omitempty"`
	FoodOrigin   float64 `json:"foodOrigin,omitempty"`
	FoodCellSize float64 `json:"foodCellSize,omitempty"`
	FoodCells    int     `json:"foodCells,omitempty"`
	FoodPosBits  uint8   `json:"foodPosBits,omitempty"`

	// snapshot
	Tick              uint32         `json:"tick,omitempty"`
	Rank              uint16         `json:"rank,omitempty"`
	Total             uint16         `json:"total,omitempty"`
	RealPlayers       uint16         `json:"realPlayers,omitempty"`
	FoodReset         bool           `json:"foodReset,omitempty"`
	Snakes            []fixtureSnake `json:"snakes,omitempty"`
	Adds              []uint32       `json:"adds,omitempty"`
	Removes           []uint32       `json:"removes,omitempty"`
	Orbs              []fixtureOrb   `json:"orbs,omitempty"`
	Mouths            []fixtureMouth `json:"mouths,omitempty"`
	MouthsLeftView    []uint32       `json:"mouthsLeftView,omitempty"`
	OrbTotal          uint16         `json:"orbTotal,omitempty"`
	StopRemaining     float32        `json:"stopRemaining,omitempty"`
	BonusRemaining    float32        `json:"bonusRemaining,omitempty"`
	InvisRemaining    float32        `json:"invisRemaining,omitempty"`
	ZoomRemaining     float32        `json:"zoomRemaining,omitempty"`
	AntiZoomRemaining float32        `json:"antiZoomRemaining,omitempty"`
	InvertRemaining   float32        `json:"invertRemaining,omitempty"`
	MagnetRemaining   float32        `json:"magnetRemaining,omitempty"`
	PlayRadius        float64        `json:"playRadius,omitempty"`
	Deaths            []uint16       `json:"deaths,omitempty"`
	HasLeaderboard    bool           `json:"leaderboard,omitempty"`

	// leaderboard (inside a snapshot since v19)
	Entries []fixtureLeader `json:"entries,omitempty"`

	// death / remote death / orb messages
	VictimID   uint16  `json:"victimId,omitempty"`
	KillerID   uint16  `json:"killerId,omitempty"`
	Score      uint32  `json:"score,omitempty"`
	DeathCause uint8   `json:"deathCause,omitempty"`
	WinChance  uint8   `json:"winChance,omitempty"`
	X          float32 `json:"x,omitempty"`
	Y          float32 `json:"y,omitempty"`
	Angle      float32 `json:"angle,omitempty"`
	Radius     float32 `json:"radius,omitempty"`
	SnakeID    uint16  `json:"snakeId,omitempty"`
	Freeze     float32 `json:"freeze,omitempty"`
	OrbType    uint8   `json:"orbType,omitempty"`
	ScoreDelta int32   `json:"scoreDelta,omitempty"`
	Name       string  `json:"name,omitempty"`
}

func fixturePath() string {
	return filepath.Join("..", "..", "..", "protocol", "fixtures", "fixture.json")
}

// round6 keeps fixture floats readable and stable.
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func fixtureSnakeOf(s decodedSnake) fixtureSnake {
	fs := fixtureSnake{
		ID:        s.id,
		Name:      s.name,
		Self:      s.flags&protocol.FlagSelf != 0,
		Seed:      s.seed,
		Invisible: s.flags&protocol.FlagInvisible != 0,
		Inverted:  s.flags&protocol.FlagInverted != 0,
		Magnet:    s.flags&protocol.FlagMagnet != 0,
		Boost:     s.flags&protocol.FlagBoost != 0,
		Mass:      round6(s.mass),
		Score:     s.score,
		Angle:     round6(s.angle),
		Head:      fixturePoint{round6(s.head.X), round6(s.head.Y)},
		TurnVel:   round6(s.turnVel),
		Speed:     round6(s.speed),
		Points:    []fixturePoint{},
	}
	if s.hasEmote {
		e := s.emote
		fs.Emote = &e
	}
	for _, p := range s.pts {
		fs.Points = append(fs.Points, fixturePoint{round6(p.X), round6(p.Y)})
	}
	return fs
}

// describeFixtures decodes a message stream with the reference decoder into
// the fixture expectations.
func describeFixtures(t *testing.T, cfg Config, msgs [][]byte) []fixtureMsg {
	t.Helper()
	d := newWireDecoder(cfg)
	var out []fixtureMsg
	for _, m := range msgs {
		fm := fixtureMsg{Data: base64.StdEncoding.EncodeToString(m)}
		r := &protocol.Reader{B: m, Off: 1}
		switch m[0] {
		case protocol.MsgWelcome:
			if err := d.welcome(m); err != nil {
				t.Fatal(err)
			}
			fm.Kind = "welcome"
			fm.PlayerID = d.playerID
			fm.Version = m[len(m)-1]
			fm.ArenaRadius = d.radius
			fm.FoodOrigin = d.origin
			fm.FoodCellSize = d.cellSize
			fm.FoodCells = d.cellsN
			fm.FoodPosBits = d.posBits
		case protocol.MsgSnapshot:
			s, err := d.decode(m)
			if err != nil {
				t.Fatal(err)
			}
			fm.Kind = "snapshot"
			fm.Tick = s.tick
			fm.Rank, fm.Total, fm.RealPlayers = s.rank, s.total, s.realPlayers
			fm.FoodReset = s.flags&protocol.SnapReset != 0
			for _, sn := range s.snakes {
				fm.Snakes = append(fm.Snakes, fixtureSnakeOf(sn))
			}
			fm.Adds = s.adds
			fm.Removes = slices.Sorted(slices.Values(s.removes))
			for _, o := range s.orbs {
				fm.Orbs = append(fm.Orbs, fixtureOrb{
					ID: o.id, Type: o.typ, X: o.x, Y: o.y,
					VX: round6(o.vx), VY: round6(o.vy),
					ArmRemaining: round6(float64(o.arm) / d.tickRate),
				})
			}
			for _, m := range s.mouths {
				fm.Mouths = append(fm.Mouths, fixtureMouth{
					ID: m.id, X: m.x, Y: m.y, Warning: m.state == 0,
					Remaining: round6(float64(m.remain) / d.tickRate), Chew: m.chew,
					Entered: m.entered,
				})
			}
			fm.MouthsLeftView = s.mouthsLeft
			fm.OrbTotal = s.orbTotal
			fm.BonusRemaining = s.bonusRemaining
			fm.InvisRemaining = s.invisRemaining
			fm.ZoomRemaining = s.zoomRemaining
			fm.AntiZoomRemaining = s.antiZoomRemaining
			fm.InvertRemaining = s.invertRemaining
			fm.MagnetRemaining = s.magnetRemaining
			fm.PlayRadius = s.playRadius
			fm.Deaths = s.deaths
			fm.HasLeaderboard = s.hasLeaders
			for _, e := range s.leaders {
				fm.Entries = append(fm.Entries, fixtureLeader{ID: e.id, Score: e.score, Hidden: e.hidden, X: e.x, Y: e.y, Name: e.name})
			}
		case protocol.MsgDeath:
			fm.Kind = "death"
			fm.VictimID = r.U16()
			fm.KillerID = r.U16()
			fm.Score = r.U32()
			r.U32()
			r.U8()
			fm.Name = r.Str()
			r.U8() // rank
			fm.DeathCause = r.U8()
			fm.WinChance = r.U8()
		case protocol.MsgOrbBoom:
			fm.Kind = "orbBoom"
			fm.X, fm.Y, fm.Radius = r.F32(), r.F32(), r.F32()
		case protocol.MsgOrbReverse:
			fm.Kind = "orbReverse"
			fm.SnakeID = r.U16()
			fm.X, fm.Y, fm.Angle, fm.Freeze = r.F32(), r.F32(), r.F32(), r.F32()
		case protocol.MsgKillNotice:
			fm.Kind = "killNotice"
			fm.Name = r.Str()
		case protocol.MsgOrbPickup:
			fm.Kind = "orbPickup"
			fm.OrbType = r.U8()
			fm.ScoreDelta = r.SignedVarint()
		default:
			continue
		}
		out = append(out, fm)
	}
	return out
}

// buildFixtureStream drives a small arena through every message kind and
// snapshot feature (body seed + deltas, identity cache, emote, food add /
// remove / cell drop, orb table add / update / remove, timers, reset after a
// dropped snapshot, leaderboard names and hidden entries).
func buildFixtureStream(t *testing.T) (Config, [][]byte) {
	cfg := testConfig()
	a := NewArena(cfg, nil)
	conn := &flakyConn{}
	p := joinPlayer(a, 7, 0, conn)
	self := a.snakes[7]
	self.ProtectUntil = 0
	other := a.newSnake(300, "Ölaf", 4, true, Vec2{X: self.Head.X + 250, Y: self.Head.Y + 40}, 1, 90)
	a.addSnake(other)
	a.updateRanks()
	dt := 1.0 / float64(cfg.TickRate)
	advance := func(ticks int) {
		for i := 0; i < ticks; i++ {
			a.tick++
			other.TargetAngle = other.Angle + 0.35
			a.moveSnake(other, dt)
		}
		a.segGrid.reset()
		a.rebuildOrder()
		for _, s := range a.order {
			a.indexSnake(s)
		}
	}
	a.sendSnapshot(p) // other: identity + body seed
	advance(3)
	a.sendSnapshot(p) // other: body delta, identity omitted
	other.Emote = 7
	other.EmoteUntil = a.tick + 60
	other.Mass += 25
	advance(3)
	a.sendSnapshot(p) // emote, size change, delta
	other.EmoteUntil = 0
	f := a.spawnFood(Vec2{X: self.Head.X + 30, Y: self.Head.Y}, 2, 3, FoodCorpse)
	advance(3)
	a.sendSnapshot(p) // one add
	a.removeFood(f)
	advance(3)
	a.sendSnapshot(p) // one remove
	orb := &Orb{
		ID: 77, Pos: Vec2{X: self.Head.X + 90, Y: self.Head.Y + 30},
		Vel: Vec2{X: 180, Y: 240}, Type: OrbTypeBomb, Alive: true,
		ArmTick: a.tick + uint64(cfg.TickRate*5),
	}
	a.orbs = append(a.orbs, orb)
	advance(3)
	a.sendSnapshot(p) // one new orb
	orb.Pos.X += 12
	orb.Vel = Vec2{X: -90, Y: 60}
	a.applyOrbSpeedBonus(self, orbSpeedBonusKindUp)
	advance(3)
	a.sendSnapshot(p) // orb update + speed bonus timer
	orb.Alive = false
	advance(3)
	a.sendSnapshot(p) // orb removed
	// The warning starts after this viewer's previous snapshot: it appears
	// in place (no MouthEnteredView).
	mouth := &Mouth{ID: 900, Pos: Vec2{X: self.Head.X - 100, Y: self.Head.Y + 40}, State: mouthStateWarning, Until: a.tick + 75, PhaseTick: a.tick + 1}
	a.mouths = append(a.mouths, mouth)
	advance(2)
	a.sendSnapshot(p) // one warning mouth with remaining ripple time
	mouth.State = mouthStateActive
	mouth.Until = a.tick + 300
	mouth.ChewSeq = 1
	advance(2)
	a.sendSnapshot(p) // mouth turns active and chews
	conn.fail = 1
	advance(3)
	a.sendSnapshot(p) // dropped (mouth kept)
	advance(3)
	a.sendSnapshot(p) // reset: everything resent (mouth resent as entered view)
	home := mouth.Pos
	mouth.Pos = Vec2{X: self.Head.X - 4000, Y: self.Head.Y}
	advance(2)
	a.sendSnapshot(p) // mouth left the view (gone, flagged)
	mouth.Pos = home
	advance(2)
	a.sendSnapshot(p) // mouth back in view mid-phase (new, entered view)
	a.mouths = nil
	advance(2)
	a.sendSnapshot(p) // mouth removed
	a.applyOrbInvis(other)
	a.applyOrbMagnet(other)
	a.applyOrbInvis(self)
	a.applyOrbZoom(self)
	a.applyOrbInvert(self)
	a.applyOrbMagnet(self)
	advance(3)
	a.sendSnapshot(p) // timers and magnet flags; other still revealed
	self.ZoomUntil = 0
	a.applyOrbAntiZoom(self)
	advance(3)
	a.sendSnapshot(p)
	// A whole cell of food leaving the view is dropped by cell index.
	far := a.spawnFood(Vec2{X: self.Head.X + 700, Y: self.Head.Y}, 1, 2, FoodAmbient)
	a.sendSnapshot(p)
	self.Head.X -= 900
	self.Mass = a.cfg.StartMass
	self.ZoomUntil, self.AntiZoomUntil = 0, 0
	self.viewFactor = 0
	a.sendSnapshot(p)
	_ = far
	a.sendLeaderboard(true)
	a.sendSnapshot(p) // leaderboard rides in the snapshot
	a.sendLeaderboard(true)
	a.sendSnapshot(p) // names omitted the second time
	// Back in view of a visible other, which then dies: the next snapshot
	// lists it in its deaths block.
	self.Head.X += 900
	other.InvisUntil = 0
	advance(3)
	a.sendSnapshot(p)
	a.deaths[other.ID] = 0
	advance(3)
	a.applyDeaths()
	a.sendSnapshot(p)
	conn.msgs = append(conn.msgs,
		a.encodeDeath(self.netID, other.netID, 1234, 2000, true, "Ölaf", 3, protocol.DeathCauseHeadOnSmaller, 33),
		a.encodeOrbBoom(Vec2{X: 12.5, Y: -7.25}, 120),
		a.encodeOrbReverse(self.netID, 12.5, -7.25, 2.4, 1.0),
		encodeKillNotice("Victim"),
		encodeOrbPickup(OrbTypeCake, 1000),
	)
	return cfg, conn.msgs
}

func TestProtocolFixtures(t *testing.T) {
	path := fixturePath()
	cfg, stream := buildFixtureStream(t)
	fresh := describeFixtures(t, cfg, stream)
	raw, _ := json.MarshalIndent(fresh, "", "  ")
	raw = append(raw, '\n')
	if os.Getenv("UPDATE_FIXTURES") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing fixtures (run with UPDATE_FIXTURES=1): %v", err)
	}
	if !bytes.Equal(committed, raw) {
		t.Fatal("encoders changed: regenerate fixtures (UPDATE_FIXTURES=1) and check the client decoder")
	}
	// The committed stream must exercise the features the client relies on.
	var msgs []fixtureMsg
	if err := json.Unmarshal(committed, &msgs); err != nil {
		t.Fatal(err)
	}
	var seeds, deltas, drops, orbs, mouths, hidden, deaths, boards, magnets int
	for _, m := range msgs {
		deaths += len(m.Deaths)
		if m.HasLeaderboard {
			boards++
		}
		for _, s := range m.Snakes {
			if !s.Self && s.Seed {
				seeds++
			} else if !s.Self && len(s.Points) > 0 {
				deltas++
			}
			if s.Magnet {
				magnets++
			}
		}
		if len(m.Orbs) > 0 {
			orbs++
		}
		if len(m.Mouths) > 0 {
			mouths++
		}
		if len(m.Removes) > 0 {
			drops++
		}
		for _, e := range m.Entries {
			if e.Hidden {
				hidden++
			}
		}
	}
	if seeds < 2 || deltas < 3 || drops < 2 || orbs < 2 || mouths < 3 || hidden < 1 || deaths < 1 || boards < 2 || magnets < 2 {
		t.Fatalf("fixture coverage: seeds=%d deltas=%d drops=%d orbs=%d mouths=%d hidden=%d deaths=%d boards=%d magnets=%d",
			seeds, deltas, drops, orbs, mouths, hidden, deaths, boards, magnets)
	}
}
