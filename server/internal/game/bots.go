package game

import (
	"math"
	"strconv"
)

// BotDifficulty controls how well a bot avoids danger and finds food.
type BotDifficulty uint8

const (
	BotMedium BotDifficulty = iota
	BotSmart
	BotPro
	BotSuper
	BotDifficultyCount
)

func (d BotDifficulty) String() string {
	switch d {
	case BotMedium:
		return "medium"
	case BotSmart:
		return "smart"
	case BotPro:
		return "pro"
	case BotSuper:
		return "super"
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
	"Outlaw", "Rebel", "Scout", "Ranger",
}

const maxBotNameLen = 16 // matches the player nickname limit

func (a *Arena) botDigitSeparator() string {
	seps := [...]string{"-", "_", " "}
	return seps[a.rng.Intn(len(seps))]
}

// randomBotName decorates a base name the way real players do: plain, with
// digits before/after (optionally separated by '-', '_' or a space), or by
// joining two names into one.
func (a *Arena) randomBotName(base string, pool []string) string {
	roll := a.rng.Intn(100)
	switch {
	case roll < 32:
		return base
	case roll < 50:
		return base + strconv.Itoa(1+a.rng.Intn(9999))
	case roll < 57:
		return strconv.Itoa(1+a.rng.Intn(99)) + base
	case roll < 64:
		return strconv.Itoa(1+a.rng.Intn(99)) + a.botDigitSeparator() + base
	case roll < 79:
		return base + a.botDigitSeparator() + strconv.Itoa(1+a.rng.Intn(999))
	default:
		other := pool[a.rng.Intn(len(pool))]
		if other == base {
			return ""
		}
		seps := [...]string{"", "-", "_", " "}
		sep := seps[a.rng.Intn(len(seps))]
		return base + sep + other
	}
}

// botRoster returns n unique, shuffled, human-looking bot names. Candidates
// are retried if they collide or exceed the player nickname length limit.
// Reserved names (the selected super-bot names) are never reused.
func (a *Arena) botRoster(n int, reserved ...string) []string {
	pool := append([]string(nil), botNames...)
	a.rng.Shuffle(len(pool), func(i, j int) {
		pool[i], pool[j] = pool[j], pool[i]
	})
	names := make([]string, 0, n)
	seen := make(map[string]struct{}, n+len(reserved))
	for _, name := range reserved {
		seen[name] = struct{}{}
	}
	for i := 0; i < n; i++ {
		base := pool[i%len(pool)]
		name := ""
		for attempt := 0; attempt < 24; attempt++ {
			candidate := a.randomBotName(base, pool)
			if candidate == "" || len(candidate) > maxBotNameLen {
				continue
			}
			if _, exists := seen[candidate]; exists {
				continue
			}
			name = candidate
			break
		}
		if name == "" {
			// Deterministic fallback: base plus a numeric suffix that fits.
			for num := i + 1; ; num++ {
				digits := strconv.Itoa(num)
				maxBase := maxBotNameLen - len(digits)
				if maxBase < 0 {
					maxBase = 0
				}
				trimmed := base
				if len(trimmed) > maxBase {
					trimmed = trimmed[:maxBase]
				}
				candidate := trimmed + digits
				if len(candidate) <= maxBotNameLen {
					if _, exists := seen[candidate]; !exists {
						name = candidate
						break
					}
				}
			}
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

// The roster starts with three super bots; the remaining bots are split
// evenly across medium/smart/pro (with 150 bots: 3 super, 49 medium,
// 49 smart and 49 pro).
const botSuperCount = 3

// Super bots use recognizable popular AI model names, re-rolled for each
// roster so different server starts feature different sets of three.
var superBotNamePool = []string{
	"Llama", "Qwen", "Gemma", "Mistral", "DeepSeek",
	"Grok", "Claude", "Nemotron", "Falcon", "Vicuna",
	"Midjourney", "Sora", "Flux", "Kandinsky", "DALL-E",
	"Imagen", "Kling", "Runway", "Suno", "Udio",
	"Whisper", "Bark", "GPT-4o", "Sonnet", "Haiku",
	"Opus", "Titan", "Orion", "Perplexity", "Copilot",
}

func (a *Arena) pickSuperBotNames() []string {
	pool := append([]string(nil), superBotNamePool...)
	a.rng.Shuffle(len(pool), func(i, j int) {
		pool[i], pool[j] = pool[j], pool[i]
	})
	n := botSuperCount
	if n > len(pool) {
		n = len(pool)
	}
	return pool[:n]
}

func botDifficultyForIndex(i int) BotDifficulty {
	if i < botSuperCount {
		return BotSuper
	}
	switch (i - botSuperCount) % 3 {
	case 1:
		return BotSmart
	case 2:
		return BotPro
	default:
		return BotMedium
	}
}

// Bot steering is smoothed over time so frequent decisions (food hops,
// danger checks) do not snap the target heading or flicker boost on/off.
const (
	botSteerTau     = 0.18 // seconds
	botSteerMaxRate = 4.2  // rad/s target-heading slew cap
	// Human-like decision rate: at most 3 think/action updates per second.
	botActionsPerSecond = 3
	// Super bots react much faster (professional-player reflexes).
	botSuperActionsPerSecond = 10
	// Pellets at or above this value (bigger corpse chunks) are prioritized
	// over small ambient/boost pellets whenever they are in view.
	botLargeFoodValue = 0.75
)

func (a *Arena) turnToCenter(b *Bot, s *Snake, jitter float64) {
	toCenter := math.Atan2(-s.Head.Y, -s.Head.X)
	b.WantAngle = normalizeAngle(toCenter + (a.rng.Float64()-0.5)*jitter)
	b.WantBoost = false
	b.HasWant = true
}

func (a *Arena) applyBotControl(b *Bot, s *Snake, dt float64) {
	if !b.HasWant {
		b.WantAngle = s.TargetAngle
		b.HasWant = true
	}
	diff := angleDelta(s.TargetAngle, b.WantAngle)
	step := diff * (1 - math.Exp(-dt/botSteerTau))
	maxStep := botSteerMaxRate * dt
	if step > maxStep {
		step = maxStep
	} else if step < -maxStep {
		step = -maxStep
	}
	s.TargetAngle = normalizeAngle(s.TargetAngle + step)

	// Keep boost decisions stable for 0.5-1.5 s so speed never flickers every
	// think tick; super bots get much shorter, tactical boost bursts and can
	// drop boost immediately when their safety planner decides it is unsafe.
	wantBoost := b.WantBoost
	if s.Mass <= a.cfg.MinBoostMass || (b.Difficulty == BotSuper && s.Mass > superBoostMaxMass) {
		wantBoost = false
	}
	if b.Difficulty == BotSuper && !wantBoost {
		if s.Boost {
			s.Boost = false
		}
		b.BoostLockUntil = a.tick
	} else if a.tick >= b.BoostLockUntil && wantBoost != s.Boost {
		s.Boost = wantBoost
		hold := a.cfg.TickRate/2 + a.rng.Intn(a.cfg.TickRate)
		if b.Difficulty == BotSuper {
			hold = a.cfg.TickRate/4 + a.rng.Intn(a.cfg.TickRate/4+1)
		}
		b.BoostLockUntil = a.tick + uint64(hold)
	}
	if s.Mass <= a.cfg.MinBoostMass {
		s.Boost = false
	}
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

// bestFood picks the nearest pellet for medium bots among small food, or the
// best value-per-distance pellet for smart/pro bots. Any nearby large pellet
// (corpse chunk) takes priority for every difficulty. Pellets beyond
// maxCenterRadius are ignored so bots do not chase food into the wall.
func (a *Arena) bestFood(s *Snake, radius float64, valueAware bool, maxCenterRadius float64) *Food {
	items := a.foodGrid.query(s.Head.X, s.Head.Y, radius, a.botFoodScratch)
	var bestSmall, bestLarge *Food
	smallScore := -math.MaxFloat64
	largeScore := -math.MaxFloat64
	maxCenter2 := maxCenterRadius * maxCenterRadius
	cosA, sinA := math.Cos(s.Angle), math.Sin(s.Angle)
	for _, f := range items {
		if !f.Alive {
			continue
		}
		if maxCenterRadius > 0 && f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y > maxCenter2 {
			continue
		}
		dx, dy := f.Pos.X-s.Head.X, f.Pos.Y-s.Head.Y
		d2 := dx*dx + dy*dy
		dist := math.Sqrt(d2)
		align := 0.0
		if dist > 1e-6 {
			align = (dx*cosA + dy*sinA) / dist // -1..1, positive ahead
		}
		large := f.Value >= botLargeFoodValue
		var score float64
		if large || valueAware {
			score = f.Value / (dist + 24) * (1 + 0.32*align)
		} else {
			score = -d2 * (1 - 0.28*align)
		}
		if large {
			if bestLarge == nil || score > largeScore {
				bestLarge = f
				largeScore = score
			}
		} else if bestSmall == nil || score > smallScore {
			bestSmall = f
			smallScore = score
		}
	}
	a.botFoodScratch = items[:0]
	if bestLarge != nil {
		return bestLarge
	}
	return bestSmall
}

var (
	smartEscapeOffsets = [...]float64{0, -0.35, 0.35, -0.75, 0.75, -1.2, 1.2}
	proEscapeOffsets   = [...]float64{0, -0.25, 0.25, -0.55, 0.55, -0.9, 0.9, -1.25, 1.25, -1.6, 1.6}
)

// bestEscapeAngle evaluates several escape headings and picks the one with
// the most free space, while leaning back toward the arena.
func (a *Arena) bestEscapeAngle(s *Snake, danger Vec2, probeDist, probeRadius, wallFrac float64, offsets []float64) float64 {
	away := math.Atan2(s.Head.Y-danger.Y, s.Head.X-danger.X)
	radius := s.Radius(a.cfg)
	bestAngle := away
	bestClearance := -math.MaxFloat64
	for _, offset := range offsets {
		angle := normalizeAngle(away + offset)
		probe := Vec2{
			X: s.Head.X + math.Cos(angle)*(radius+probeDist),
			Y: s.Head.Y + math.Sin(angle)*(radius+probeDist),
		}
		items := a.segGrid.query(probe.X, probe.Y, probeRadius, a.botSegScratch)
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
		if d := math.Hypot(probe.X, probe.Y); d > a.arenaRadius*wallFrac {
			clearance -= d - a.arenaRadius*wallFrac
		}
		if clearance > bestClearance {
			bestClearance = clearance
			bestAngle = angle
		}
	}
	return bestAngle
}

func (a *Arena) thinkMedium(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.arenaRadius*0.86 {
		a.turnToCenter(b, s, 0)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/2)
		return
	}
	if distFromCenter > a.arenaRadius*0.68 {
		a.turnToCenter(b, s, 0.7)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
		return
	}

	if danger, ok := a.nearestDanger(s, 160, s.Radius(a.cfg)+115, 190); ok {
		away := math.Atan2(s.Head.Y-danger.Y, s.Head.X-danger.X)
		b.WantAngle = normalizeAngle(away + (a.rng.Float64()-0.5)*0.55)
		b.WantBoost = false
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}

	// Every bot prefers food over wandering; medium picks the nearest pellet.
	if food := a.bestFood(s, 1000, false, a.arenaRadius*0.95); food != nil {
		b.WantAngle = normalizeAngle(math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X))
		b.WantBoost = a.rng.Float64() < 0.1 && s.Mass > a.cfg.MinBoostMass*2
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3+a.rng.Intn(a.cfg.TickRate/2))
		return
	}

	// Wander relative to the current heading instead of jumping to a random
	// absolute direction, so an idle bot keeps gliding along a gentle arc.
	b.WantAngle = normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*1.4)
	b.WantBoost = a.rng.Float64() < 0.05 && s.Mass > a.cfg.MinBoostMass*2
	b.HasWant = true
	b.NextThink = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate*2))
}

