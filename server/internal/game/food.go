package game

import "math"

const (
	foodColorCount = 8

	// Food values are raw mass; the HUD/score displays mass*10, so these
	// ranges correspond to 1..5 displayed units for small dots, up to 50 for
	// the largest corpse chunks.
	ambientFoodMinValue = 0.1
	ambientFoodMaxValue = 0.5
	boostFoodValue      = 0.5
	corpseFoodMinValue  = 0.1
	corpseFoodMaxValue  = 5.0

	// Every food pellet slowly shrinks by 1 displayed point (0.1 raw mass)
	// every 5 seconds, but never drops below 10 displayed points (raw 1.0).
	// Pellets already at or below 10 points are left untouched.
	foodDecayIntervalSeconds = 5
	foodDecayFloorUnits      = 10
	foodValueUnit            = 0.1

	// Food overflow handling: allow a 20% surplus over the base target. Above
	// the target pellets are removed slowly at first, then very fast as the
	// count approaches the +20% ceiling.
	foodOverflowBufferShare = 0.20
	foodTrimBaseRate        = 0.02 // fraction of excess removed per second near target
	foodTrimFastRate        = 6.0  // extra fraction multiplier near the 20% buffer
	foodTrimCurvePower      = 4.0

	// Number of random candidates scored when placing a new ambient pellet in
	// the emptiest spot (with a bias toward the arena center).
	ambientSpawnCandidates   = 16
	ambientSpawnCenterWeight = 6.0
)

// foodWireValue encodes a raw mass value as the 0.1-unit integer used on the
// wire (and in snapshot food updates).
func foodWireValue(value float64) uint16 {
	n := math.Floor(value*10 + 1e-9)
	if n < 1 {
		return 1
	}
	if n > 65535 {
		return 65535
	}
	return uint16(n)
}

// decayFoodValue lowers a pellet by 1 displayed point (0.1 raw mass). It
// returns changed=false once the pellet is at or below 10 displayed units.
func decayFoodValue(value float64) (float64, bool) {
	units := int(math.Floor(value*10 + 1e-9))
	if units <= foodDecayFloorUnits {
		return value, false
	}
	return float64(units-1) * foodValueUnit, true
}

// decayFoods ages every pellet one decay step. Snapshot food sync detects
// changed values through the bumped cell version.
func (a *Arena) decayFoods() {
	for _, f := range a.foods {
		if f == nil || !f.Alive {
			continue
		}
		next, changed := decayFoodValue(f.Value)
		if !changed {
			continue
		}
		f.Value = next
		if f.cell >= 0 && int(f.cell) < len(a.foodGrid.cells) {
			a.foodGrid.cells[f.cell].version++
		}
	}
}

// foodRadiusForValue is the full visual radius of a pellet (diameter =
// 5 + 9*value, clamped to 50). Using the outer contour means anything the
// snake visually touches is consumed in one pass, and the client uses the same
// radius for its eat reach.
func foodRadiusForValue(value float64) float64 {
	if value < ambientFoodMinValue {
		value = ambientFoodMinValue
	}
	r := 2.5 + 4.5*value
	if r > 25 {
		r = 25
	}
	return r
}

func (a *Arena) eatRadius(s *Snake, f *Food) float64 {
	r := s.Radius(a.cfg)
	// Bigger snakes get a slightly wider mouth, not just the bare head radius.
	return r + foodRadiusForValue(f.Value) + r*0.08
}

func (a *Arena) consumeFood(s *Snake, f *Food) bool {
	if f == nil || !f.Alive {
		return false
	}
	a.removeFood(f)
	s.Mass += f.Value
	return true
}

type FoodKind uint8

const (
	FoodAmbient FoodKind = iota
	FoodBoost
	FoodCorpse
)

type Food struct {
	ID    uint32
	Pos   Vec2
	Value float64
	Color uint8
	Kind  FoodKind
	Alive bool

	cell int32 // index in foodGrid.cells, -1 when removed
	cidx int32 // position inside the cell slice
	gidx int32 // position inside Arena.foods
}

