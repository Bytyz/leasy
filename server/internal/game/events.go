package game

import (
	"math"

	"leasy/server/internal/protocol"
)

func (a *Arena) handleEvent(e Event) {
	switch e.Type {
	case EventJoin, EventRespawn:
		if len(a.spawnQueue) > 0 || a.spawnBudget <= 0 {
			a.spawnQueue = append(a.spawnQueue, e)
			return
		}
		a.spawnBudget--
		a.handleSpawnEvent(e)
	case EventEat:
		a.handleEat(e)
	case EventStop:
		a.handleStop(e)
	case EventEmote:
		a.handleEmote(e)
	}
}

func (a *Arena) handleSpawnEvent(e Event) {
	if e.Type == EventJoin {
		a.handleJoin(e)
	} else {
		a.handleRespawn(e)
	}
}

const (
	emoteDurationSeconds = 2.0
	emoteCooldownSeconds = 0.8
)

func (a *Arena) handleEmote(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive || p.Conn == nil {
		return
	}
	s := a.snakes[p.ID]
	if s == nil || e.Emote > 9 {
		return
	}
	if a.tick < p.emoteReadyAt {
		return
	}
	p.emoteReadyAt = a.tick + a.cfg.secondsToTicks(emoteCooldownSeconds)
	s.Emote = e.Emote
	s.EmoteUntil = a.tick + a.cfg.secondsToTicks(emoteDurationSeconds)
}

func (a *Arena) handleStop(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive || p.Conn == nil {
		return
	}
	s := a.snakes[p.ID]
	if s == nil || a.snakeSlowed(s) || a.tick < s.StopReadyAt {
		return
	}
	// Cooldown is measured from activation: 1s at half speed, reusable after 6s.
	s.StopUntil = a.tick + a.cfg.StopTicks()
	s.StopReadyAt = a.tick + a.cfg.StopCooldownTicks()
}

func (a *Arena) handleEat(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive || p.Conn == nil {
		return
	}
	s := a.snakes[p.ID]
	if s == nil {
		return
	}
	// Token bucket: a client can only ask so often, whatever it claims.
	if a.tick > p.eatRefillAt {
		p.eatTokens += float64(a.tick-p.eatRefillAt) * a.cfg.EatRatePerSec / float64(a.cfg.TickRate)
		p.eatTokens = math.Min(p.eatTokens, a.cfg.EatRatePerSec)
		p.eatRefillAt = a.tick
	}
	if p.eatTokens < 1 {
		a.eatRejected++
		return
	}
	p.eatTokens--
	f := a.foodByID[e.FoodID]
	if f == nil || !f.Alive {
		return
	}
	a.eatRequests++
	// Only pellets this viewer was actually sent can be requested.
	if _, ok := p.foodSubs[f.cell]; !ok {
		a.eatRejected++
		return
	}
	if !a.withinEatReach(s, f) {
		a.eatRejected++
		return
	}
	if a.consumeFood(s, f) {
		a.eatAccepted++
	}
}

func (a *Arena) newPlayer(e Event) *Player {
	return &Player{
		ID:             e.ID,
		ProfileID:      e.ProfileID,
		Name:           e.Name,
		Skin:           e.Skin % SkinCount,
		Conn:           e.Conn,
		Input:          e.Input,
		BestScore:      e.BestScore,
		SnapshotOffset: uint64(e.ID) % uint64(a.snapshotEvery),
		eatTokens:      a.cfg.EatRatePerSec,
		eatRefillAt:    a.tick,
		foodSubs:       make(map[int32]*foodSub, 64),
		known:          make(map[uint16]knownSnake, 64),
	}
}