func (a *Arena) thinkSmart(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.arenaRadius*0.80 {
		a.turnToCenter(b, s, 0.3)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}
	if distFromCenter > a.arenaRadius*0.70 {
		a.turnToCenter(b, s, 0.5)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
		return
	}

	radius := s.Radius(a.cfg)
	if danger, ok := a.nearestDanger(s, 230, radius+160, 260); ok {
		b.WantAngle = a.bestEscapeAngle(s, danger, 220, 220, 0.82, smartEscapeOffsets[:])
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*2 && a.rng.Float64() < 0.5
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4+a.rng.Intn(a.cfg.TickRate/4))
		return
	}
	if danger, ok := a.nearestDanger(s, 90, radius+90, 160); ok {
		b.WantAngle = a.bestEscapeAngle(s, danger, 220, 220, 0.82, smartEscapeOffsets[:])
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*1.5
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/6)
		return
	}

	if food := a.bestFood(s, 1500, true, a.arenaRadius*0.9); food != nil {
		d := math.Sqrt(dist2(s.Head, food.Pos))
		b.WantAngle = normalizeAngle(math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X))
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*2.5 && d > 700 && a.rng.Float64() < 0.25
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3+a.rng.Intn(a.cfg.TickRate/3))
		return
	}

	b.WantAngle = normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*1.1)
	b.WantBoost = false
	b.HasWant = true
	b.NextThink = a.tick + uint64(a.cfg.TickRate/3+a.rng.Intn(a.cfg.TickRate/3))
}

