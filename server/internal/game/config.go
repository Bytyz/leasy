package game

import (
	"fmt"
	"math"
	"time"
)

const SkinCount = 20

// Config contains the simulation tunables. The same values are sent to the
// client in the Welcome message so that prediction matches the server.
type Config struct {
	MaxPlayers   int
	TickRate     int
	SnapshotRate int

	ArenaRadius float64
	Bots        int
	Seed        int64

	StartMass       float64
	MinBoostMass    float64
	BaseSpeed       float64
	BoostSpeed      float64
	TurnRate        float64
	BoostDrain      float64 // maximum (cap) fraction of mass drained per second while boosting; grows with length to this cap
	RadiusBase      float64
	RadiusScale     float64
	SpacingFactor   float64
	BaseSegments    int
	SegmentsPerMass float64
	MaxSegments     int

	StopDuration float64 // RMB 0.5x slow duration in seconds
	StopCooldown float64 // seconds until the slow ability can be used again

	FoodDensity float64 // world units^2 per food pellet
	ViewRadius  float64

	// Anti-cheat for client eat requests: the pellet must touch the server
	// head path of the last EatHistoryTicks ticks or the next EatLeadTicks
	// ticks of straight travel, plus EatSlack world units.
	EatSlack        float64
	EatHistoryTicks int
	EatLeadTicks    int
	EatRatePerSec   float64 // token bucket for MsgEat per player

	// DisconnectGrace: a live snake whose connection dropped keeps moving
	// straight for this many seconds. Reconnecting with the same profile
	// resumes it; otherwise it dies like any other snake (corpse + stats).
	DisconnectGrace float64
	// IdleKick: dead players who stay in the menu longer than this many
	// seconds are disconnected so they do not hold an arena slot.
	IdleKick float64
	// MaxVisibleSnakes caps remote snakes per snapshot; snakes closer than
	// DangerRadius are always sent regardless of the byte budget.
	MaxVisibleSnakes int
	DangerRadius     float64
	SnapshotBudget   int // soft byte budget per snapshot for snake bodies
}

func DefaultConfig() Config {
	return Config{
		MaxPlayers:   1000,
		TickRate:     30,
		SnapshotRate: 10,

		ArenaRadius: 16000,
		// Total AI snakes, split evenly between medium, smart and pro.
		Bots: 150,

		StartMass:       30,
		MinBoostMass:    20,
		BaseSpeed:       180,
		BoostSpeed:      320,
		TurnRate:        4.16, // 6.5 * 0.8 * 0.8: two 20% reductions
		BoostDrain:      0.05,
		RadiusBase:      7,
		RadiusScale:     1.05,
		SpacingFactor:   0.6,
		BaseSegments:    14,
		SegmentsPerMass: 0.275,
		MaxSegments:     160,

		StopDuration: 1,
		StopCooldown: 6,

		FoodDensity: 28000,
		ViewRadius:  2200,

		EatSlack:        4,
		EatHistoryTicks: 8,
		EatLeadTicks:    3,
		EatRatePerSec:   40,

		DisconnectGrace: 5,
		IdleKick:        120,

		MaxVisibleSnakes: 48,
		DangerRadius:     700,
		SnapshotBudget:   4500,
	}
}

func (c Config) Validate() error {
	if c.MaxPlayers < 1 || c.MaxPlayers > 5000 {
		return fmt.Errorf("max players must be in 1..5000")
	}
	if c.TickRate < 10 || c.TickRate > 60 {
		return fmt.Errorf("tick rate must be in 10..60")
	}
	if c.SnapshotRate < 1 || c.SnapshotRate > c.TickRate {
		return fmt.Errorf("snapshot rate must be in 1..tick rate")
	}
	if c.ArenaRadius < 1000 {
		return fmt.Errorf("arena radius must be >= 1000")
	}
	if c.Bots < 0 {
		return fmt.Errorf("bots must be >= 0")
	}
	if c.StartMass <= 0 || c.MinBoostMass <= 0 || c.MinBoostMass > c.StartMass {
		return fmt.Errorf("invalid mass settings")
	}
	if c.BaseSpeed <= 0 || c.BoostSpeed < c.BaseSpeed {
		return fmt.Errorf("invalid speed settings")
	}
	if c.TurnRate <= 0 || c.BoostDrain < 0 {
		return fmt.Errorf("invalid turn/boost settings")
	}
	if c.RadiusBase <= 0 || c.RadiusScale <= 0 || c.SpacingFactor <= 0 {
		return fmt.Errorf("invalid body settings")
	}
	if c.BaseSegments < 4 || c.MaxSegments < c.BaseSegments || c.SegmentsPerMass < 0 {
		return fmt.Errorf("invalid segment settings")
	}
	if c.FoodDensity <= 0 || c.ViewRadius <= 0 {
		return fmt.Errorf("invalid food/view settings")
	}
	if c.StopDuration < 0 || c.StopCooldown < 0 {
		return fmt.Errorf("invalid stop settings")
	}
	if c.EatSlack < 0 || c.EatHistoryTicks < 1 || c.EatLeadTicks < 0 || c.EatRatePerSec <= 0 {
		return fmt.Errorf("invalid eat validation settings")
	}
	if c.DisconnectGrace < 0 || c.IdleKick <= 0 {
		return fmt.Errorf("invalid disconnect settings")
	}
	if c.MaxVisibleSnakes < 1 || c.DangerRadius <= 0 || c.SnapshotBudget < 512 {
		return fmt.Errorf("invalid snapshot visibility settings")
	}
	return nil
}

// StopTicks is how many simulation ticks the RMB slow lasts.
func (c Config) StopTicks() uint64 {
	n := int(math.Round(c.StopDuration * float64(c.TickRate)))
	if n < 1 {
		n = 1
	}
	return uint64(n)
}

// StopCooldownTicks is the number of ticks between stop activations.
func (c Config) StopCooldownTicks() uint64 {
	n := int(math.Round(c.StopCooldown * float64(c.TickRate)))
	if n < 1 {
		n = 1
	}
	return uint64(n)
}

func (c Config) secondsToTicks(sec float64) uint64 {
	n := int(math.Round(sec * float64(c.TickRate)))
	if n < 0 {
		n = 0
	}
	return uint64(n)
}

func (c Config) TickDuration() time.Duration {
	return time.Second / time.Duration(c.TickRate)
}

// SnapshotEvery is the number of simulation ticks between snapshots.
func (c Config) SnapshotEvery() int {
	n := c.TickRate / c.SnapshotRate
	if n < 1 {
		n = 1
	}
	return n
}

func (c Config) FoodTarget() int {
	area := math.Pi * c.ArenaRadius * c.ArenaRadius
	n := int(area / c.FoodDensity)
	if n < 200 {
		n = 200
	}
	return n * foodBaseMultiplier
}