// foodHardCapFactor bounds boost crumbs and corpse piles. Ambient food is
// limited by the density target; dropped mass may exceed it so that a dying
// snake's mass is not silently destroyed, but never without bound.
const foodHardCapFactor = 3

func (a *Arena) foodHardCap() int {
	return a.foodTarget*foodHardCapFactor + 500
}

// reserveFoodSlots frees room for a new corpse trail so a full food cap never
// truncates the drops to just the head end. Prefer recycling older non-ambient
// pellets, falling back to any pellet if the arena is all ambient food.
func (a *Arena) reserveFoodSlots(need int) {
	cap := a.foodHardCap()
	if need <= 0 || a.foodAlive+need <= cap {
		return
	}
	evict := a.foodAlive + need - cap
	for evict > 0 && len(a.foods) > 0 {
		n := len(a.foods)
		start := a.foodEvictCursor % n
		chosen := -1
		for step := 0; step < n; step++ {
			j := (start + step) % n
			if a.foods[j].Kind != FoodAmbient {
				chosen = j
				break
			}
		}
		if chosen < 0 {
			chosen = start
		}
		f := a.foods[chosen]
		a.removeFood(f)
		a.foodEvictCursor = chosen
		evict--
	}
}

func (a *Arena) spawnFood(pos Vec2, value float64, color uint8, kind FoodKind) *Food {
	if value <= 0 {
		return nil
	}
	if kind == FoodAmbient {
		if a.foodAlive >= a.maxFood {
			return nil
		}
	} else if a.foodAlive >= a.foodHardCap() {
		return nil
	}
	storedColor := color
	if kind == FoodAmbient {
		storedColor = color % foodColorCount
	}
	// Boost crumbs and corpse pellets encode the skin palette: 2*skin + part
	// (part 0 = primary body colour, 1 = striped accent colour).
	f := &Food{
		ID:    a.nextFoodID,
		Pos:   pos,
		Value: value,
		Color: storedColor,
		Kind:  kind,
		Alive: true,
		gidx:  int32(len(a.foods)),
	}
	a.nextFoodID++
	a.foods = append(a.foods, f)
	a.foodByID[f.ID] = f
	a.foodGrid.insert(f)
	a.foodAlive++
	if kind == FoodAmbient {
		a.ambientAlive++
	}
	return f
}

// removeFood takes a pellet out of every index immediately. There is no lazy
// tombstone: queries never walk dead pellets and memory does not accumulate.
func (a *Arena) removeFood(f *Food) {
	if !f.Alive {
		return
	}
	f.Alive = false
	if a.foodByID[f.ID] == f {
		delete(a.foodByID, f.ID)
	}
	a.foodGrid.remove(f)
	if i := int(f.gidx); i >= 0 && i < len(a.foods) && a.foods[i] == f {
		last := len(a.foods) - 1
		moved := a.foods[last]
		a.foods[i] = moved
		moved.gidx = int32(i)
		a.foods[last] = nil
		a.foods = a.foods[:last]
	}
	f.gidx = -1
	a.foodAlive--
	if f.Kind == FoodAmbient {
		a.ambientAlive--
	}
}

func (a *Arena) randomFoodPos() Vec2 {
	r := a.arenaRadius * 0.97 * math.Sqrt(a.rng.Float64())
	ang := a.rng.Float64() * 2 * math.Pi
	return Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
}

func (a *Arena) randomAmbientFoodValue() float64 {
	return ambientFoodMinValue + a.rng.Float64()*(ambientFoodMaxValue-ambientFoodMinValue)
}

// Extra ambient pellets per alive human player on top of the area-based
// density, so the amount of food available grows with online.
const foodPerOnlinePlayer = 25