func (a *Arena) thinkPro(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	if distFromCenter > a.arenaRadius*0.78 {
		a.turnToCenter(b, s, 0.25)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4)
		return
	}
	if distFromCenter > a.arenaRadius*0.68 {
		a.turnToCenter(b, s, 0.4)
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4)
		return
	}

	radius := s.Radius(a.cfg)
	if danger, ok := a.nearestDanger(s, 320, radius+190, 340); ok {
		b.WantAngle = a.bestEscapeAngle(s, danger, 300, 280, 0.78, proEscapeOffsets[:])
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*2 && a.rng.Float64() < 0.65
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/5+a.rng.Intn(a.cfg.TickRate/5))
		return
	}
	if danger, ok := a.nearestDanger(s, 110, radius+100, 190); ok {
		b.WantAngle = a.bestEscapeAngle(s, danger, 300, 280, 0.78, proEscapeOffsets[:])
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*1.5
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/6)
		return
	}

	if food := a.bestFood(s, 1900, true, a.arenaRadius*0.88); food != nil {
		d := math.Sqrt(dist2(s.Head, food.Pos))
		b.WantAngle = normalizeAngle(math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X))
		b.WantBoost = s.Mass > a.cfg.MinBoostMass*2.5 && d > 600 && (food.Value >= botLargeFoodValue || a.rng.Float64() < 0.3)
		b.HasWant = true
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4+a.rng.Intn(a.cfg.TickRate/5))
		return
	}

	b.WantAngle = normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*0.9)
	b.WantBoost = false
	b.HasWant = true
	b.NextThink = a.tick + uint64(a.cfg.TickRate/4+a.rng.Intn(a.cfg.TickRate/4))
}

