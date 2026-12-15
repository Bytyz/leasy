package game

import (
	"math"
	"strconv"
)

// BotDifficulty controls how well a bot avoids danger and finds food.
type BotDifficulty uint8

const (
	BotDumb BotDifficulty = iota
	BotMedium
	BotSmart
	BotDifficultyCount
)

func (d BotDifficulty) String() string {
	switch d {
	case BotDumb:
		return "dumb"
	case BotMedium:
		return "medium"
	case BotSmart:
		return "smart"
	default:
		return "unknown"
	}
}

// botNames are ordinary-looking player handles. Bots must not stand out as
// "Bot 1", "Bot 2", etc. on the leaderboard or in kill messages.
var botNames = []string{
	"Alex", "Mia", "Leo", "Nina", "Max", "Kira",
	"Sam", "Ivy", "Noah", "Luna", "Finn", "Zoe",
	"Ryan", "Ella", "Kai", "Ava", "Liam", "Ruby",
	"Owen", "Skye", "Jade", "Cole", "Iris", "Milo",
	"Nova", "Rex", "Vera", "Duke", "Lara", "Rory",
	"Tess", "Jax", "Maya", "Neo", "Elsa", "Cody",
	"Lily", "Ezra", "Nora", "Troy", "Sage", "Luca",
	"Faye", "Dean", "Opal", "Hugo", "Will", "Anna",
	"Erik", "Gina", "Paul", "Sara", "Theo", "Tina",
	"Vlad", "Yuri", "Sasha", "Oleg", "Ivan", "Nick",
	"Kate", "Julia", "Mark", "Denis", "Artem", "Roman",
	"Pavel", "Igor", "Shadow", "Frost", "Blaze", "Viper",
	"Ghost", "Storm", "Pixel", "Turbo", "Ninja", "Dragon",
	"Falcon", "Wolf", "Tiger", "Hawk", "Raven", "Cobra",
	"Lynx", "Puma", "Orbit", "Comet", "Nebula", "Quantum",
	"Vector", "Echo", "Titan", "Atlas", "Onyx", "Neon",
	"Glitch", "Rogue", "Sonic", "Mystic", "Cosmic", "Venom",
	"Fury", "Spark", "Dash", "Ace", "Bolt", "Flame",
	"Ice", "Sky", "Star", "Moon", "Sun", "Cloud",
	"River", "Stone", "Arrow", "Blade", "Crown", "King",
	"Queen", "Boss", "Epic", "Legend", "Hero", "Champ",
	"Sniper", "Rider", "Hunter", "Slayer", "Wizard", "Knight",
	"Pilot", "Racer", "Pirate", "Viking", "Samurai", "Bandit",
	"Outlaw", "Rebel", "Scout", "Ranger", "KiraPirate", "AtlasRoman",
	"VikingOpal", "OwenVenom", "QueenNeo", "HawkElsa", "TroyBlaze", "LunaAtlas",
	"IvanBlade", "RyanBoss", "EpicRyan", "SashaBolt", "TheoRogue", "VeraBlade",
	"PumaRuby", "OutlawElla", "SniperAlex", "PirateAva", "KnightArtem", "VladBandit",
	"AlexMystic", "RiderNina", "RavenOleg", "HunterLiam", "KingOleg", "RiderCole",
	"NoraFlame", "OnyxLuna", "TigerTina", "RiderNoah", "VectorLeo", "CodyDragon",
	"QuantumLiam", "LilyRider", "RexHunter", "VladComet", "GinaAce", "HugoCosmic",
	"RacerNeo", "ViperIvy", "VeraNinja", "VikingEzra", "PumaArtem", "VenomRoman",
	"DashIgor", "JuliaTurbo", "StormSkye", "KaiRacer",
}

// botRoster returns n unique, shuffled bot names. If the pool is exhausted,
// numeric suffixes keep names distinct while still looking human.
func (a *Arena) botRoster(n int) []string {
	pool := append([]string(nil), botNames...)
	a.rng.Shuffle(len(pool), func(i, j int) {
		pool[i], pool[j] = pool[j], pool[i]
	})
	names := make([]string, n)
	for i := range names {
		if i < len(pool) {
			names[i] = pool[i]
		} else {
			names[i] = pool[i%len(pool)] + strconv.Itoa(i/len(pool)+1)
		}
	}
	return names
}