// foodTargetForRadius keeps the base food density over the current playable
// circle and adds a linear online bonus (humans only; bots are a fixed
// baseline). The ambient cap and the hard food cap scale with this target.
func (a *Arena) foodTargetForRadius(radius float64, online int) int {
	area := math.Pi * radius * radius
	n := int(area / a.cfg.FoodDensity)
	if n < 200 {
		n = 200
	}
	if online < 0 {
		online = 0
	} else if online > a.cfg.MaxPlayers {
		online = a.cfg.MaxPlayers
	}
	n += online * foodPerOnlinePlayer
	return n
}

// foodOverflowBuffer is the 20% surplus of pellets allowed above foodTarget.
func (a *Arena) foodOverflowBuffer() int {
	buffer := int(math.Ceil(float64(a.foodTarget) * foodOverflowBufferShare))
	if buffer < 1 {
		buffer = 1
	}
	return buffer
}

// trimExcessFood removes pellets when total food is above the base target.
// A 20% surplus is tolerated: just above the target removal is slow, and as
// the count nears the +20% ceiling the rate rises sharply. The fractional
// budget is accumulated between one-second calls so slow trimming still makes
// steady progress. Removal prefers unseen non-ambient drops, then edge drops,
// then any non-ambient drops, and only trims ambient food while it is above
// its own target.
func (a *Arena) trimExcessFood() {
	excess := a.foodAlive - a.foodTarget
	if excess <= 0 {
		a.foodTrimAccum = 0
		return
	}
	buffer := a.foodOverflowBuffer()
	ratio := float64(excess) / float64(buffer)
	frac := foodTrimBaseRate + foodTrimFastRate*math.Pow(ratio, foodTrimCurvePower)
	rate := float64(excess) * frac
	if rate > float64(excess) {
		rate = float64(excess)
	}
	a.foodTrimAccum += rate
	budget := int(a.foodTrimAccum)
	if budget <= 0 {
		return
	}
	if budget >= excess {
		budget = excess
		a.foodTrimAccum = 0
	} else {
		a.foodTrimAccum -= float64(budget)
	}

	visible := make([]bool, len(a.foodGrid.cells))
	for id, p := range a.players {
		if !p.Alive || p.Conn == nil || a.snakes[id] == nil {
			continue
		}
		for idx := range p.foodSubs {
			if int(idx) >= 0 && int(idx) < len(visible) {
				visible[idx] = true
			}
		}
	}
	unseen := func(f *Food) bool {
		return f.cell < 0 || int(f.cell) >= len(visible) || !visible[f.cell]
	}
	edge2 := (a.arenaRadius * 0.8) * (a.arenaRadius * 0.8)
	atEdge := func(f *Food) bool {
		return f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y > edge2
	}
	removeWhere := func(limit int, pred func(*Food) bool) int {
		for i := 0; i < len(a.foods) && limit > 0; {
			f := a.foods[i]
			if pred(f) {
				a.removeFood(f)
				limit--
			} else {
				i++
			}
		}
		return limit
	}

	// 1) Unseen corpse/boost drops, 2) edge corpse/boost drops, 3) any
	// remaining non-ambient drops so visible spawn-camping piles cannot grow
	// past the overflow ceiling.
	budget = removeWhere(budget, func(f *Food) bool {
		return f.Kind != FoodAmbient && unseen(f)
	})
	if budget > 0 {
		budget = removeWhere(budget, func(f *Food) bool {
			return f.Kind != FoodAmbient && atEdge(f)
		})
	}
	if budget > 0 {
		budget = removeWhere(budget, func(f *Food) bool {
			return f.Kind != FoodAmbient
		})
	}
	if budget <= 0 {
		return
	}
	// 4) Only if ambient itself exceeds its target (e.g. target shrank), trim
	// the surplus ambient pellets too, preferring unseen/edge ones first.
	ambientOver := a.ambientAlive - a.foodTarget
	if ambientOver <= 0 {
		return
	}
	if ambientOver > budget {
		ambientOver = budget
	}
	left := removeWhere(ambientOver, func(f *Food) bool {
		return f.Kind == FoodAmbient && unseen(f)
	})
	if left > 0 {
		left = removeWhere(left, func(f *Food) bool {
			return f.Kind == FoodAmbient && atEdge(f)
		})
	}
	if left > 0 {
		removeWhere(left, func(f *Food) bool {
			return f.Kind == FoodAmbient
		})
	}
}

