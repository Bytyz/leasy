package game

import "math"

const foodColorCount = 8

// foodRadiusForValue is the bright solid core of a pellet. The client uses the
// same curve for its sprite, so server contact and pixels match.
func foodRadiusForValue(value float64) float64 {
	if value < 0.2 {
		value = 0.2
	}
	r := 2.5 + math.Sqrt(value)*1.2
	if r > 8 {
		r = 8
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

func (a *Arena) spawnFood(pos Vec2, value float64, color uint8, kind FoodKind) *Food {
	if value <= 0 {
		return nil
	}
	if kind == FoodAmbient {
		if a.foodAlive >= a.maxFood {
			return nil
		}
	} else if a.foodAlive >= a.foodTarget*foodHardCapFactor+500 {
		return nil
	}
	f := &Food{
		ID:    a.nextFoodID,
		Pos:   pos,
		Value: value,
		Color: color % foodColorCount,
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
	return 0.8 + a.rng.Float64()*2.4 // 0.8..3.2 points, visibly different sizes
}

// foodTargetForRadius keeps food density constant for the current playable
// circle instead of the full configured arena.
func (a *Arena) foodTargetForRadius(radius float64) int {
	area := math.Pi * radius * radius
	n := int(area / a.cfg.FoodDensity)
	if n < 200 {
		n = 200
	}
	return n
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

func (a *Arena) fillFoodToTarget() {
	for i := 0; i < 200 && a.ambientAlive < a.foodTarget; i++ {
		a.spawnFood(a.randomFoodPos(), a.randomAmbientFoodValue(), uint8(a.rng.Intn(foodColorCount)), FoodAmbient)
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