type superObstacle struct {
	x1, y1, x2, y2 float64
	radius         float64 // combined snake radii (own + other)
}

type superDynamicObstacle struct {
	x, y   float64
	vx, vy float64
	radius float64
}

type superPathEval struct {
	collision bool
	minClear  float64
	minWall   float64
	risk      float64
}

const (
	// The safety planner simulates each candidate steering target for 1.5s
	// with the real bot turn/speed response. At boost speed that covers 480
	// units ahead, enough to start avoiding obstacles and the wall early.
	superHorizon  = 1.5
	superSimSteps = 24
	// Surface clearance targets: keep a deliberate gap from bodies/wall.
	superSafeMargin      = 90.0
	superWallMargin      = 170.0
	superWallWeight      = 1.8
	superEmergencyClear  = 48.0
	superEmergencyWall   = 110.0
	superAlignWeight     = 5.0
	superRiskWeight      = 0.035
	superHeadExtraMargin = 22.0
	superBombMargin      = 28.0
	superBoostMinClear   = 65.0
	superBoostMinWall    = 130.0
	// Super bots boost throughout the early/mid game, but stop once mass
	// exceeds 500 (length 5000, where the percentage drain reaches 3%/s and
	// keeps growing) to preserve their total mass.
	superBoostMaxMass = 500.0
	// Pro-level pickup precision for super bots: lets their cautious safe
	// routes still graze food slightly off the exact head contour.
	superBotFoodRadius = 150.0
	// Super bots hunt in short aggressive bursts and then graze to grow;
	// endless cautious circling around prey used to starve them of food.
	superHuntSeconds     = 1.0
	superHuntRestSeconds = 9.0
)