func (a *Arena) handleJoin(e Event) {
	if e.Conn == nil {
		return
	}
	if e.Name == "" {
		e.Name = "leasy.fun"
	}
	if _, exists := a.players[e.ID]; exists {
		// Same player ID twice means a replayed join token. Reject the newcomer;
		// its Close/leave cannot touch the live session (leave checks conn).
		a.sendFatal(e.Conn, protocol.ErrBadToken, "Already connected")
		return
	}

	// One active connection per profile. A reconnect (or a second tab) takes
	// over the old session; a live snake is resumed instead of being dropped.
	var resume *Player
	if e.ProfileID != 0 {
		if oldID, ok := a.activeProfiles[e.ProfileID]; ok {
			if old := a.players[oldID]; old != nil {
				if old.Conn != nil {
					oc := old.Conn
					old.Conn = nil
					a.sendFatal(oc, protocol.ErrReplaced, "Opened in another tab")
				}
				if old.Alive && a.snakes[oldID] != nil {
					resume = old
				} else {
					a.dropPlayer(oldID)
				}
			} else {
				delete(a.activeProfiles, e.ProfileID)
			}
		}
	}
	if resume != nil {
		a.resumePlayer(resume, e)
		return
	}
	if len(a.players) >= a.cfg.MaxPlayers {
		a.sendFatal(e.Conn, protocol.ErrArenaFull, "Arena is full")
		return
	}

	pos, angle, ok := a.safeSpawn(a.cfg.StartMass)
	if !ok {
		pos = Vec2{}
		angle = a.rng.Float64() * 2 * math.Pi
	}
	p := a.newPlayer(e)
	s := a.newSnake(e.ID, p.Name, p.Skin, false, pos, angle, a.cfg.StartMass)
	p.Alive = true
	p.InputAngle = s.Angle
	p.LastRespawnTick = a.tick
	a.players[e.ID] = p
	a.addSnake(s)
	if e.ProfileID != 0 {
		a.activeProfiles[e.ProfileID] = e.ID
	}
	a.lastHumanTick = a.tick
	a.joins++
	a.ranksDirty = true
	a.greet(p, s)
}

// resumePlayer moves a live snake (from a dropped or replaced connection) to
// the new connection. The snake keeps its body, mass and position; its ID
// changes to the new player ID, so remote viewers see a fresh identity.
func (a *Arena) resumePlayer(old *Player, e Event) {
	s := a.snakes[old.ID]
	delete(a.snakes, old.ID)
	delete(a.players, old.ID)
	a.freeNetID(old.ID)
	s.ID = e.ID
	s.netID = a.netID(e.ID)
	s.ident = a.nextIdent()
	a.snakes[e.ID] = s // same object stays in a.order at its slot

	p := a.newPlayer(e)
	p.Name = s.Name
	p.Skin = s.Skin
	p.Alive = true
	p.BestScore = max(old.BestScore, e.BestScore)
	p.InputAngle = a.steerAngle(s, s.TargetAngle)
	p.LastRespawnTick = old.LastRespawnTick
	a.players[e.ID] = p
	a.activeProfiles[e.ProfileID] = e.ID
	a.lastHumanTick = a.tick
	a.resumes++
	a.greet(p, s)
}

func (a *Arena) greet(p *Player, s *Snake) {
	conn := p.Conn
	if !conn.TrySend(a.encodeWelcome(p, s)) {
		a.disconnectPlayer(p)
		conn.Close()
		return
	}
	// The first snapshot goes out with this tick's parallel snapshot phase
	// (or the next tick's, for events handled between ticks) instead of being
	// encoded here on the arena goroutine.
	p.greetPending = true
	a.greetsPending = true
}

func (a *Arena) dropPlayer(id uint32) {
	if p := a.players[id]; p != nil && p.ProfileID != 0 {
		if a.activeProfiles[p.ProfileID] == id {
			delete(a.activeProfiles, p.ProfileID)
		}
	}
	if _, ok := a.players[id]; ok {
		a.freeNetID(id)
	}
	delete(a.players, id)
	a.removeSnake(id)
}

// deathRetrySeconds is how long a refused Death message is retried before
// the player is treated as gone.
const deathRetrySeconds = 5

