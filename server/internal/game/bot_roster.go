package game

import (
	"math"
)

func (a *Arena) spawnBotSnake(b *Bot) {
	// All bots (regular and super) start with the same mass as players.
	mass := a.cfg.StartMass
	pos, angle, ok := a.safeSpawn(mass)
	if !ok {
		pos = a.randomFoodPos()
		angle = a.rng.Float64() * 2 * math.Pi
	}
	s := a.newSnake(b.ID, b.Name, b.Skin, true, pos, angle, mass)
	b.WantAngle = s.Angle
	b.HasWant = true
	b.WantBoost = false
	b.BoostLockUntil = a.tick
	b.NextThink = a.tick
	b.TargetID = 0
	b.LastTargetID = 0
	b.OrbitDir = 0
	b.HuntUntil = 0
	b.HuntCooldownUntil = 0
	// Index immediately so safeSpawn sees this body while the roster spawns.
	a.addSnake(s)
}

// targetBotCount reduces the configured bot roster by 10 for every full 50
// alive humans above 100:
//
//	<=100 humans -> full roster (150)
//	150 -> 140, 200 -> 130, 300 -> 110, 500 -> 70, ...
func (a *Arena) targetBotCount() int {
	if a.cfg.Bots <= 0 {
		return 0
	}
	// A super-only arena (3 super bots) keeps its roster on every map size.
	if a.cfg.Bots <= botSuperCount {
		return a.cfg.Bots
	}
	humans := a.aliveHumans
	drop := 0
	if humans > 100 {
		drop = ((humans - 100) / 50) * 10
	}
	n := a.cfg.Bots - drop
	if n < 0 {
		n = 0
	}
	if n > a.cfg.Bots {
		n = a.cfg.Bots
	}
	return n
}

func (a *Arena) activeBotCount() int {
	count := 0
	for _, b := range a.botList {
		if b != nil && !b.Disabled {
			count++
		}
	}
	return count
}

// syncBotCount enables/disables bots from the fixed roster to match the
// current human population without recreating identities.
func (a *Arena) syncBotCount() {
	if a.cfg.Bots <= 0 {
		return
	}
	target := a.targetBotCount()
	active := a.activeBotCount()
	if active > target {
		need := active - target
		for i := len(a.botList) - 1; i >= 0 && need > 0; i-- {
			b := a.botList[i]
			if b == nil || b.Disabled {
				continue
			}
			b.Disabled = true
			b.RespawnAt = 0
			a.removeSnake(b.ID)
			need--
		}
		return
	}
	if active < target {
		need := target - active
		delay := uint64(0)
		for _, b := range a.botList {
			if need == 0 {
				break
			}
			if b == nil || !b.Disabled {
				continue
			}
			b.Disabled = false
			b.RespawnAt = a.tick + delay
			delay++
			need--
		}
	}
}

func (a *Arena) updateBots() {
	a.syncBotCount()
	dt := 1.0 / float64(a.cfg.TickRate)
	for _, b := range a.botList {
		if b.Disabled {
			continue
		}
		s := a.snakes[b.ID]
		if s == nil {
			if a.tick >= b.RespawnAt {
				a.spawnBotSnake(b)
			}
			continue
		}
		rate := float64(botActionsPerSecond)
		if b.Difficulty == BotSuper {
			rate = botSuperActionsPerSecond
		}
		minActionTicks := uint64(math.Ceil(float64(a.cfg.TickRate) / rate))
		if minActionTicks < 1 {
			minActionTicks = 1
		}
		if a.tick >= b.NextThink {
			switch b.Difficulty {
			case BotSuper:
				a.thinkSuper(b, s)
			case BotSmart:
				a.thinkSmart(b, s)
			case BotPro:
				a.thinkPro(b, s)
			default:
				a.thinkMedium(b, s)
			}
			// Cap decisions at the difficulty's action rate; movement itself
			// stays continuously smoothed.
			if earliest := a.tick + minActionTicks; b.NextThink < earliest {
				b.NextThink = earliest
			}
		}
		a.applyBotControl(b, s, dt)
	}
}

// reportLiveBotScores publishes current alive-bot scores to the daily top.
// Regular bots usually get there on death, but super bots survive for a very
// long time, so without live updates they would stay invisible in the daily
// leaderboard.
func (a *Arena) reportLiveBotScores() {
	if a.statsSink == nil {
		return
	}
	for _, b := range a.botList {
		if b == nil || b.Disabled {
			continue
		}
		s := a.snakes[b.ID]
		if s == nil || s.removed {
			continue
		}
		score := s.Score()
		if score == 0 {
			continue
		}
		a.statsSink.RecordGame(GameResult{
			ProfileID: b.ID,
			Name:      b.Name,
			Skin:      b.Skin,
			Score:     score,
			Live:      true,
		})
	}
}