// Candidate steering targets are offsets from the desired heading. They cover
// the whole circle so an emergency escape can point anywhere, even backwards.
var superCandidateOffsets = [...]float64{
	0,
	0.2, -0.2, 0.4, -0.4, 0.65, -0.65, 0.9, -0.9,
	1.2, -1.2, 1.55, -1.55, 1.95, -1.95,
	2.4, -2.4, 2.85, -2.85, math.Pi,
}

// collectSuperObstacles snapshots nearby bodies, predicted moving heads and
// bombs for the super-bot safety planner. Bodies are static capsules; heads
// and bombs are extrapolated linearly over the simulation horizon.
func (a *Arena) collectSuperObstacles(s *Snake) {
	ownR := s.Radius(a.cfg)
	hx, hy := s.Head.X, s.Head.Y
	maxTravel := a.cfg.BoostSpeed * superHorizon
	queryR := maxTravel + ownR + maxBodyRadius + 80
	items := a.segGrid.query(hx, hy, queryR, a.superSegScratch)
	a.superObstacles = a.superObstacles[:0]
	for _, e := range items {
		if e.SnakeID == s.ID {
			continue
		}
		other := a.snakes[e.SnakeID]
		if other == nil || other.removed {
			continue
		}
		a.superObstacles = append(a.superObstacles, superObstacle{
			x1: e.X1, y1: e.Y1, x2: e.X2, y2: e.Y2,
			radius: ownR + other.Radius(a.cfg),
		})
	}
	a.superSegScratch = items[:0]

	a.superDynamic = a.superDynamic[:0]
	headRange := maxTravel*2 + ownR + maxBodyRadius + 120
	headRange2 := headRange * headRange
	for _, other := range a.order {
		if other == nil || other == s || other.removed {
			continue
		}
		dx, dy := other.Head.X-hx, other.Head.Y-hy
		if dx*dx+dy*dy > headRange2 {
			continue
		}
		predSpeed := math.Max(other.Speed, a.cfg.BaseSpeed)
		a.superDynamic = append(a.superDynamic, superDynamicObstacle{
			x: other.Head.X, y: other.Head.Y,
			vx:     math.Cos(other.Angle) * predSpeed,
			vy:     math.Sin(other.Angle) * predSpeed,
			radius: ownR + other.Radius(a.cfg) + superHeadExtraMargin,
		})
	}

	orbRange := maxTravel + orbSpeedMax*superHorizon + ownR + maxBodyRadius + 120
	orbRange2 := orbRange * orbRange
	for _, o := range a.orbs {
		if o == nil || !o.Alive || o.Type != OrbTypeBomb {
			continue
		}
		dx, dy := o.Pos.X-hx, o.Pos.Y-hy
		if dx*dx+dy*dy > orbRange2 {
			continue
		}
		a.superDynamic = append(a.superDynamic, superDynamicObstacle{
			x: o.Pos.X, y: o.Pos.Y,
			vx: o.Vel.X, vy: o.Vel.Y,
			radius: ownR + orbRadiusForType(o.Type) + superBombMargin,
		})
	}
}

