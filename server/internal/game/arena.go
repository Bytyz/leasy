package game

import (
	"context"
	"log/slog"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"
)

type Conn interface {
	TrySend([]byte) bool
	Close()
}

type EventType uint8

const (
	EventJoin EventType = iota
	EventLeave
	EventInput
	EventRespawn
	EventEat
	EventStop
)

type Event struct {
	Type      EventType
	ID        uint32
	ProfileID uint32
	Name      string
	Skin      uint8
	Conn      Conn
	Seq       uint32
	FoodID    uint32
	Angle     float64
	Boost     bool
}

// PlayerStats receives finished-game events. Implementations must be safe to
// call from the arena goroutine.
type PlayerStats interface {
	PlayerDied(profileID uint32, score uint32, killerProfileID uint32) (best uint32, newRecord bool)
}

type Player struct {
	ID        uint32
	ProfileID uint32
	Name      string
	Skin      uint8
	Conn      Conn
	Alive     bool

	InputAngle float64
	InputBoost bool
	LastSeq    uint32

	SeenFood        map[uint32]uint64
	SnapshotOffset  uint64
	LastRespawnTick uint64
	DeathScore      uint32
	DeathPos        Vec2
}

type Bot struct {
	ID         uint32
	Name       string
	Skin       uint8
	Difficulty BotDifficulty
	NextThink  uint64
	RespawnAt  uint64
}

type Stats struct {
	Players          int     `json:"players"`
	Snakes           int     `json:"snakes"`
	Food             int     `json:"food"`
	FoodTarget       int     `json:"foodTarget"`
	Tick             uint64  `json:"tick"`
	TickMS           float64 `json:"tickMs"`
	TickAvgMS        float64 `json:"tickAvgMs"`
	TickP95MS        float64 `json:"tickP95Ms"`
	TickP99MS        float64 `json:"tickP99Ms"`
	UptimeSeconds    int64   `json:"uptimeSeconds"`
	ArenaRadius      float64 `json:"arenaRadius"`
	Joins            uint64  `json:"joins"`
	Deaths           uint64  `json:"deaths"`
	SnapshotsSent    uint64  `json:"snapshotsSent"`
	SnapshotBytes    uint64  `json:"snapshotBytes"`
	SnapshotsDropped uint64  `json:"snapshotsDropped"`
	EatRequests      uint64  `json:"eatRequests"`
	EatAccepted      uint64  `json:"eatAccepted"`
}

type Arena struct {
	cfg       Config
	logger    *slog.Logger
	events    chan Event
	statsSink PlayerStats

	players        map[uint32]*Player
	snakes         map[uint32]*Snake
	bots           map[uint32]*Bot
	activeProfiles map[uint32]uint32 // profileID -> playerID

	foods        []*Food
	foodByID     map[uint32]*Food
	foodGrid     *foodGrid
	segGrid      *segGrid
	foodTarget   int
	maxFood      int
	foodAlive    int
	ambientAlive int
	nextFoodID   uint32

	tick          uint64
	lastHumanTick uint64
	arenaRadius   float64 // current playable circle, driven by connected players
	rng           *rand.Rand

	snapshotEvery    int
	leaderboardEvery int
	startedAt        time.Time

	deaths map[uint32]uint32

	visibleScratch map[uint32]float64
	visibleSnakes  []renderSnake
	foodScratch    []*Food
	foodQuery      []*Food
	foodAdds       []*Food
	foodRemoves    []uint32
	segScratch     []segEntry
	botFoodScratch []*Food
	botSegScratch  []segEntry
	bodyKept       []bool
	bodyIdx        []int

	statsMu sync.Mutex
	stats   Stats

	tickRing    [240]float64
	tickRingPos int
	tickRingLen int

	joins            uint64
	deathsTotal      uint64
	snapshotsSent    uint64
	snapshotBytes    uint64
	snapshotsDropped uint64
	eatRequests      uint64
	eatAccepted      uint64
}

