package game

import (
	"math"
	"slices"

	"leasy/server/internal/protocol"
)

const (
	foodColorCount = 8

	// Food values are raw mass; the HUD/score displays mass*10, so these
	// ranges correspond to 1..5 displayed units for small dots, up to 50 for
	// the largest corpse chunks.
	ambientFoodMinValue = 0.1
	ambientFoodMaxValue = 0.5
	corpseFoodMinValue  = 0.1
	corpseFoodMaxValue  = 5.0
	// Enough corpse pellets to carry the whole mass of a bigger snake (mass
	// is capped at maxSnakeMass) without exceeding corpseFoodMaxValue each.
	maxCorpseFoodDrops = int(maxSnakeMass / corpseFoodMaxValue)

	// Boost crumbs are independent of the mass drain rate: a fixed number of
	// crumbs per second, each worth a random 1..5 displayed units (0.1..0.5
	// raw mass).
	boostCrumbsPerSecond = 6.0
	boostCrumbMinUnits   = 1
	boostCrumbMaxUnits   = 5

	// The base food target is doubled; the underlying area/online formulas do
	// not change.
	foodBaseMultiplier = 2

	// Hard ceiling for any food spawn. Even the +20% overflow corridor is
	// clipped here: above this count nothing new is added to the map.
	foodSpawnCap = 150000

	// Pellets worth more than 10 displayed units get a random lifetime of
	// 30..60 seconds.
	foodExpiryMinSeconds = 30
	foodExpiryMaxSeconds = 60
	foodExpiryValueUnits = 10
	foodTrimValueBuckets = 64
	foodTrimRingBands    = 16

	// Food overflow handling: allow a 20% surplus over the base target. Above
	// the target pellets are removed slowly at first, then very fast as the
	// count approaches the +20% ceiling.
	foodOverflowBufferShare = 0.20
	foodTrimBaseRate        = 0.02 // fraction of excess removed per second near target
	foodTrimFastRate        = 6.0  // extra fraction multiplier near the 20% buffer
	foodTrimCurvePower      = 4.0

	// Ambient refill sampling: candidates are uniform over the playable disk;
	// a candidate is rejected only when a local neighborhood is much denser
	// than the target average, so normal refills stay uniformly spread (no
	// edge/sector bias) while dense clusters such as corpse piles are avoided.
	ambientSpawnCandidates     = 16
	ambientSpawnLocalNeighbors = 24.0 // expected pellets inside the density window
	ambientSpawnDensityFactor  = 2.0  // reject above this multiple of the expected count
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

// eatMouthFactor widens the mouth of bigger snakes (client: EAT_MOUTH_FACTOR).
const eatMouthFactor = 0.08

func (a *Arena) eatRadius(s *Snake, f *Food) float64 {
	r := s.Radius(a.cfg)
	// Bigger snakes get a slightly wider mouth, not just the bare head radius.
	return r + foodRadiusForValue(f.Value) + r*eatMouthFactor
}

func (a *Arena) consumeFood(s *Snake, f *Food) bool {
	if f == nil || !f.Alive {
		return false
	}
	a.removeFood(f)
	if s.Mass >= maxSnakeMass {
		// Size is capped, but eating always awards points: bank the mass
		// clipped by the size cap so Score() keeps growing past 50,000.
		s.bankedMass += f.Value
		return true
	}
	s.Mass += f.Value
	if s.Mass > maxSnakeMass {
		s.bankedMass += s.Mass - maxSnakeMass
		s.Mass = maxSnakeMass
	}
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

	// expireTick is non-zero only for pellets worth more than 10 displayed
	// units; they vanish after 30..60 seconds.
	expireTick uint64

	cell int32 // index in foodGrid.cells, -1 when removed
	cidx int32 // position inside the cell slice
	gidx int32 // position inside Arena.foods
}

// foodHardCapFactor bounds boost crumbs and corpse piles. Ambient food is
// limited by the density target; dropped mass may exceed it so that a dying
// snake's mass is not silently destroyed, but never without bound.
const foodHardCapFactor = 3

func (a *Arena) foodHardCap() int {
	n := a.foodTarget*foodHardCapFactor + 500
	if n > foodSpawnCap {
		n = foodSpawnCap
	}
	return n
}

// foodAmbientCap is the ambient spawn cap: twice the base target, clipped by
// the absolute spawn ceiling.
func (a *Arena) foodAmbientCap() int {
	n := a.foodTarget * 2
	if n > foodSpawnCap {
		n = foodSpawnCap
	}
	if n < 500 {
		n = 500
	}
	return n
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
		Pos:   a.snapToWire(pos),
		Value: value,
		Color: storedColor,
		Kind:  kind,
		Alive: true,
		gidx:  int32(len(a.foods)),
	}
	a.nextFoodID++
	if foodWireValue(value) > foodExpiryValueUnits {
		minTicks := uint64(a.cfg.TickRate * foodExpiryMinSeconds)
		span := uint64(a.cfg.TickRate * (foodExpiryMaxSeconds - foodExpiryMinSeconds))
		if span > 0 {
			f.expireTick = a.tick + minTicks + uint64(a.rng.Intn(int(span)+1))
		} else {
			f.expireTick = a.tick + minTicks
		}
		a.foodExpiry.push(foodExpiryEntry{at: f.expireTick, food: f})
	}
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
// baseline). The base result is doubled; its ambient cap and hard food cap
// scale with it.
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
	return n * foodBaseMultiplier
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
// budget is accumulated each tick so slow trimming still makes steady
// progress. Removal chooses the smallest pellets first, preferring those
// closest to the arena edge, and picks random points inside each tier so a
// single clump is never wiped out at once.
func (a *Arena) trimExcessFood(dt float64) {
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
	a.foodTrimAccum += rate * dt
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
	a.removeExcessFood(budget)
}

// removeExcessFood picks budget pellets by priority and removes them:
// value tier ascending (smallest first), then arena ring from the edge inward,
// uniformly at random inside each tier.
func (a *Arena) removeExcessFood(budget int) {
	if budget <= 0 || a.foodAlive == 0 {
		return
	}
	if budget > a.foodAlive {
		budget = a.foodAlive
	}
	const bucketCount = foodTrimValueBuckets * foodTrimRingBands
	var counts [bucketCount]int
	invR2 := 1.0
	if a.arenaRadius > 0 {
		invR2 = 1 / (a.arenaRadius * a.arenaRadius)
	}
	bucketOf := func(f *Food) int {
		tier := int(foodWireValue(f.Value))
		if tier < 1 {
			tier = 1
		} else if tier > foodTrimValueBuckets {
			tier = foodTrimValueBuckets
		}
		ring := int((f.Pos.X*f.Pos.X + f.Pos.Y*f.Pos.Y) * invR2 * foodTrimRingBands)
		if ring < 0 {
			ring = 0
		} else if ring >= foodTrimRingBands {
			ring = foodTrimRingBands - 1
		}
		return (tier-1)*foodTrimRingBands + ring
	}

	alive := 0
	for _, f := range a.foods {
		if f == nil || !f.Alive {
			continue
		}
		counts[bucketOf(f)]++
		alive++
	}
	if alive == 0 {
		return
	}
	if budget > alive {
		budget = alive
	}

	var quotas [bucketCount]int
	remaining := budget
	for tier := 0; tier < foodTrimValueBuckets && remaining > 0; tier++ {
		for ring := foodTrimRingBands - 1; ring >= 0 && remaining > 0; ring-- {
			idx := tier*foodTrimRingBands + ring
			n := counts[idx]
			if n == 0 {
				continue
			}
			q := n
			if q > remaining {
				q = remaining
			}
			quotas[idx] = q
			remaining -= q
		}
	}

	var starts [bucketCount]int
	offset := 0
	for idx, q := range quotas {
		if q > 0 {
			starts[idx] = offset
			offset += q
		}
	}
	if offset == 0 {
		return
	}
	if cap(a.foodTrimSelected) < offset {
		a.foodTrimSelected = make([]*Food, offset)
	} else {
		a.foodTrimSelected = a.foodTrimSelected[:offset]
	}
	selected := a.foodTrimSelected

	// Two-pass reservoir sampling inside every selected bucket.
	var seen [bucketCount]int
	for _, f := range a.foods {
		if f == nil || !f.Alive {
			continue
		}
		idx := bucketOf(f)
		q := quotas[idx]
		if q == 0 {
			continue
		}
		seen[idx]++
		if seen[idx] <= q {
			selected[starts[idx]+seen[idx]-1] = f
		} else if pick := a.rng.Intn(seen[idx]); pick < q {
			selected[starts[idx]+pick] = f
		}
	}
	for _, f := range selected {
		if f != nil && f.Alive {
			a.removeFood(f)
		}
	}
	clear(selected)
	a.foodTrimSelected = selected[:0]
}

// trimFoodOutsideArena removes pellets outside the current playable circle
// (the zone line is arenaRadius). It is called when the arena shrinks, every
// tick while it does, so it only looks at grid cells that reach past the
// circle instead of at every pellet.
func (a *Arena) trimFoodOutsideArena() {
	limit2 := a.arenaRadius * a.arenaRadius
	g := a.foodGrid
	out := a.foodTrimScratch[:0]
	for cy := 0; cy < g.n; cy++ {
		y0 := g.origin + float64(cy)*g.cellSize
		fy := max(math.Abs(y0), math.Abs(y0+g.cellSize))
		for cx := 0; cx < g.n; cx++ {
			// Border cells also hold pellets clamped in from beyond the grid.
			border := cx == 0 || cy == 0 || cx == g.n-1 || cy == g.n-1
			x0 := g.origin + float64(cx)*g.cellSize
			fx := max(math.Abs(x0), math.Abs(x0+g.cellSize))
			if !border && fx*fx+fy*fy <= limit2 {
				continue // the whole cell is inside the circle
			}
			for _, f := range g.cells[cy*g.n+cx].foods {
				if f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y > limit2 {
					out = append(out, f)
				}
			}
		}
	}
	// removeFood swaps the last pellet into the hole: removing in descending
	// index order leaves a.foods exactly as a backward walk over it would.
	slices.SortFunc(out, func(x, y *Food) int { return int(y.gidx) - int(x.gidx) })
	for _, f := range out {
		a.removeFood(f)
	}
	clear(out)
	a.foodTrimScratch = out[:0]
}

// pickAmbientSpawnPos picks a uniformly random point in the playable disk and
// only resamples when that point's local neighborhood is unusually crowded
// (for example a dense corpse pile). Unlike picking the emptiest of several
// candidates, rejection sampling does not bias respawns toward boundary
// sectors on small maps.
func (a *Arena) pickAmbientSpawnPos() Vec2 {
	if a.arenaRadius <= 0 {
		return Vec2{}
	}
	target := a.foodTarget
	if target < 1 {
		target = 1
	}
	queryR := a.arenaRadius * math.Sqrt(ambientSpawnLocalNeighbors/float64(target))
	if queryR > a.arenaRadius {
		queryR = a.arenaRadius
	}
	threshold := int(math.Ceil(ambientSpawnLocalNeighbors * ambientSpawnDensityFactor))
	best := Vec2{}
	bestCount := math.MaxInt
	for i := 0; i < ambientSpawnCandidates; i++ {
		cand := a.randomFoodPos()
		count := a.foodGrid.countWithin(cand.X, cand.Y, queryR)
		if count <= threshold {
			return cand
		}
		if count < bestCount {
			bestCount = count
			best = cand
		}
	}
	return best
}

func (a *Arena) fillFoodToTarget() {
	for i := 0; i < 200 && a.foodAlive < a.foodTarget && a.foodAlive < a.maxFood; i++ {
		if a.spawnFood(a.pickAmbientSpawnPos(), a.randomAmbientFoodValue(), uint8(a.rng.Intn(foodColorCount)), FoodAmbient) == nil {
			break
		}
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
	if a.tick < s.MagnetUntil {
		magnetReach := orbMagnetRadius + a.cfg.EatSlack
		if dist2(s.Head, f.Pos) <= magnetReach*magnetReach {
			return true
		}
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

// snapToWire moves a pellet onto the wire quantization grid. Pellets never
// move, so the server and every client then hold bit-identical positions,
// and clients can derive each pellet's food cell themselves (cell drops in
// snapshots, see diffFood). The shift is at most half a grid step (~0.2).
func (a *Arena) snapToWire(p Vec2) Vec2 {
	r := a.quantRadius()
	qx, qy := protocol.Quantize(p.X, r), protocol.Quantize(p.Y, r)
	out := Vec2{X: protocol.Dequantize(qx, r), Y: protocol.Dequantize(qy, r)}
	// Rounding may push a pellet on the border just outside the playable
	// circle; step it back inside on the grid.
	lim := a.arenaRadius
	if l1 := lim + 1; p.X*p.X+p.Y*p.Y <= l1*l1 {
		for i := 0; i < 4 && out.X*out.X+out.Y*out.Y > lim*lim; i++ {
			if out.X > 0 {
				qx--
			} else if out.X < 0 {
				qx++
			}
			if out.Y > 0 {
				qy--
			} else if out.Y < 0 {
				qy++
			}
			out = Vec2{X: protocol.Dequantize(qx, r), Y: protocol.Dequantize(qy, r)}
		}
	}
	return out
}