// retryDeathMessages resends Death messages a full send queue refused.
func (a *Arena) retryDeathMessages() {
	if len(a.deathRetries) == 0 {
		return
	}
	limit := a.cfg.secondsToTicks(deathRetrySeconds)
	keep := a.deathRetries[:0]
	for _, id := range a.deathRetries {
		p := a.players[id]
		if p == nil || p.deathMsg == nil {
			continue
		}
		if p.Conn == nil {
			p.deathMsg = nil
			continue
		}
		if p.Conn.TrySend(p.deathMsg) {
			p.deathMsg = nil
			continue
		}
		if a.tick-p.deathMsgTick >= limit {
			p.deathMsg = nil
			conn := p.Conn
			a.disconnectPlayer(p)
			conn.Close()
			continue
		}
		keep = append(keep, id)
	}
	a.deathRetries = keep
}

// handleLeave processes a closed connection. conn == nil forces the leave.
func (a *Arena) handleLeave(id uint32, conn Conn) {
	if len(a.spawnQueue) > 0 {
		a.cancelQueuedJoin(id, conn)
	}
	p := a.players[id]
	if p == nil || p.Conn == nil {
		return
	}
	if conn != nil && p.Conn != conn {
		return // stale socket (replaced tab, rejected duplicate token)
	}
	a.disconnectPlayer(p)
}

// disconnectPlayer detaches the connection. A live snake keeps moving
// straight for DisconnectGrace seconds: the owner can resume it by
// reconnecting, and closing the tab can no longer be used to dodge a death.
func (a *Arena) disconnectPlayer(p *Player) {
	p.Conn = nil
	p.InputBoost = false
	if p.Alive && a.snakes[p.ID] != nil {
		p.DisconnectedAt = a.tick
		return
	}
	a.dropPlayer(p.ID)
}

// expireDisconnected kills snakes whose grace period ran out (no killer) and
// drops disconnected players without a snake.
func (a *Arena) expireDisconnected() {
	grace := a.cfg.secondsToTicks(a.cfg.DisconnectGrace)
	for id, p := range a.players {
		if p.Conn != nil {
			continue
		}
		if !p.Alive || a.snakes[id] == nil {
			a.dropPlayer(id)
			continue
		}
		if a.tick-p.DisconnectedAt >= grace {
			if _, dying := a.deaths[id]; !dying {
				a.deaths[id] = 0
			}
		}
	}
}

// kickIdle disconnects players who sit dead in the menu for too long, so
// they do not hold one of the MaxPlayers slots forever.
func (a *Arena) kickIdle() {
	limit := a.cfg.secondsToTicks(a.cfg.IdleKick)
	for id, p := range a.players {
		if p.Alive || p.Conn == nil || a.tick-p.DiedAt < limit {
			continue
		}
		conn := p.Conn
		a.dropPlayer(id)
		a.idleKicks++
		a.sendFatal(conn, protocol.ErrIdle, "Disconnected for inactivity")
	}
}

func (a *Arena) handleRespawn(e Event) {
	p := a.players[e.ID]
	if p == nil || p.Alive || p.Conn == nil || p.deathMsg != nil {
		return
	}
	if a.tick-p.LastRespawnTick < uint64(a.cfg.TickRate/2) {
		return
	}
	skin := e.Skin % SkinCount
	pos, angle, ok := a.safeSpawn(a.cfg.StartMass)
	if !ok {
		pos = Vec2{}
		angle = a.rng.Float64() * 2 * math.Pi
	}
	s := a.newSnake(p.ID, p.Name, skin, false, pos, angle, a.cfg.StartMass)
	p.Skin = skin
	p.Alive = true
	p.InputAngle = s.Angle
	p.InputBoost = false
	p.LastRespawnTick = a.tick
	a.addSnake(s)
	a.lastHumanTick = a.tick
	a.ranksDirty = true
	// The respawn snapshot is sent in the snapshot phase (see greet).
	p.greetPending = true
	a.greetsPending = true
}