func NewArena(cfg Config, logger *slog.Logger) *Arena {
	if logger == nil {
		logger = slog.Default()
	}
	seed := cfg.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	a := &Arena{
		cfg:            cfg,
		logger:         logger,
		events:         make(chan Event, 16384),
		players:        make(map[uint32]*Player, cfg.MaxPlayers),
		snakes:         make(map[uint32]*Snake, cfg.MaxPlayers+cfg.Bots),
		bots:           make(map[uint32]*Bot, cfg.Bots),
		activeProfiles: make(map[uint32]uint32, cfg.MaxPlayers),
		foodByID:       make(map[uint32]*Food, 32768),
		foodGrid:       newFoodGrid(400),
		segGrid:        newSegGrid(300),
		rng:            rand.New(rand.NewSource(seed)),
		deaths:         make(map[uint32]uint32, 64),
		visibleScratch: make(map[uint32]float64, 128),
		visibleSnakes:  make([]renderSnake, 0, 24),
		foodScratch:    make([]*Food, 0, 1024),
		foodQuery:      make([]*Food, 0, 1024),
		foodAdds:       make([]*Food, 0, 512),
		foodRemoves:    make([]uint32, 0, 512),
		segScratch:     make([]segEntry, 0, 512),
		botFoodScratch: make([]*Food, 0, 64),
		botSegScratch:  make([]segEntry, 0, 64),
		startedAt:      time.Now(),
	}
	a.snapshotEvery = cfg.SnapshotEvery()
	a.leaderboardEvery = maxInt(1, cfg.TickRate/2)
	// The arena starts at its minimal (half) radius because no players are
	// connected yet; it grows toward cfg.ArenaRadius as players join.
	a.arenaRadius = cfg.ArenaRadius * arenaMinRadiusRatio
	a.foodTarget = a.foodTargetForRadius(a.arenaRadius)
	a.maxFood = a.foodTarget * 2
	if a.maxFood < 500 {
		a.maxFood = 500
	}

	for a.ambientAlive < a.foodTarget {
		a.spawnFood(a.randomFoodPos(), 0.8+a.rng.Float64()*0.8, uint8(a.rng.Intn(foodColorCount)), FoodAmbient)
	}

	names := a.botRoster(cfg.Bots)
	for i := 0; i < cfg.Bots; i++ {
		id := uint32(0x80000000) + uint32(i)
		b := &Bot{
			ID:         id,
			Name:       names[i],
			Skin:       uint8(a.rng.Intn(SkinCount)),
			Difficulty: botDifficultyForIndex(i),
		}
		a.bots[id] = b
		a.spawnBotSnake(b)
	}
	a.updateStats(0)
	return a
}

const (
	arenaMinRadiusRatio   = 0.5  // radius with 0 connected players (half of full)
	arenaGrowRatePerSec   = 0.10 // fraction of full radius per second
	arenaShrinkRatePerSec = 0.01 // fraction of full radius per second
)

// targetArenaRadius scales linearly with connected human players: half of the
// full radius when empty, full radius at MaxPlayers. Bots do not affect it.
func (a *Arena) targetArenaRadius() float64 {
	players := len(a.players)
	if players < 0 {
		players = 0
	}
	if players > a.cfg.MaxPlayers {
		players = a.cfg.MaxPlayers
	}
	minRadius := a.cfg.ArenaRadius * arenaMinRadiusRatio
	frac := float64(players) / float64(a.cfg.MaxPlayers)
	return minRadius + (a.cfg.ArenaRadius-minRadius)*frac
}

// updateArenaRadius moves the playable circle toward its target. Growth is
// quick, shrinking is slow enough for snakes near the edge to turn inward.
func (a *Arena) updateArenaRadius(dt float64) {
	target := a.targetArenaRadius()
	switch {
	case target > a.arenaRadius:
		step := a.cfg.ArenaRadius * arenaGrowRatePerSec * dt
		a.arenaRadius = math.Min(target, a.arenaRadius+step)
	case target < a.arenaRadius:
		step := a.cfg.ArenaRadius * arenaShrinkRatePerSec * dt
		a.arenaRadius = math.Max(target, a.arenaRadius-step)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (a *Arena) Config() Config { return a.cfg }

func (a *Arena) SetStatsSink(sink PlayerStats) { a.statsSink = sink }

func (a *Arena) Run(ctx context.Context) {
	ticker := time.NewTicker(a.cfg.TickDuration())
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case e := <-a.events:
			a.handleEvent(e)
		case <-ticker.C:
			a.step()
		}
	}
}

