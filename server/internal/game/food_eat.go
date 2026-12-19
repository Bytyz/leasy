package game

func (a *Arena) eatFood() {
	for _, s := range a.order {
		if s.removed {
			continue
		}
		headR := s.Radius(a.cfg)
		// Query radius must cover the largest possible pellet (25) so large
		// corpse chunks inside eat reach are never skipped by the grid query.
		queryR := headR + 25 + headR*eatMouthFactor + 2
		magnet := a.tick < s.MagnetUntil
		if magnet && orbMagnetRadius > queryR {
			queryR = orbMagnetRadius
		}
		superBot := false
		if b := a.bots[s.ID]; s.IsBot && b != nil && b.Difficulty == BotSuper {
			superBot = true
			if superBotFoodRadius > queryR {
				queryR = superBotFoodRadius
			}
		}
		items := a.foodGrid.query(s.Head.X, s.Head.Y, queryR, a.foodScratch)
		magnetR2 := orbMagnetRadius * orbMagnetRadius
		superR2 := superBotFoodRadius * superBotFoodRadius
		for _, f := range items {
			if !f.Alive {
				continue
			}
			d2 := dist2(s.Head, f.Pos)
			eatR := a.eatRadius(s, f)
			if d2 <= eatR*eatR || (magnet && d2 <= magnetR2) || (superBot && d2 <= superR2) {
				a.consumeFood(s, f)
			}
		}
		clear(items)
		a.foodScratch = items[:0]
	}
}