// evalSuperPath simulates steering toward candidateAngle with the same target
// slew and turn/speed response used by applyBotControl/moveSnake, scoring the
// minimum surface clearance and the squared deficit from the safe margins.
func (a *Arena) evalSuperPath(s *Snake, candidateAngle, targetSpeed float64) superPathEval {
	ownR := s.Radius(a.cfg)
	dt := superHorizon / float64(superSimSteps)
	angle := s.Angle
	turnVel := s.TurnVel
	target := s.TargetAngle
	speed := s.Speed
	if speed <= 0 {
		speed = a.cfg.BaseSpeed
	}
	x, y := s.Head.X, s.Head.Y
	minClear := math.MaxFloat64
	minWall := math.MaxFloat64
	riskSum := 0.0
	for step := 1; step <= superSimSteps; step++ {
		diff := angleDelta(target, candidateAngle)
		dTarget := diff * (1 - math.Exp(-dt/botSteerTau))
		maxStep := botSteerMaxRate * dt
		if dTarget > maxStep {
			dTarget = maxStep
		} else if dTarget < -maxStep {
			dTarget = -maxStep
		}
		target = normalizeAngle(target + dTarget)
		angle = turnTowardBot(angle, target, &turnVel, a.cfg.TurnRate, dt)
		speed += (targetSpeed - speed) * (1 - math.Exp(-dt*speedResponseRate))
		x += math.Cos(angle) * speed * dt
		y += math.Sin(angle) * speed * dt

		wallClear := a.arenaRadius - (math.Hypot(x, y) + ownR)
		if wallClear < minWall {
			minWall = wallClear
		}
		stepMin := wallClear
		for i := range a.superObstacles {
			ob := &a.superObstacles[i]
			clear := pointSegmentDistance(x, y, ob.x1, ob.y1, ob.x2, ob.y2) - ob.radius
			if clear < stepMin {
				stepMin = clear
			}
		}
		t := float64(step) * dt
		for i := range a.superDynamic {
			d := &a.superDynamic[i]
			ox := d.x + d.vx*t
			oy := d.y + d.vy*t
			clear := math.Hypot(x-ox, y-oy) - d.radius
			if clear < stepMin {
				stepMin = clear
			}
		}
		if stepMin < minClear {
			minClear = stepMin
		}
		if stepMin < superSafeMargin {
			deficit := superSafeMargin - stepMin
			riskSum += deficit * deficit
		}
		if wallClear < superWallMargin {
			deficit := superWallMargin - wallClear
			riskSum += deficit * deficit * superWallWeight
		}
	}
	return superPathEval{
		collision: minClear <= 0,
		minClear:  minClear,
		minWall:   minWall,
		risk:      riskSum / float64(superSimSteps),
	}
}

// superSteer runs the full-circle safety planner and picks the safest feasible
// steering target. Survival dominates when the current path is an emergency;
// otherwise the bot still prefers headings close to its desired hunting/food
// direction. Boost is allowed only when the same path is safe at boost speed.
func (a *Arena) superSteer(b *Bot, s *Snake, desired float64, wantBoost bool) {
	a.collectSuperObstacles(s)
	cur := a.evalSuperPath(s, s.TargetAngle, a.cfg.BaseSpeed)
	emergency := cur.collision || cur.minClear < superEmergencyClear || cur.minWall < superEmergencyWall
	alignWeight := superAlignWeight
	if emergency {
		alignWeight = 0
	}

	bestAngle := desired
	bestScore := -math.MaxFloat64
	for _, off := range superCandidateOffsets {
		cand := normalizeAngle(desired + off)
		ev := a.evalSuperPath(s, cand, a.cfg.BaseSpeed)
		var score float64
		if ev.collision {
			score = -1e9 + ev.minClear*1000 - ev.risk*1e-4
		} else {
			score = alignWeight*math.Cos(off) - ev.risk*superRiskWeight +
				0.4*math.Cos(angleDelta(cand, s.TargetAngle))
		}
		if score > bestScore {
			bestScore = score
			bestAngle = cand
		}
	}

	boost := false
	if wantBoost && !emergency && s.Mass > a.superBoostFloor() && s.Mass <= superBoostMaxMass {
		evBoost := a.evalSuperPath(s, bestAngle, a.cfg.BoostSpeed)
		if !evBoost.collision && evBoost.minClear >= superBoostMinClear && evBoost.minWall >= superBoostMinWall {
			boost = true
		}
	}
	b.WantAngle = bestAngle
	b.WantBoost = boost
	b.HasWant = true
	if cur.collision && math.Abs(angleDelta(s.Angle, bestAngle)) > 0.5 {
		a.botTrySlow(s)
	}
}

func (a *Arena) superBoostFloor() float64 {
	return math.Max(a.cfg.MinBoostMass*1.25, a.cfg.MinBoostMass+5)
}

func (a *Arena) superBoostAllowed(s *Snake) bool {
	return s != nil && s.Mass > a.superBoostFloor() && s.Mass <= superBoostMaxMass
}