// trimFoodOutsideArena removes pellets that ended up outside the circle after
// it shrank. It runs once per second.
func (a *Arena) trimFoodOutsideArena() {
	limit := a.arenaRadius * 0.97
	limit2 := limit * limit
	// Walk backwards: removeFood swaps the last pellet into the hole.
	for i := len(a.foods) - 1; i >= 0; i-- {
		if i >= len(a.foods) {
			continue
		}
		f := a.foods[i]
		if f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y > limit2 {
			a.removeFood(f)
		}
	}
}

// localFoodCount returns how many live pellets are in the 3x3 block of food
// cells around (x, y), used to rank candidate spawn spots.
func (a *Arena) localFoodCount(x, y float64) int {
	g := a.foodGrid
	cx, cy := g.coord(x), g.coord(y)
	count := 0
	for oy := -1; oy <= 1; oy++ {
		row := clampInt(cy+oy, 0, g.n-1) * g.n
		for ox := -1; ox <= 1; ox++ {
			count += len(g.cells[row+clampInt(cx+ox, 0, g.n-1)].foods)
		}
	}
	return count
}

// pickAmbientSpawnPos samples random points in the playable circle and picks
// the one with the fewest nearby pellets, with a mild bias toward the center.
// This makes refills appear in the emptiest places instead of clumping.
func (a *Arena) pickAmbientSpawnPos() Vec2 {
	best := a.randomFoodPos()
	bestScore := math.Inf(1)
	for i := 0; i < ambientSpawnCandidates; i++ {
		cand := a.randomFoodPos()
		r2 := (cand.X*cand.X + cand.Y*cand.Y) / (a.arenaRadius * a.arenaRadius)
		score := float64(a.localFoodCount(cand.X, cand.Y)) + ambientSpawnCenterWeight*r2
		if score < bestScore {
			bestScore = score
			best = cand
		}
	}
	return best
}

func (a *Arena) fillFoodToTarget() {
	for i := 0; i < 200 && a.ambientAlive < a.foodTarget && a.foodAlive < a.maxFood; i++ {
		a.spawnFood(a.pickAmbientSpawnPos(), a.randomAmbientFoodValue(), uint8(a.rng.Intn(foodColorCount)), FoodAmbient)
	}
}

// withinEatReach validates a client eat request against the authoritative
// head path: the last EatHistoryTicks head positions (the client may lag
// behind the server) and a short straight lead (the predicted client head may
// be slightly ahead). Everything else is rejected, so a modified client cannot
// vacuum pellets from afar.
func (a *Arena) withinEatReach(s *Snake, f *Food) bool {
	reach := a.eatRadius(s, f) + a.cfg.EatSlack
	if dist2(s.Head, f.Pos) <= reach*reach {
		return true
	}
	dt := 1.0 / float64(a.cfg.TickRate)
	speed := a.cfg.BaseSpeed
	if s.Boosting {
		speed = a.cfg.BoostSpeed
	}
	lead := speed * dt * float64(a.cfg.EatLeadTicks)
	ahead := Vec2{X: s.Head.X + math.Cos(s.Angle)*lead, Y: s.Head.Y + math.Sin(s.Angle)*lead}
	if pointSegmentDistance(f.Pos.X, f.Pos.Y, s.Head.X, s.Head.Y, ahead.X, ahead.Y) <= reach {
		return true
	}
	// Trail is oldest -> newest and gets one point per moving tick.
	n := len(s.Trail)
	for i := 0; i < a.cfg.EatHistoryTicks && n-2-i >= 0; i++ {
		p, q := s.Trail[n-1-i], s.Trail[n-2-i]
		if pointSegmentDistance(f.Pos.X, f.Pos.Y, p.X, p.Y, q.X, q.Y) <= reach {
			return true
		}
	}
	return false
}