// botDifficultyForIndex spreads the roster evenly across the three skill
// levels: with 150 bots that is exactly 50 dumb, 50 medium and 50 smart.
func botDifficultyForIndex(i int) BotDifficulty {
	return BotDifficulty(i % int(BotDifficultyCount))
}

func (a *Arena) turnToCenter(s *Snake, jitter float64) {
	toCenter := math.Atan2(-s.Head.Y, -s.Head.X)
	s.TargetAngle = normalizeAngle(toCenter + (a.rng.Float64()-0.5)*jitter)
	s.Boost = false
}

// nearestDanger looks at a point ahead of the head and returns the closest
// other snake segment that is too close for comfort.
func (a *Arena) nearestDanger(s *Snake, lookAhead, clearance, queryR float64) (Vec2, bool) {
	radius := s.Radius(a.cfg)
	ahead := Vec2{
		X: s.Head.X + math.Cos(s.Angle)*(radius+lookAhead),
		Y: s.Head.Y + math.Sin(s.Angle)*(radius+lookAhead),
	}
	items := a.segGrid.query(ahead.X, ahead.Y, queryR, a.botSegScratch)
	bestDist := math.MaxFloat64
	var best Vec2
	for _, e := range items {
		if e.SnakeID == s.ID || e.Dist >= clearance {
			continue
		}
		if e.Dist < bestDist {
			bestDist = e.Dist
			best = Vec2{X: (e.X1 + e.X2) * 0.5, Y: (e.Y1 + e.Y2) * 0.5}
		}
	}
	a.botSegScratch = items[:0]
	return best, bestDist < math.MaxFloat64
}

// bestFood picks the nearest pellet for simple bots, or the best
// value-per-distance pellet for smart bots.
func (a *Arena) bestFood(s *Snake, radius float64, valueAware bool) *Food {
	items := a.foodGrid.query(s.Head.X, s.Head.Y, radius, a.botFoodScratch)
	var best *Food
	bestScore := -math.MaxFloat64
	for _, f := range items {
		if !f.Alive {
			continue
		}
		d2 := dist2(s.Head, f.Pos)
		score := -d2
		if valueAware {
			score = f.Value / (math.Sqrt(d2) + 24)
		}
		if best == nil || score > bestScore {
			best = f
			bestScore = score
		}
	}
	a.botFoodScratch = items[:0]
	return best
}

// smartEscapeAngle evaluates several escape headings and picks the one with
// the most free space, while leaning back toward the arena.
func (a *Arena) smartEscapeAngle(s *Snake, danger Vec2) float64 {
	away := math.Atan2(s.Head.Y-danger.Y, s.Head.X-danger.X)
	radius := s.Radius(a.cfg)
	bestAngle := away
	bestClearance := -math.MaxFloat64
	for _, offset := range [...]float64{0, -0.35, 0.35, -0.75, 0.75, -1.2, 1.2} {
		angle := normalizeAngle(away + offset)
		probe := Vec2{
			X: s.Head.X + math.Cos(angle)*(radius+220),
			Y: s.Head.Y + math.Sin(angle)*(radius+220),
		}
		items := a.segGrid.query(probe.X, probe.Y, 220, a.botSegScratch)
		clearance := 1200.0
		for _, e := range items {
			if e.SnakeID == s.ID {
				continue
			}
			if e.Dist < clearance {
				clearance = e.Dist
			}
		}
		a.botSegScratch = items[:0]
		if d := math.Hypot(probe.X, probe.Y); d > a.cfg.ArenaRadius*0.82 {
			clearance -= d - a.cfg.ArenaRadius*0.82
		}
		if clearance > bestClearance {
			bestClearance = clearance
			bestAngle = angle
		}
	}
	return bestAngle
}