// botTrySlow activates the same 1s half-speed ability a human gets from RMB.
func (a *Arena) botTrySlow(s *Snake) {
	if s == nil || a.snakeSlowed(s) || a.tick < s.StopReadyAt {
		return
	}
	s.StopUntil = a.tick + a.cfg.StopTicks()
	s.StopReadyAt = a.tick + a.cfg.StopCooldownTicks()
}

// superPrey picks the most attractive victim nearby, preferring weaker snakes
// while still hunting larger ones. It sticks to the current prey briefly to
// avoid target flicker, and penalizes prey near the arena wall where a chase
// would be riskier.
func (a *Arena) superPrey(b *Bot, s *Snake) *Snake {
	const huntRange = 650.0
	var best *Snake
	bestScore := math.MaxFloat64
	var cached *Snake
	cachedScore := math.MaxFloat64
	for _, other := range a.order {
		if other == nil || other.ID == s.ID || other.removed {
			continue
		}
		if a.tick < other.ProtectUntil {
			continue
		}
		if _, dead := a.deaths[other.ID]; dead {
			continue
		}
		d := math.Sqrt(dist2(s.Head, other.Head))
		if d > huntRange {
			continue
		}
		score := d
		if other.Mass > s.Mass*2 {
			score += 220
		} else if other.Mass < s.Mass*0.6 {
			score -= 160
		}
		if dCenter := math.Hypot(other.Head.X, other.Head.Y); dCenter > a.arenaRadius*0.78 {
			score += 600
		}
		if other.ID == b.TargetID {
			cached = other
			cachedScore = score
		}
		if score < bestScore {
			best = other
			bestScore = score
		}
	}
	if cached != nil && cachedScore <= bestScore+320 {
		return cached
	}
	return best
}

