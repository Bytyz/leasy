package game

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"leasy/server/internal/protocol"
)

// Wire fixtures shared with the TypeScript client test
// (client/tests/protocol.test.ts). They are produced by the real server
// encoders; both decoders must agree with fixture.json.
//
// Regenerate after a protocol change: UPDATE_FIXTURES=1 go test ./internal/game -run Fixtures

type fixtureSnake struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Self      bool   `json:"self"`
	Emote     *uint8 `json:"emote,omitempty"`
	Invisible bool   `json:"invisible,omitempty"`
	Inverted  bool   `json:"inverted,omitempty"`
	Points    int    `json:"points"`
}

func makeFixtureSnake(id uint32, name string, flags uint16, emote uint8, hasEmote bool, points int) fixtureSnake {
	s := fixtureSnake{
		ID:        id,
		Name:      name,
		Self:      flags&protocol.FlagSelf != 0,
		Invisible: flags&protocol.FlagInvisible != 0,
		Inverted:  flags&protocol.FlagInverted != 0,
		Points:    points,
	}
	if hasEmote {
		e := emote
		s.Emote = &e
	}
	return s
}

type fixtureFoodUpdate struct {
	ID    uint32 `json:"id"`
	Value uint16 `json:"value"`
}

type fixtureOrb struct {
	ID   uint32  `json:"id"`
	Type uint8   `json:"type"`
	VX   float32 `json:"vx,omitempty"`
	VY   float32 `json:"vy,omitempty"`
}

type fixtureMsg struct {
	Kind              string              `json:"kind"`
	Data              string              `json:"data"` // base64
	PlayerID          uint32              `json:"playerId,omitempty"`
	Version           uint8               `json:"protocolVersion,omitempty"`
	Rank              uint16              `json:"rank,omitempty"`
	Total             uint16              `json:"total,omitempty"`
	RealPlayers       uint16              `json:"realPlayers,omitempty"`
	FoodReset         bool                `json:"foodReset,omitempty"`
	Snakes            []fixtureSnake      `json:"snakes,omitempty"`
	Adds              []uint32            `json:"adds,omitempty"`
	Removes           []uint32            `json:"removes,omitempty"`
	Updates           []fixtureFoodUpdate `json:"updates,omitempty"`
	Orbs              []fixtureOrb        `json:"orbs,omitempty"`
	OrbTotal          uint16              `json:"orbTotal,omitempty"`
	BonusRemaining    float32             `json:"bonusRemaining,omitempty"`
	InvisRemaining    float32             `json:"invisRemaining,omitempty"`
	ZoomRemaining     float32             `json:"zoomRemaining,omitempty"`
	AntiZoomRemaining float32             `json:"antiZoomRemaining,omitempty"`
	InvertRemaining   float32             `json:"invertRemaining,omitempty"`
	MagnetRemaining   float32             `json:"magnetRemaining,omitempty"`
	X                 float32             `json:"x,omitempty"`
	Y                 float32             `json:"y,omitempty"`
	Angle             float32             `json:"angle,omitempty"`
	Radius            float32             `json:"radius,omitempty"`
	SnakeID           uint32              `json:"snakeId,omitempty"`
	Freeze            float32             `json:"freeze,omitempty"`
	OrbType           uint8               `json:"orbType,omitempty"`
	Name              string              `json:"name,omitempty"`
}

func fixturePath() string {
	return filepath.Join("..", "..", "..", "protocol", "fixtures", "fixture.json")
}