func (a *Arena) thinkDumb(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.cfg.ArenaRadius*0.93 {
		a.turnToCenter(s, 0.9)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/2)
		return
	}

	// Dumb bots often miss the danger right in front of them.
	if a.rng.Float64() < 0.35 {
		if danger, ok := a.nearestDanger(s, 45, s.Radius(a.cfg)+40, 100); ok {
			away := math.Atan2(s.Head.Y-danger.Y, s.Head.X-danger.X)
			s.TargetAngle = normalizeAngle(away + (a.rng.Float64()-0.5)*1.1)
			s.Boost = false
			b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate/2))
			return
		}
	}

	if a.rng.Float64() < 0.45 {
		if food := a.bestFood(s, 450, false); food != nil {
			s.TargetAngle = math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X)
			s.Boost = a.rng.Float64() < 0.04 && s.Mass > a.cfg.MinBoostMass*2
			b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
			return
		}
	}

	s.TargetAngle = normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*2.2)
	s.Boost = a.rng.Float64() < 0.03 && s.Mass > a.cfg.MinBoostMass*2
	b.NextThink = a.tick + uint64(a.cfg.TickRate+a.rng.Intn(a.cfg.TickRate*2))
}

func (a *Arena) thinkMedium(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.cfg.ArenaRadius*0.86 {
		a.turnToCenter(s, 0)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/2)
		return
	}
	if distFromCenter > a.cfg.ArenaRadius*0.68 {
		a.turnToCenter(s, 0.7)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
		return
	}

	if danger, ok := a.nearestDanger(s, 150, s.Radius(a.cfg)+110, 180); ok {
		away := math.Atan2(s.Head.Y-danger.Y, s.Head.X-danger.X)
		s.TargetAngle = normalizeAngle(away + (a.rng.Float64()-0.5)*0.55)
		s.Boost = false
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}

	if a.rng.Float64() < 0.7 {
		if food := a.bestFood(s, 900, false); food != nil {
			s.TargetAngle = math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X)
			s.Boost = a.rng.Float64() < 0.1 && s.Mass > a.cfg.MinBoostMass*2
			b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
			return
		}
	}

	s.TargetAngle = a.rng.Float64() * 2 * math.Pi
	s.Boost = a.rng.Float64() < 0.08 && s.Mass > a.cfg.MinBoostMass*2
	b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate*2))
}

func (a *Arena) thinkSmart(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.cfg.ArenaRadius*0.80 {
		a.turnToCenter(s, 0.3)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}
	if distFromCenter > a.cfg.ArenaRadius*0.70 {
		a.turnToCenter(s, 0.5)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}

	radius := s.Radius(a.cfg)
	if danger, ok := a.nearestDanger(s, 230, radius+160, 260); ok {
		s.TargetAngle = a.smartEscapeAngle(s, danger)
		s.Boost = s.Mass > a.cfg.MinBoostMass*2 && a.rng.Float64() < 0.5
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4+a.rng.Intn(a.cfg.TickRate/4))
		return
	}
	if danger, ok := a.nearestDanger(s, 90, radius+90, 160); ok {
		s.TargetAngle = a.smartEscapeAngle(s, danger)
		s.Boost = s.Mass > a.cfg.MinBoostMass*1.5
		b.NextThink = a.tick + uint64(a.cfg.TickRate/6)
		return
	}

	if a.rng.Float64() < 0.9 {
		if food := a.bestFood(s, 1500, true); food != nil {
			if math.Hypot(food.Pos.X, food.Pos.Y) < a.cfg.ArenaRadius*0.9 {
				d := math.Sqrt(dist2(s.Head, food.Pos))
				s.TargetAngle = math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X)
				s.Boost = s.Mass > a.cfg.MinBoostMass*2.5 && d > 700 && a.rng.Float64() < 0.25
				b.NextThink = a.tick + uint64(a.cfg.TickRate/3+a.rng.Intn(a.cfg.TickRate/3))
				return
			}
		}
	}

	// Smooth wander instead of the sharp random turns used by dumber bots.
	s.TargetAngle = normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*1.1)
	s.Boost = false
	b.NextThink = a.tick + uint64(a.cfg.TickRate/3+a.rng.Intn(a.cfg.TickRate/3))
}