// thinkSuper is the super-bot brain: fast reactions, boost bursts, RMB slow
// for tighter cuts/escapes, prey interception/encircling, and above all a
// survival-first safety planner that checks every steering option against
// bodies, moving heads, bombs and the arena wall before committing.
func (a *Arena) thinkSuper(b *Bot, s *Snake) {
	if a.tick < b.NextThink {
		return
	}
	if s.ReversePending {
		b.WantAngle = s.Angle
		b.WantBoost = false
		b.HasWant = true
		return
	}
	radius := s.Radius(a.cfg)
	boostFloor := a.superBoostFloor()
	distFromCenter := math.Hypot(s.Head.X, s.Head.Y)
	toCenter := math.Atan2(-s.Head.Y, -s.Head.X)

	// Stay well away from the shrinking/expanding arena boundary.
	if distFromCenter > a.arenaRadius*0.82 {
		a.superSteer(b, s, toCenter, false)
		b.NextThink = a.tick
		return
	}
	if distFromCenter > a.arenaRadius*0.72 {
		a.superSteer(b, s, toCenter, false)
		b.NextThink = a.tick
		return
	}

	// Early escape intent when something dangerous is near the current path;
	// the safety planner still picks the ultimately safest steered heading.
	if danger, ok := a.nearestDanger(s, 340, radius+200, 400); ok {
		escape := a.bestEscapeAngle(s, danger, 320, 300, 0.72, proEscapeOffsets[:])
		wantBoost := false
		if d := math.Hypot(danger.X-s.Head.X, danger.Y-s.Head.Y); d < radius+90 {
			wantBoost = a.superBoostAllowed(s)
		}
		a.superSteer(b, s, escape, wantBoost)
		b.NextThink = a.tick
		return
	}

	var prey *Snake
	if a.tick >= b.HuntCooldownUntil {
		if b.HuntUntil == 0 {
			prey = a.superPrey(b, s)
			if prey != nil {
				b.HuntUntil = a.tick + uint64(math.Round(float64(a.cfg.TickRate)*superHuntSeconds))
				b.TargetID = prey.ID
			}
		} else if a.tick < b.HuntUntil {
			prey = a.superPrey(b, s)
			if prey != nil {
				b.TargetID = prey.ID
			} else {
				b.HuntUntil = 0
				b.TargetID = 0
				b.LastTargetID = 0
				b.OrbitDir = 0
				b.HuntCooldownUntil = a.tick + uint64(a.cfg.TickRate*superHuntRestSeconds)
			}
		} else {
			b.HuntUntil = 0
			b.TargetID = 0
			b.LastTargetID = 0
			b.OrbitDir = 0
			b.HuntCooldownUntil = a.tick + uint64(a.cfg.TickRate*superHuntRestSeconds)
		}
	}
	if prey != nil {
		b.TargetID = prey.ID
		preyR := prey.Radius(a.cfg)
		orbitR := math.Max(150, preyR*3+radius*2)
		dx, dy := prey.Head.X-s.Head.X, prey.Head.Y-s.Head.Y
		d := math.Hypot(dx, dy)
		angleTo := math.Atan2(dy, dx)
		velX := math.Cos(prey.Angle) * prey.Speed
		velY := math.Sin(prey.Angle) * prey.Speed

		if d > orbitR*1.45 {
			// Hunt: steer toward a predicted intercept; boost only when the
			// safety planner confirms the boosted path is wide open.
			ownSpeed := a.cfg.BaseSpeed
			if s.Mass > boostFloor {
				ownSpeed = a.cfg.BoostSpeed
			}
			lead := math.Min(0.9, d/math.Max(1, ownSpeed))
			ix := prey.Head.X + velX*lead*0.85
			iy := prey.Head.Y + velY*lead*0.85
			desired := normalizeAngle(math.Atan2(iy-s.Head.Y, ix-s.Head.X))
			// With boost drain scaling up with size, super bots spend boost
			// only while the percentage cost is still low and save mass when big.
			wantBoost := a.superBoostAllowed(s) && d > orbitR*1.65 && d < 1650
			a.superSteer(b, s, desired, wantBoost)
			if math.Abs(angleDelta(s.Angle, b.WantAngle)) > 0.65 && d < 760 {
				a.botTrySlow(s)
			}
		} else {
			// Encircle: orbit the prey's projected head so the trailing body
			// closes a ring around it and blocks its escape routes.
			if b.OrbitDir == 0 || b.LastTargetID != prey.ID {
				longWay := normalizeAngle(angleTo + math.Pi/2)
				shortWay := normalizeAngle(angleTo - math.Pi/2)
				if math.Abs(angleDelta(s.Angle, longWay)) <= math.Abs(angleDelta(s.Angle, shortWay)) {
					b.OrbitDir = 1
				} else {
					b.OrbitDir = -1
				}
				b.LastTargetID = prey.ID
			}
			tx := prey.Head.X + velX*0.16
			ty := prey.Head.Y + velY*0.16
			rdx, rdy := tx-s.Head.X, ty-s.Head.Y
			rd := math.Hypot(rdx, rdy)
			radial := math.Atan2(rdy, rdx)
			bias := clamp((rd-orbitR)/orbitR, -0.9, 0.9)
			desired := normalizeAngle(radial + b.OrbitDir*(math.Pi/2-bias))
			wantBoost := a.superBoostAllowed(s) && rd > orbitR*1.35
			a.superSteer(b, s, desired, wantBoost)
			if !a.snakeSlowed(s) && a.tick >= s.StopReadyAt {
				turn := math.Abs(angleDelta(s.Angle, b.WantAngle))
				if rd < orbitR*1.1 || (rd < orbitR*1.6 && turn > 0.65) {
					a.botTrySlow(s)
				}
			}
		}
		b.NextThink = a.tick
		return
	}
	b.TargetID = 0
	b.LastTargetID = 0
	b.OrbitDir = 0

	if food := a.bestFood(s, 2600, true, a.arenaRadius*0.85); food != nil {
		d := math.Sqrt(dist2(s.Head, food.Pos))
		desired := normalizeAngle(math.Atan2(food.Pos.Y-s.Head.Y, food.Pos.X-s.Head.X))
		wantBoost := a.superBoostAllowed(s) && d > 650 && food.Value >= botLargeFoodValue
		a.superSteer(b, s, desired, wantBoost)
		b.NextThink = a.tick
		return
	}

	desired := normalizeAngle(s.Angle + (a.rng.Float64()-0.5)*0.8)
	a.superSteer(b, s, desired, false)
	b.NextThink = a.tick
}