func buildFixtures(t *testing.T) []fixtureMsg {
	a := NewArena(testConfig(), nil)
	conn := &flakyConn{}
	p := joinPlayer(a, 7, 0, conn)
	self := a.snakes[7]
	other := a.newSnake(300, "Ölaf", 4, true, Vec2{X: self.Head.X + 250, Y: self.Head.Y + 40}, 1, 90)
	a.addSnake(other)
	a.updateRanks()
	a.sendSnapshot(p) // identity for the other snake
	a.sendSnapshot(p) // identity omitted
	other.Emote = 7
	other.EmoteUntil = a.tick + 60
	a.sendSnapshot(p) // active emote bit + byte
	other.EmoteUntil = 0
	f := a.spawnFood(Vec2{X: self.Head.X + 30, Y: self.Head.Y}, 2, 3, FoodCorpse)
	a.sendSnapshot(p) // one add
	f.Value = 1.5
	a.foodGrid.cells[f.cell].version++
	a.sendSnapshot(p) // one value update (decayed pellet)
	a.removeFood(f)
	a.sendSnapshot(p) // one remove
	a.orbs = append(a.orbs, &Orb{
		ID:    77,
		Pos:   Vec2{X: self.Head.X + 90, Y: self.Head.Y + 30},
		Vel:   Vec2{X: 180, Y: 240},
		Type:  OrbTypeBomb,
		Alive: true,
	})
	a.sendSnapshot(p) // one visible orb
	a.applyOrbSpeedBonus(self, orbSpeedBonusKindUp)
	a.sendSnapshot(p) // active speed bonus with remaining time
	conn.fail = 1
	a.sendSnapshot(p) // dropped -> next one resets food
	a.sendSnapshot(p)
	a.applyOrbInvis(self)
	a.sendSnapshot(p) // active invisibility bit + remaining time
	a.applyOrbZoom(self)
	a.sendSnapshot(p)  // active zoom bonus + remaining time
	self.ZoomUntil = 0 // simulate zoom expiry before collecting anti-zoom (opposites neutralize)
	a.applyOrbAntiZoom(self)
	a.sendSnapshot(p) // active anti-zoom bonus + remaining time
	a.applyOrbInvert(self)
	a.sendSnapshot(p) // active control-inversion bonus + remaining time
	a.applyOrbMagnet(self)
	a.sendSnapshot(p) // active magnet bonus + remaining time

	identities := map[uint32]string{}
	var out []fixtureMsg
	for _, m := range conn.msgs {
		fm := fixtureMsg{Data: base64.StdEncoding.EncodeToString(m)}
		switch m[0] {
		case protocol.MsgWelcome:
			fm.Kind = "welcome"
			fm.PlayerID = binary.LittleEndian.Uint32(m[1:5])
			fm.Version = m[len(m)-1]
		case protocol.MsgSnapshot:
			fm.Kind = "snapshot"
			d := decodeSnapshot(t, m)
			fm.Rank = d.rank
			fm.Total = d.total
			fm.RealPlayers = d.realPlayers
			fm.FoodReset = d.flags&protocol.SnapFoodReset != 0
			for _, s := range d.snakes {
				if s.identity {
					identities[s.id] = s.name
				}
				fm.Snakes = append(fm.Snakes, makeFixtureSnake(s.id, identities[s.id], s.flags, s.emote, s.hasEmote, s.points))
			}
			fm.Adds, fm.Removes = d.adds, d.removes
			for _, u := range d.updates {
				fm.Updates = append(fm.Updates, fixtureFoodUpdate{ID: u.id, Value: u.value})
			}
			for _, o := range d.orbs {
				fm.Orbs = append(fm.Orbs, fixtureOrb{ID: o.id, Type: o.typ, VX: float32(o.vx), VY: float32(o.vy)})
			}
			fm.OrbTotal = d.orbTotal
			fm.BonusRemaining = d.bonusRemaining
			fm.InvisRemaining = d.invisRemaining
			fm.ZoomRemaining = d.zoomRemaining
			fm.AntiZoomRemaining = d.antiZoomRemaining
			fm.InvertRemaining = d.invertRemaining
			fm.MagnetRemaining = d.magnetRemaining
		default:
			continue
		}
		out = append(out, fm)
	}
	boom := a.encodeOrbBoom(Vec2{X: 12.5, Y: -7.25}, 120)
	out = append(out, fixtureMsg{
		Kind:   "orbBoom",
		Data:   base64.StdEncoding.EncodeToString(boom),
		X:      12.5,
		Y:      -7.25,
		Radius: 120,
	})
	rev := a.encodeOrbReverse(7, 12.5, -7.25, 2.4, 1.0)
	out = append(out, fixtureMsg{
		Kind:    "orbReverse",
		Data:    base64.StdEncoding.EncodeToString(rev),
		SnakeID: 7,
		X:       12.5,
		Y:       -7.25,
		Angle:   2.4,
		Freeze:  1.0,
	})
	kill := encodeKillNotice("Victim")
	out = append(out, fixtureMsg{
		Kind: "killNotice",
		Data: base64.StdEncoding.EncodeToString(kill),
		Name: "Victim",
	})
	pickup := encodeOrbPickup(OrbTypeCake)
	out = append(out, fixtureMsg{
		Kind:    "orbPickup",
		Data:    base64.StdEncoding.EncodeToString(pickup),
		OrbType: OrbTypeCake,
	})
	return out
}

