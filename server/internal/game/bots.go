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
	step := diff * a.factors(dt).botSteer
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
	mediumEscapeOffsets = [...]float64{0, -0.45, 0.45, -0.95, 0.95, -1.5, 1.5}
	smartEscapeOffsets  = [...]float64{0, -0.35, 0.35, -0.75, 0.75, -1.2, 1.2}
	proEscapeOffsets    = [...]float64{0, -0.25, 0.25, -0.55, 0.55, -0.9, 0.9, -1.25, 1.25, -1.6, 1.6}
)

// Ordinary bots notice a mouth on their planned path only part of the time,
// so they try to steer around it but can still get caught. Super bots use the
// deterministic safety planner and always treat mouths as obstacles.
func botMouthAvoidChance(d BotDifficulty) float64 {
	switch d {
	case BotSuper:
		return 1
	case BotPro:
		return 0.7
	case BotSmart:
		return 0.55
	default:
		return 0.35
	}
}

// nearestMouthThreat returns the closest mouth whose danger circle intersects
// the head's look-ahead path.
func (a *Arena) nearestMouthThreat(s *Snake, lookAhead, margin float64) (Vec2, bool) {
	if len(a.mouths) == 0 {
		return Vec2{}, false
	}
	radius := s.Radius(a.cfg)
	reach := a.mouthRadius() + radius + margin
	ahead := Vec2{
		X: s.Head.X + math.Cos(s.Angle)*(radius+lookAhead),
		Y: s.Head.Y + math.Sin(s.Angle)*(radius+lookAhead),
	}
	bestDist := math.MaxFloat64
	var best Vec2
	for _, m := range a.mouths {
		if m == nil {
			continue
		}
		d := pointSegmentDistance(m.Pos.X, m.Pos.Y, s.Head.X, s.Head.Y, ahead.X, ahead.Y)
		if d > reach || d >= bestDist {
			continue
		}
		bestDist = d
		best = m.Pos
	}
	return best, bestDist < math.MaxFloat64
}

func (a *Arena) botTryAvoidMouth(
	b *Bot,
	s *Snake,
	lookAhead, margin float64,
	offsets []float64,
) bool {
	threat, ok := a.nearestMouthThreat(s, lookAhead, margin)
	if !ok || a.rng.Float64() >= botMouthAvoidChance(b.Difficulty) {
		return false
	}
	b.WantAngle = a.bestEscapeAngle(s, threat, 240, 260, 0.82, offsets)
	b.WantBoost = false
	b.BoostLockUntil = a.tick
	b.HasWant = true
	return true
}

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
		mouthR := a.mouthRadius() + radius + 25
		for _, m := range a.mouths {
			if m == nil {
				continue
			}
			if clear := math.Hypot(probe.X-m.Pos.X, probe.Y-m.Pos.Y) - mouthR; clear < clearance {
				clearance = clear
			}
		}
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

	if a.botTryAvoidMouth(b, s, 150, 50, smartEscapeOffsets[:]) {
		b.NextThink = a.tick + uint64(a.cfg.TickRate/3)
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
	if a.botTryAvoidMouth(b, s, 220, 55, smartEscapeOffsets[:]) {
		b.NextThink = a.tick + uint64(a.cfg.TickRate/4)
		return
	}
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
	if a.botTryAvoidMouth(b, s, 290, 60, proEscapeOffsets[:]) {
		b.NextThink = a.tick + uint64(a.cfg.TickRate/5)
		return
	}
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
	superMouthMargin     = 35.0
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
