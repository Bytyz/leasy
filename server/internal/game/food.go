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
	f.Alive = false
	if a.foodByID[f.ID] == f {
		delete(a.foodByID, f.ID)
	}
	a.foodAlive--
	if f.Kind == FoodAmbient {
		a.ambientAlive--
	}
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
}

func (a *Arena) spawnFood(pos Vec2, value float64, color uint8, kind FoodKind) *Food {
	if value <= 0 || a.foodAlive >= a.maxFood {
		return nil
	}
	f := &Food{
		ID:    a.nextFoodID,
		Pos:   pos,
		Value: value,
		Color: color % foodColorCount,
		Kind:  kind,
		Alive: true,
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

func (a *Arena) randomFoodPos() Vec2 {
	r := a.arenaRadius * 0.97 * math.Sqrt(a.rng.Float64())
	ang := a.rng.Float64() * 2 * math.Pi
	return Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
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
// it shrank. It runs once per second and rebuilds the food grid only when
// something was actually removed.
func (a *Arena) trimFoodOutsideArena() {
	limit := a.arenaRadius * 0.97
	limit2 := limit * limit
	removed := 0
	for _, f := range a.foods {
		if !f.Alive {
			continue
		}
		if f.Pos.X*f.Pos.X+f.Pos.Y*f.Pos.Y <= limit2 {
			continue
		}
		f.Alive = false
		if a.foodByID[f.ID] == f {
			delete(a.foodByID, f.ID)
		}
		a.foodAlive--
		if f.Kind == FoodAmbient {
			a.ambientAlive--
		}
		removed++
	}
	if removed > 0 {
		a.vacuumFood()
	}
}

func (a *Arena) fillFoodToTarget() {
	for i := 0; i < 200 && a.ambientAlive < a.foodTarget; i++ {
		a.spawnFood(a.randomFoodPos(), 0.8+a.rng.Float64()*0.8, uint8(a.rng.Intn(foodColorCount)), FoodAmbient)
	}
}

// vacuumFood removes eaten pellets from the slice and rebuilds the spatial
// index. Called periodically so memory does not grow forever.
func (a *Arena) vacuumFood() {
	alive := a.foods[:0]
	for _, f := range a.foods {
		if f.Alive {
			alive = append(alive, f)
		}
	}
	a.foods = alive
	a.foodGrid.rebuild(a.foods)
}