func TestProtocolFixtures(t *testing.T) {
	path := fixturePath()
	if os.Getenv("UPDATE_FIXTURES") == "1" {
		msgs := buildFixtures(t)
		raw, _ := json.MarshalIndent(msgs, "", "  ")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing fixtures (run with UPDATE_FIXTURES=1): %v", err)
	}
	var committed []fixtureMsg
	if err := json.Unmarshal(raw, &committed); err != nil {
		t.Fatal(err)
	}
	// The committed bytes must decode to the committed expectations, and the
	// current encoders must still produce the same message layout.
	identities := map[uint32]string{}
	for i, fm := range committed {
		data, err := base64.StdEncoding.DecodeString(fm.Data)
		if err != nil {
			t.Fatal(err)
		}
		if fm.Kind == "orbBoom" {
			if len(data) != 1+12 || data[0] != protocol.MsgOrbBoom {
				t.Fatalf("fixture %d bad orbBoom payload", i)
			}
			continue
		}
		if fm.Kind == "orbReverse" {
			if len(data) != 1+4+16 || data[0] != protocol.MsgOrbReverse {
				t.Fatalf("fixture %d bad orbReverse payload", i)
			}
			continue
		}
		if fm.Kind == "killNotice" {
			if len(data) < 1+1 || data[0] != protocol.MsgKillNotice {
				t.Fatalf("fixture %d bad killNotice payload", i)
			}
			continue
		}
		if fm.Kind == "orbPickup" {
			if len(data) != 2 || data[0] != protocol.MsgOrbPickup || data[1] != fm.OrbType {
				t.Fatalf("fixture %d bad orbPickup payload", i)
			}
			continue
		}
		if fm.Kind != "snapshot" {
			continue
		}
		d := decodeSnapshot(t, data)
		var snakes []fixtureSnake
		for _, s := range d.snakes {
			if s.identity {
				identities[s.id] = s.name
			}
			snakes = append(snakes, makeFixtureSnake(s.id, identities[s.id], s.flags, s.emote, s.hasEmote, s.points))
		}
		var orbs []fixtureOrb
		for _, o := range d.orbs {
			orbs = append(orbs, fixtureOrb{ID: o.id, Type: o.typ, VX: float32(o.vx), VY: float32(o.vy)})
		}
		if !reflect.DeepEqual(snakes, fm.Snakes) || !reflect.DeepEqual(orbs, fm.Orbs) || d.orbTotal != fm.OrbTotal ||
			d.bonusRemaining != fm.BonusRemaining || d.invisRemaining != fm.InvisRemaining ||
			d.zoomRemaining != fm.ZoomRemaining || d.antiZoomRemaining != fm.AntiZoomRemaining ||
			d.invertRemaining != fm.InvertRemaining || d.magnetRemaining != fm.MagnetRemaining || d.realPlayers != fm.RealPlayers ||
			(d.flags&protocol.SnapFoodReset != 0) != fm.FoodReset ||
			d.rank != fm.Rank || d.total != fm.Total || len(d.updates) != len(fm.Updates) {
			t.Fatalf("fixture %d decodes differently: %+v vs %+v (rank %d/%d vs %d/%d)", i, snakes, fm.Snakes, d.rank, d.total, fm.Rank, fm.Total)
		}
	}
	fresh := buildFixtures(t)
	if len(fresh) != len(committed) {
		t.Fatalf("encoder now produces %d messages, fixtures have %d: regenerate", len(fresh), len(committed))
	}
	for i := range fresh {
		if fresh[i].Kind != committed[i].Kind || len(fresh[i].Snakes) != len(committed[i].Snakes) ||
			len(fresh[i].Orbs) != len(committed[i].Orbs) || fresh[i].OrbTotal != committed[i].OrbTotal ||
			fresh[i].BonusRemaining != committed[i].BonusRemaining || fresh[i].InvisRemaining != committed[i].InvisRemaining ||
			fresh[i].ZoomRemaining != committed[i].ZoomRemaining || fresh[i].AntiZoomRemaining != committed[i].AntiZoomRemaining ||
			fresh[i].InvertRemaining != committed[i].InvertRemaining ||
			fresh[i].MagnetRemaining != committed[i].MagnetRemaining || fresh[i].RealPlayers != committed[i].RealPlayers {
			t.Fatalf("message %d layout changed: regenerate fixtures and update the client", i)
		}
	}
}