// Post queues an event. Input events are dropped if the queue is full; other
// events are queued with a short timeout.
func (a *Arena) Post(e Event) bool {
	if e.Type == EventInput || e.Type == EventEat || e.Type == EventStop {
		select {
		case a.events <- e:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case a.events <- e:
		return true
	case <-timer.C:
		if e.Conn != nil {
			e.Conn.Close()
		}
		return false
	}
}

func (a *Arena) Stats() Stats {
	a.statsMu.Lock()
	s := a.stats
	a.statsMu.Unlock()
	s.UptimeSeconds = int64(time.Since(a.startedAt).Seconds())
	return s
}

func (a *Arena) updateStats(tickMS float64) {
	a.tickRing[a.tickRingPos] = tickMS
	a.tickRingPos = (a.tickRingPos + 1) % len(a.tickRing)
	if a.tickRingLen < len(a.tickRing) {
		a.tickRingLen++
	}

	avg, p95, p99 := a.stats.TickAvgMS, a.stats.TickP95MS, a.stats.TickP99MS
	if a.tick%uint64(a.cfg.TickRate) == 0 && a.tickRingLen > 0 {
		var buf [240]float64
		n := 0
		for i := 0; i < a.tickRingLen; i++ {
			idx := (a.tickRingPos - 1 - i + len(a.tickRing)) % len(a.tickRing)
			buf[n] = a.tickRing[idx]
			n++
		}
		sum := 0.0
		for i := 0; i < n; i++ {
			sum += buf[i]
		}
		sort.Float64s(buf[:n])
		avg = sum / float64(n)
		p95 = buf[(n-1)*95/100]
		p99 = buf[(n-1)*99/100]
	}

	a.statsMu.Lock()
	a.stats = Stats{
		Players:          len(a.players),
		Snakes:           len(a.snakes),
		Food:             a.foodAlive,
		FoodTarget:       a.foodTarget,
		Tick:             a.tick,
		TickMS:           tickMS,
		TickAvgMS:        avg,
		TickP95MS:        p95,
		TickP99MS:        p99,
		UptimeSeconds:    int64(time.Since(a.startedAt).Seconds()),
		ArenaRadius:      a.arenaRadius,
		Joins:            a.joins,
		Deaths:           a.deathsTotal,
		SnapshotsSent:    a.snapshotsSent,
		SnapshotBytes:    a.snapshotBytes,
		SnapshotsDropped: a.snapshotsDropped,
		EatRequests:      a.eatRequests,
		EatAccepted:      a.eatAccepted,
	}
	a.statsMu.Unlock()
}

func (a *Arena) handleEvent(e Event) {
	switch e.Type {
	case EventJoin:
		a.handleJoin(e)
	case EventLeave:
		a.handleLeave(e.ID)
	case EventInput:
		a.handleInput(e)
	case EventRespawn:
		a.handleRespawn(e)
	case EventEat:
		a.handleEat(e)
	case EventStop:
		a.handleStop(e)
	}
}

func (a *Arena) handleStop(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive {
		return
	}
	s := a.snakes[p.ID]
	if s == nil || a.snakeStopped(s) || a.tick < s.StopReadyAt {
		return
	}
	// Cooldown is measured from activation: 1s stop, reusable after 6s.
	s.StopUntil = a.tick + a.cfg.StopTicks()
	s.StopReadyAt = a.tick + a.cfg.StopCooldownTicks()
}

func (a *Arena) handleEat(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive {
		return
	}
	s := a.snakes[p.ID]
	if s == nil {
		return
	}
	f := a.foodByID[e.FoodID]
	if f == nil || !f.Alive {
		return
	}
	a.eatRequests++
	// The client asks at the moment its predicted head touches the pellet.
	// Allow for one-way input latency, but never more than a few head widths.
	eatR := a.eatRadius(s, f) + 120
	if dist2(s.Head, f.Pos) <= eatR*eatR {
		if a.consumeFood(s, f) {
			a.eatAccepted++
		}
	}
}

func (a *Arena) handleJoin(e Event) {
	if e.Conn == nil {
		return
	}
	// One active connection per profile. A reconnect (or a second tab) takes
	// over the old session instead of being rejected.
	if e.ProfileID != 0 {
		if oldID, exists := a.activeProfiles[e.ProfileID]; exists && oldID != e.ID {
			if old := a.players[oldID]; old != nil && old.Conn != nil {
				old.Conn.Close()
			}
			delete(a.players, oldID)
			delete(a.snakes, oldID)
		}
		a.activeProfiles[e.ProfileID] = e.ID
	}
	if len(a.players) >= a.cfg.MaxPlayers {
		a.sendFatal(e.Conn, 1, "Arena is full")
		if e.ProfileID != 0 {
			if a.activeProfiles[e.ProfileID] == e.ID {
				delete(a.activeProfiles, e.ProfileID)
			}
		}
		return
	}
	if _, exists := a.players[e.ID]; exists {
		a.sendFatal(e.Conn, 1, "Already connected")
		return
	}
	name := e.Name
	if name == "" {
		name = "Snake"
	}
	skin := e.Skin % SkinCount
	pos, angle, ok := a.safeSpawn(a.cfg.StartMass)
	if !ok {
		pos = Vec2{}
		angle = a.rng.Float64() * 2 * math.Pi
	}
	s := a.newSnake(e.ID, name, skin, false, pos, angle, a.cfg.StartMass)
	p := &Player{
		ID:              e.ID,
		ProfileID:       e.ProfileID,
		Name:            name,
		Skin:            skin,
		Conn:            e.Conn,
		Alive:           true,
		InputAngle:      s.Angle,
		SeenFood:        make(map[uint32]uint64, 512),
		SnapshotOffset:  uint64(e.ID) % uint64(a.snapshotEvery),
		LastRespawnTick: a.tick,
	}
	a.players[e.ID] = p
	a.snakes[e.ID] = s
	a.indexSnake(s)
	a.lastHumanTick = a.tick
	a.joins++

	if !e.Conn.TrySend(a.encodeWelcome(p, s)) {
		a.dropPlayer(e.ID)
		e.Conn.Close()
		return
	}
	// Send one snapshot immediately so the client has something to render.
	if !a.sendSnapshot(p) {
		a.dropPlayer(e.ID)
		e.Conn.Close()
	}
}

func (a *Arena) dropPlayer(id uint32) {
	if p := a.players[id]; p != nil && p.ProfileID != 0 {
		if a.activeProfiles[p.ProfileID] == id {
			delete(a.activeProfiles, p.ProfileID)
		}
	}
	delete(a.players, id)
	delete(a.snakes, id)
}

func (a *Arena) handleLeave(id uint32) {
	a.dropPlayer(id)
}

func (a *Arena) handleInput(e Event) {
	p := a.players[e.ID]
	if p == nil || !p.Alive {
		return
	}
	if e.Seq <= p.LastSeq {
		return
	}
	if math.IsNaN(e.Angle) || math.IsInf(e.Angle, 0) {
		return
	}
	p.LastSeq = e.Seq
	p.InputAngle = normalizeAngle(e.Angle)
	p.InputBoost = e.Boost
}

func (a *Arena) handleRespawn(e Event) {
	p := a.players[e.ID]
	if p == nil || p.Alive {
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
	a.snakes[p.ID] = s
	a.indexSnake(s)
	if !a.sendSnapshot(p) {
		p.Conn.Close()
	}
}

func (a *Arena) safeSpawn(mass float64) (Vec2, float64, bool) {
	radius := radiusForMass(a.cfg, mass)
	queryR := radius + 550
	bestPos := Vec2{}
	bestAngle := a.rng.Float64() * 2 * math.Pi
	bestClearance := -1.0
	for try := 0; try < 48; try++ {
		r := a.arenaRadius * 0.78 * math.Sqrt(a.rng.Float64())
		ang := a.rng.Float64() * 2 * math.Pi
		pos := Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
		entries := a.segGrid.query(pos.X, pos.Y, queryR, a.segScratch)
		if len(entries) == 0 {
			a.segScratch = entries[:0]
			return pos, a.rng.Float64() * 2 * math.Pi, true
		}
		minDist := math.MaxFloat64
		for _, e := range entries {
			if e.Dist < minDist {
				minDist = e.Dist
			}
		}
		a.segScratch = entries[:0]
		if minDist > bestClearance {
			bestClearance = minDist
			bestPos = pos
			bestAngle = a.rng.Float64() * 2 * math.Pi
		}
	}
	// The arena is crowded; take the roomiest spot and rely on spawn ghosting.
	return bestPos, bestAngle, bestClearance >= 0
}

func (a *Arena) spawnBotSnake(b *Bot) {
	mass := a.cfg.StartMass + a.rng.Float64()*120
	pos, angle, ok := a.safeSpawn(mass)
	if !ok {
		pos = a.randomFoodPos()
		angle = a.rng.Float64() * 2 * math.Pi
	}
	s := a.newSnake(b.ID, b.Name, b.Skin, true, pos, angle, mass)
	a.snakes[b.ID] = s
	// Make this body visible to safeSpawn while the rest of the roster spawns.
	a.indexSnake(s)
}

func (a *Arena) indexSnake(s *Snake) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	a.segGrid.insertSegment(s.ID, s.Segments[0], s.Segments[0], true)
	for i := 0; i+1 < n; i++ {
		a.segGrid.insertSegment(s.ID, s.Segments[i], s.Segments[i+1], false)
	}
}

func (a *Arena) updateBots() {
	for id, b := range a.bots {
		s := a.snakes[id]
		if s == nil {
			if a.tick >= b.RespawnAt {
				a.spawnBotSnake(b)
			}
			continue
		}
		switch b.Difficulty {
		case BotSmart:
			a.thinkSmart(b, s)
		case BotPro:
			a.thinkPro(b, s)
		default:
			a.thinkMedium(b, s)
		}
	}
}

func (a *Arena) step() {
	start := time.Now()
	a.tick++
	dt := 1.0 / float64(a.cfg.TickRate)

	a.updateArenaRadius(dt)
	a.foodTarget = a.foodTargetForRadius(a.arenaRadius)
	a.maxFood = a.foodTarget * 2
	if a.maxFood < 500 {
		a.maxFood = 500
	}

	a.updateBots()
	// Do not let bots grow into monsters while the server is empty.
	if len(a.players) == 0 && len(a.bots) > 0 &&
		a.tick-a.lastHumanTick > uint64(a.cfg.TickRate*60) {
		for id := range a.bots {
			delete(a.snakes, id)
		}
		for _, b := range a.bots {
			b.NextThink = 0
			a.spawnBotSnake(b)
		}
		a.lastHumanTick = a.tick
	}

	for id, s := range a.snakes {
		if p, ok := a.players[id]; ok {
			s.TargetAngle = p.InputAngle
			s.Boost = p.InputBoost
		}
		a.moveSnake(s, dt)
	}

	// Boosting leaks mass as food behind the tail.
	for _, s := range a.snakes {
		if s.BoostAccum < 1 {
			continue
		}
		drop := math.Floor(s.BoostAccum)
		s.BoostAccum -= drop
		tail := s.Segments[len(s.Segments)-1]
		jitter := s.Radius(a.cfg) * 0.35
		a.spawnFood(
			Vec2{X: tail.X + (a.rng.Float64()-0.5)*jitter, Y: tail.Y + (a.rng.Float64()-0.5)*jitter},
			drop,
			uint8(s.Skin)%foodColorCount,
			FoodBoost,
		)
	}

	// Rebuild the segment index after movement. Every spine segment is a
	// capsule, matching the thick stroke the client draws.
	a.segGrid.reset()
	for _, s := range a.snakes {
		a.indexSnake(s)
	}

	a.eatFood()

	clear(a.deaths)
	a.detectCollisions()
	a.applyDeaths()

	if a.tick%uint64(a.cfg.TickRate) == 0 {
		a.trimFoodOutsideArena()
	}
	a.fillFoodToTarget()

	if a.tick%uint64(a.cfg.TickRate*60) == 0 {
		a.vacuumFood()
	}
	if a.tick%uint64(a.leaderboardEvery) == 0 {
		a.sendLeaderboard()
	}

	for _, p := range a.players {
		if a.tick%uint64(a.snapshotEvery) == p.SnapshotOffset%uint64(a.snapshotEvery) {
			a.sendSnapshot(p)
		}
	}

	elapsed := time.Since(start)
	ms := float64(elapsed) / float64(time.Millisecond)
	a.updateStats(ms)
	if a.tick%uint64(a.cfg.TickRate*5) == 0 {
		a.logger.Info("arena",
			"players", len(a.players),
			"snakes", len(a.snakes),
			"food", a.foodAlive,
			"tick_ms", math.Round(ms*100)/100,
			"tick", a.tick,
		)
	}
	if ms > float64(a.cfg.TickDuration()/time.Millisecond) {
		a.logger.Warn("tick over budget", "tick_ms", ms, "budget_ms", float64(a.cfg.TickDuration()/time.Millisecond))
	}
}

func (a *Arena) eatFood() {
	for _, s := range a.snakes {
		headR := s.Radius(a.cfg)
		queryR := headR + 8 + headR*0.08 + 2
		items := a.foodGrid.query(s.Head.X, s.Head.Y, queryR, a.foodScratch)
		a.foodScratch = items[:0]
		for _, f := range items {
			if !f.Alive {
				continue
			}
			eatR := a.eatRadius(s, f)
			if dist2(s.Head, f.Pos) <= eatR*eatR {
				a.consumeFood(s, f)
			}
		}
	}
}

func (a *Arena) detectCollisions() {
	headEdges := make(map[uint32][]uint32)
	bodyHits := make(map[uint32][]uint32)
	border := make(map[uint32]bool)

	for _, s := range a.snakes {
		if a.tick < s.ProtectUntil {
			continue
		}
		headR := s.Radius(a.cfg)
		// 80 is the maximum body radius; enough to catch every possible hit.
		items := a.segGrid.query(s.Head.X, s.Head.Y, headR+80+4, a.segScratch)
		a.segScratch = items[:0]
		for _, e := range items {
			if e.SnakeID == s.ID {
				continue
			}
			other := a.snakes[e.SnakeID]
			if other == nil || a.tick < other.ProtectUntil {
				continue
			}
			if e.Dist >= headR+other.Radius(a.cfg) {
				continue
			}
			if e.Head {
				headEdges[s.ID] = append(headEdges[s.ID], e.SnakeID)
			} else {
				bodyHits[s.ID] = append(bodyHits[s.ID], e.SnakeID)
			}
		}
		if math.Hypot(s.Head.X, s.Head.Y)+headR >= a.arenaRadius {
			border[s.ID] = true
		}
	}

	// Head-on contacts form clusters of snakes whose heads touch each other.
	// Every cluster has exactly one winner (heaviest, then lowest ID); every
	// other member loses to that winner, so two worms can never eliminate each
	// other in a clean head-on crash. Contacts with snakes outside the cluster
	// (body or border) still apply to the winner as usual.
	clusterOf := make(map[uint32]int)
	clusterWinner := make(map[uint32]uint32)
	if len(headEdges) > 0 {
		adj := make(map[uint32][]uint32, len(headEdges)*2)
		for s, opps := range headEdges {
			adj[s] = append(adj[s], opps...)
			for _, o := range opps {
				adj[o] = append(adj[o], s)
			}
		}
		visited := make(map[uint32]bool, len(adj))
		var stack []uint32
		clusterIndex := 0
		for start := range adj {
			if visited[start] {
				continue
			}
			stack = stack[:0]
			stack = append(stack, start)
			visited[start] = true
			var members []uint32
			for len(stack) > 0 {
				id := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				members = append(members, id)
				for _, next := range adj[id] {
					if !visited[next] {
						visited[next] = true
						stack = append(stack, next)
					}
				}
			}
			if len(members) < 2 {
				continue
			}
			winner := members[0]
			w := a.snakes[winner]
			for _, id := range members[1:] {
				s := a.snakes[id]
				if s == nil {
					continue
				}
				if w == nil || s.Mass > w.Mass || (s.Mass == w.Mass && s.ID < winner) {
					winner = id
					w = s
				}
			}
			if w == nil {
				continue
			}
			for _, id := range members {
				clusterOf[id] = clusterIndex
				clusterWinner[id] = winner
			}
			clusterIndex++
		}
	}

	for id := range a.snakes {
		cluster, inCluster := clusterOf[id]
		var externalKiller uint32
		hasExternal := false
		for _, opp := range bodyHits[id] {
			if inCluster {
				if c, ok := clusterOf[opp]; ok && c == cluster {
					continue // contact with a member of the same head-on cluster
				}
			}
			externalKiller = opp
			hasExternal = true
			break
		}
		if hasExternal {
			a.deaths[id] = externalKiller
			continue
		}
		if border[id] {
			a.deaths[id] = 0
			continue
		}
		if inCluster {
			if winner := clusterWinner[id]; winner != id {
				a.deaths[id] = winner
			}
		}
	}
}

// trackBestRanks records the best leaderboard position each snake reached.
// snakes must already be sorted by mass and limited to the top 10.
func (a *Arena) trackBestRanks(snakes []*Snake) {
	for i, s := range snakes {
		rank := uint8(i + 1)
		if s.BestRank == 0 || rank < s.BestRank {
			s.BestRank = rank
		}
	}
}

// currentRank returns the snake's position among all currently alive snakes.
func (a *Arena) currentRank(target *Snake) int {
	rank := 1
	for _, s := range a.snakes {
		if s != target && s.Mass > target.Mass {
			rank++
		}
	}
	return rank
}

func (a *Arena) applyDeaths() {
	if len(a.deaths) == 0 {
		return
	}

	killerNames := make(map[uint32]string, len(a.deaths))
	for _, killerID := range a.deaths {
		if killerID == 0 {
			continue
		}
		if k := a.snakes[killerID]; k != nil {
			killerNames[killerID] = k.Name
		}
	}

	// Compute ranks before deleting any snakes, so multi-death ticks still
	// see the full standings.
	deathRanks := make(map[uint32]uint8, len(a.deaths))
	for victimID := range a.deaths {
		s := a.snakes[victimID]
		if s == nil {
			continue
		}
		rank := s.BestRank
		if current := a.currentRank(s); current <= 10 && (rank == 0 || uint8(current) < rank) {
			rank = uint8(current)
		}
		deathRanks[victimID] = rank
	}

	for victimID, killerID := range a.deaths {
		s := a.snakes[victimID]
		if s == nil {
			continue
		}
		score := s.Score()
		a.deathsTotal++
		a.spawnCorpseFood(s)
		delete(a.snakes, victimID)

		// Tell nearby viewers (everyone except the victim, who gets the full
		// Death message) to play the pop animation for this snake.
		popMsg := a.encodeRemoteDeath(victimID)
		for pid, viewer := range a.players {
			if pid == victimID || viewer.Conn == nil {
				continue
			}
			viewer.Conn.TrySend(popMsg)
		}

		if p := a.players[victimID]; p != nil {
			p.Alive = false
			p.DeathScore = score
			p.DeathPos = s.Head
			killerProfileID := uint32(0)
			if killerID != 0 {
				if killerPlayer := a.players[killerID]; killerPlayer != nil {
					killerProfileID = killerPlayer.ProfileID
				}
			}
			best := score
			newRecord := false
			if p.ProfileID != 0 && a.statsSink != nil {
				best, newRecord = a.statsSink.PlayerDied(p.ProfileID, score, killerProfileID)
			}
			if p.Conn != nil {
				msg := a.encodeDeath(victimID, killerID, score, best, newRecord, killerNames[killerID], deathRanks[victimID])
				if !p.Conn.TrySend(msg) {
					p.Conn.Close()
				}
			}
		}
		if b := a.bots[victimID]; b != nil {
			// Quick respawn keeps the roster close to the configured count even
			// in the smaller, denser arena.
			b.RespawnAt = a.tick + uint64(a.cfg.TickRate/2+a.rng.Intn(a.cfg.TickRate))
		}
	}
}

func (a *Arena) spawnCorpseFood(s *Snake) {
	if len(s.Segments) == 0 {
		return
	}
	count := len(s.Segments)
	if count > 220 {
		count = 220
	}
	if count <= 0 {
		return
	}
	step := (len(s.Segments) + count - 1) / count
	if step < 1 {
		step = 1
	}
	// Almost all mass becomes a dense pile along the body. Values are large,
	// so the client renders noticeably bigger pellets than boost crumbs.
	value := s.Mass * 0.85 / float64(count)
	if value < 0.5 {
		value = 0.5
	}
	color := uint8(s.Skin) % foodColorCount
	jitter := s.Radius(a.cfg) * 1.25
	for i := 0; i < len(s.Segments); i += step {
		seg := s.Segments[i]
		ox := (a.rng.Float64() - 0.5) * jitter
		oy := (a.rng.Float64() - 0.5) * jitter
		a.spawnFood(Vec2{X: seg.X + ox, Y: seg.Y + oy}, value, color, FoodCorpse)
	}
}

func (a *Arena) sendLeaderboard() {
	snakes := make([]*Snake, 0, len(a.snakes))
	for _, s := range a.snakes {
		snakes = append(snakes, s)
	}
	sort.SliceStable(snakes, func(i, j int) bool { return snakes[i].Mass > snakes[j].Mass })
	if len(snakes) > 10 {
		snakes = snakes[:10]
	}
	a.trackBestRanks(snakes)
	msg := a.encodeLeaderboard(snakes)
	for _, p := range a.players {
		if p.Conn != nil {
			p.Conn.TrySend(msg)
		}
	}
}

func (a *Arena) sendFatal(conn Conn, code uint8, message string) {
	conn.TrySend(encodeError(code, message))
	conn.Close()
}
