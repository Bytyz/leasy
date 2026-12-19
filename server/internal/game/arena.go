package game

import (
	"context"
	"log/slog"
	"math"
	"math/rand"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type Conn interface {
	TrySend([]byte) bool
	Close()
}

type EventType uint8

const (
	EventJoin EventType = iota
	EventRespawn
	EventEat
	EventStop
	EventEmote
)

type Event struct {
	Type      EventType
	ID        uint32
	ProfileID uint32
	BestScore uint32 // profile best at join time, for "new record" detection
	Name      string
	Skin      uint8
	Conn      Conn
	Input     *InputSlot
	FoodID    uint32
	Emote     uint8
}

// GameResult is a finished game with a profile: a human player, or a bot run
// using the bot's high-bit ID as an ephemeral profile ID for the daily top.
type GameResult struct {
	ProfileID       uint32
	Name            string
	Skin            uint8
	Score           uint32
	KillerProfileID uint32
	KillerName      string
	KillerSkin      uint8
	// Live marks a periodic score update for a still-alive bot: it updates
	// the daily leaderboard without finishing a game or crediting a kill.
	Live bool
}

// PlayerStats receives finished games. RecordGame is called from the arena
// goroutine and must not block (queue the work).
type PlayerStats interface {
	RecordGame(GameResult)
}

type Player struct {
	ID        uint32
	ProfileID uint32
	Name      string
	Skin      uint8
	Conn      Conn // nil while disconnected (grace period)
	Input     *InputSlot
	Alive     bool
	BestScore uint32

	InputAngle float64
	InputBoost bool
	LastSeq    uint32

	SnapshotOffset  uint64
	LastRespawnTick uint64
	DiedAt          uint64
	DisconnectedAt  uint64
	DeathScore      uint32
	DeathPos        Vec2

	eatTokens    float64
	eatRefillAt  uint64
	emoteReadyAt uint64

	// snapshot sync state (touched only by the worker encoding this player)
	foodSubs   map[int32]*foodSub
	known      map[uint32]knownSnake
	snapCount  uint32
	needResync bool
}

type Bot struct {
	// ID is also used as the bot's ephemeral profile ID on the daily
	// leaderboard; its high bit keeps it disjoint from real profile IDs.
	ID             uint32
	Name           string
	Skin           uint8
	Difficulty     BotDifficulty
	NextThink      uint64
	RespawnAt      uint64
	WantAngle      float64
	HasWant        bool
	WantBoost      bool
	BoostLockUntil uint64
	// Super-bot hunt/orbit state: current prey, last orbit direction and
	// whether the orbit side was chosen for this prey.
	TargetID          uint32
	LastTargetID      uint32
	OrbitDir          float64
	HuntUntil         uint64
	HuntCooldownUntil uint64
	// Disabled bots stay in the roster (and keep their identity) while the
	// human count temporarily reduces the desired active bot count.
	Disabled bool
}

// PhaseStats are average milliseconds per tick phase over the last second.
type PhaseStats struct {
	Events    float64 `json:"events"`
	Bots      float64 `json:"bots"`
	Move      float64 `json:"move"`
	Index     float64 `json:"index"`
	Food      float64 `json:"food"`
	Collide   float64 `json:"collide"`
	Snapshots float64 `json:"snapshots"`
}

type Stats struct {
	Players          int        `json:"players"`
	Connected        int        `json:"connected"`
	Snakes           int        `json:"snakes"`
	Orbs             int        `json:"orbs"`
	Food             int        `json:"food"`
	FoodTarget       int        `json:"foodTarget"`
	Tick             uint64     `json:"tick"`
	TickMS           float64    `json:"tickMs"`
	TickAvgMS        float64    `json:"tickAvgMs"`
	TickP95MS        float64    `json:"tickP95Ms"`
	TickP99MS        float64    `json:"tickP99Ms"`
	TickOverBudget   uint64     `json:"tickOverBudget"`
	Phases           PhaseStats `json:"phases"`
	UptimeSeconds    int64      `json:"uptimeSeconds"`
	ArenaRadius      float64    `json:"arenaRadius"`
	Joins            uint64     `json:"joins"`
	Resumes          uint64     `json:"resumes"`
	Deaths           uint64     `json:"deaths"`
	SnapshotsSent    uint64     `json:"snapshotsSent"`
	SnapshotBytes    uint64     `json:"snapshotBytes"`
	SnapshotsDropped uint64     `json:"snapshotsDropped"`
	FoodResyncs      uint64     `json:"foodResyncs"`
	EatRequests      uint64     `json:"eatRequests"`
	EatAccepted      uint64     `json:"eatAccepted"`
	EatRejected      uint64     `json:"eatRejected"`
	EventsDropped    uint64     `json:"eventsDropped"`
	IdleKicks        uint64     `json:"idleKicks"`
}

type leaveReq struct {
	id   uint32
	conn Conn
}

type Arena struct {
	cfg       Config
	logger    *slog.Logger
	events    chan Event
	statsSink PlayerStats

	// Leaves never block: Close() may be called from the arena goroutine
	// itself, which must never wait on its own event queue.
	leaveMu sync.Mutex
	leaves  []leaveReq

	players        map[uint32]*Player
	snakes         map[uint32]*Snake
	bots           map[uint32]*Bot
	botList        []*Bot
	activeProfiles map[uint32]uint32 // profileID -> playerID

	// order is every snake sorted by ID, rebuilt at the start of each tick.
	// Iterating it (instead of the map) makes simulation order deterministic.
	order       []*Snake
	rankScratch []*Snake
	aliveCount  int
	aliveHumans int
	identSeq    uint32
	encoders    []*snapEncoder
	dueScratch  []*Player

	foods            []*Food
	foodByID         map[uint32]*Food
	foodGrid         *foodGrid
	segGrid          *segGrid
	orbs             []*Orb
	nextOrbID        uint32
	orbSegScratch    []segEntry
	orbBlastScratch  []segEntry
	bombVictims      map[uint32]bool
	foodTarget       int
	maxFood          int
	foodAlive        int
	foodEvictCursor  int
	foodTrimAccum    float64
	foodTrimSelected []*Food
	foodExpiry       foodExpiryHeap
	ambientAlive     int
	nextFoodID       uint32

	tick          uint64
	lastHumanTick uint64
	arenaRadius   float64 // current playable circle, driven by alive players
	rng           *rand.Rand

	snapshotEvery    int
	leaderboardEvery int
	startedAt        time.Time

	deaths map[uint32]uint32

	foodScratch     []*Food
	segScratch      []segEntry
	superObstacles  []superObstacle
	superDynamic    []superDynamicObstacle
	superSegScratch []segEntry
	botFoodScratch  []*Food
	botSegScratch   []segEntry
	col             collisionScratch
	deathScratch    deathScratch

	statsMu sync.Mutex
	stats   Stats

	tickRing    [240]float64
	tickRingPos int
	tickRingLen int
	phaseAcc    PhaseStats
	phaseN      int
	phaseAvg    PhaseStats

	joins            uint64
	resumes          uint64
	deathsTotal      uint64
	snapshotsSent    uint64
	snapshotBytes    uint64
	snapshotsDropped uint64
	foodResyncs      uint64
	eatRequests      uint64
	eatAccepted      uint64
	eatRejected      uint64
	idleKicks        uint64
	tickOverBudget   uint64
	eventsDropped    atomic.Uint64
}

func NewArena(cfg Config, logger *slog.Logger) *Arena {
	if logger == nil {
		logger = slog.Default()
	}
	seed := cfg.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	half := cfg.ArenaRadius*arenaMaxRadiusRatio*1.05 + 200
	a := &Arena{
		cfg:             cfg,
		logger:          logger,
		events:          make(chan Event, 16384),
		players:         make(map[uint32]*Player, cfg.MaxPlayers),
		snakes:          make(map[uint32]*Snake, cfg.MaxPlayers+cfg.Bots),
		bots:            make(map[uint32]*Bot, cfg.Bots),
		activeProfiles:  make(map[uint32]uint32, cfg.MaxPlayers),
		foodByID:        make(map[uint32]*Food, 32768),
		foodGrid:        newFoodGrid(400, half),
		segGrid:         newSegGrid(300, half),
		rng:             rand.New(rand.NewSource(seed)),
		deaths:          make(map[uint32]uint32, 64),
		bombVictims:     make(map[uint32]bool, 16),
		nextOrbID:       1,
		orbSegScratch:   make([]segEntry, 0, 64),
		orbBlastScratch: make([]segEntry, 0, 128),
		foodScratch:     make([]*Food, 0, 1024),
		segScratch:      make([]segEntry, 0, 512),
		superObstacles:  make([]superObstacle, 0, 128),
		superDynamic:    make([]superDynamicObstacle, 0, 32),
		superSegScratch: make([]segEntry, 0, 256),
		botFoodScratch:  make([]*Food, 0, 64),
		botSegScratch:   make([]segEntry, 0, 64),
		rankScratch:     make([]*Snake, 0, cfg.MaxPlayers+cfg.Bots),
		col:             newCollisionScratch(),
		deathScratch:    newDeathScratch(),
		startedAt:       time.Now(),
	}
	for i := 0; i < a.encoderCount(); i++ {
		a.encoders = append(a.encoders, newSnapEncoder())
	}
	a.snapshotEvery = cfg.SnapshotEvery()
	a.leaderboardEvery = maxInt(1, cfg.TickRate*rankUpdateSeconds) // UI values refresh every second
	// The arena starts at its minimal (half) radius because fewer than 150
	// players are online; it grows above that as the online count rises.
	a.arenaRadius = cfg.ArenaRadius * arenaMinRadiusRatio
	a.foodTarget = a.foodTargetForRadius(a.arenaRadius, 0)
	a.maxFood = a.foodAmbientCap()

	for a.foodAlive < a.foodTarget {
		if a.spawnFood(a.pickAmbientSpawnPos(), a.randomAmbientFoodValue(), uint8(a.rng.Intn(foodColorCount)), FoodAmbient) == nil {
			break
		}
	}

	regularBots := cfg.Bots - botSuperCount
	if regularBots < 0 {
		regularBots = 0
	}
	var superNames []string
	if cfg.Bots > 0 {
		superNames = a.pickSuperBotNames()
	}
	names := a.botRoster(regularBots, superNames...)
	for i := 0; i < cfg.Bots; i++ {
		name := ""
		if i < botSuperCount {
			name = superNames[i]
		} else {
			name = names[i-botSuperCount]
		}
		id := uint32(0x80000000) + uint32(i)
		b := &Bot{
			ID:         id,
			Name:       name,
			Skin:       uint8(a.rng.Intn(SkinCount)),
			Difficulty: botDifficultyForIndex(i),
		}
		a.bots[id] = b
		a.botList = append(a.botList, b)
		a.spawnBotSnake(b)
	}
	a.updateRanks()
	a.updateStats(0)
	return a
}

const (
	// The HUD place/total and leaderboard values refresh every second instead
	// of every tick.
	rankUpdateSeconds = 1
	// Alive bots publish their current score to the daily top this often.
	liveBotScoreEverySeconds = 5
	// Arena radius scaling: 50% of the configured radius up to 150 online,
	// then linear growth to 120% at MaxPlayers (1000).
	arenaMinRadiusRatio   = 0.5
	arenaMaxRadiusRatio   = 1.2
	arenaRadiusFullOnline = 150
	arenaGrowRatePerSec   = 0.10 // fraction of configured radius per second
	arenaShrinkRatePerSec = 0.01 // fraction of configured radius per second
	// The wall never closes in faster than this share of base speed, so a
	// snake heading inward always outruns it.
	arenaShrinkMaxSpeedShare = 0.4
)

// aliveHumanCount returns the number of active human players (bots and
// players idling in the menu are excluded).
func (a *Arena) aliveHumanCount() int {
	players := 0
	for _, p := range a.players {
		if p.Alive {
			players++
		}
	}
	if players > a.cfg.MaxPlayers {
		players = a.cfg.MaxPlayers
	}
	return players
}

// quantRadius is the coordinate quantization bound. The playable circle can
// grow past the configured base radius (up to 120%), so the wire bound covers
// the largest playable radius.
func (a *Arena) quantRadius() float64 {
	return a.cfg.ArenaRadius * arenaMaxRadiusRatio
}

// targetArenaRadius scales with alive human players: 50% of the configured
// radius up to 150 online, then linearly up to 120% at MaxPlayers. Bots and
// players idling in the menu do not affect it.
func (a *Arena) targetArenaRadius() float64 {
	players := a.aliveHumanCount()
	minRadius := a.cfg.ArenaRadius * arenaMinRadiusRatio
	if players <= arenaRadiusFullOnline {
		return minRadius
	}
	span := a.cfg.MaxPlayers - arenaRadiusFullOnline
	if span <= 0 {
		return a.cfg.ArenaRadius * arenaMaxRadiusRatio
	}
	frac := float64(players-arenaRadiusFullOnline) / float64(span)
	if frac > 1 {
		frac = 1
	}
	return a.cfg.ArenaRadius * (arenaMinRadiusRatio + (arenaMaxRadiusRatio-arenaMinRadiusRatio)*frac)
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
		rate := math.Min(a.cfg.ArenaRadius*arenaShrinkRatePerSec, a.cfg.BaseSpeed*arenaShrinkMaxSpeedShare)
		a.arenaRadius = math.Max(target, a.arenaRadius-rate*dt)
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

func (a *Arena) nextIdent() uint32 {
	a.identSeq++
	return a.identSeq
}

// Run drives the simulation. Ticks are scheduled against absolute deadlines,
// not a time.Ticker: a ticker silently drops ticks when one overruns, which
// slowed the whole game down under load. If the arena falls far behind it
// resynchronizes instead of trying to catch up in a burst.
func (a *Arena) Run(ctx context.Context) {
	period := a.cfg.TickDuration()
	next := time.Now().Add(period)
	timer := time.NewTimer(period)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-a.events:
			a.handleEvent(e)
		case <-timer.C:
			a.step()
			next = next.Add(period)
			now := time.Now()
			if now.Sub(next) > 4*period {
				next = now.Add(period)
			}
			timer.Reset(max(0, next.Sub(now)))
		}
	}
}

// Post queues an event. Eat/stop requests are dropped when the queue is full
// (they are retried by the client); join/respawn wait up to two seconds.
// Must not be called from the arena goroutine.
func (a *Arena) Post(e Event) bool {
	if e.Type == EventEat || e.Type == EventStop || e.Type == EventEmote {
		select {
		case a.events <- e:
			return true
		default:
			a.eventsDropped.Add(1)
			return false
		}
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case a.events <- e:
		return true
	case <-timer.C:
		a.eventsDropped.Add(1)
		if e.Conn != nil {
			e.Conn.Close()
		}
		return false
	}
}

// PostLeave reports that conn (the connection of player id) closed. It never
// blocks and is safe to call from any goroutine, including the arena's own.
// A leave only affects the player if conn is still that player's connection,
// so a stale or duplicate socket can never kick a live session.
func (a *Arena) PostLeave(id uint32, conn Conn) {
	a.leaveMu.Lock()
	a.leaves = append(a.leaves, leaveReq{id: id, conn: conn})
	a.leaveMu.Unlock()
}

func (a *Arena) drainEvents() {
	for n := len(a.events); n > 0; n-- {
		select {
		case e := <-a.events:
			a.handleEvent(e)
		default:
			return
		}
	}
}

func (a *Arena) processLeaves() {
	a.leaveMu.Lock()
	pending := a.leaves
	a.leaves = nil
	a.leaveMu.Unlock()
	for _, l := range pending {
		a.handleLeave(l.id, l.conn)
	}
}

func (a *Arena) Stats() Stats {
	a.statsMu.Lock()
	s := a.stats
	a.statsMu.Unlock()
	s.UptimeSeconds = int64(time.Since(a.startedAt).Seconds())
	s.EventsDropped = a.eventsDropped.Load()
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
		n := copy(buf[:], a.tickRing[:a.tickRingLen])
		sum := 0.0
		for i := 0; i < n; i++ {
			sum += buf[i]
		}
		sort.Float64s(buf[:n])
		avg = sum / float64(n)
		p95 = buf[(n-1)*95/100]
		p99 = buf[(n-1)*99/100]
		if a.phaseN > 0 {
			k := float64(a.phaseN)
			acc := a.phaseAcc
			a.phaseAvg = PhaseStats{
				Events: acc.Events / k, Bots: acc.Bots / k, Move: acc.Move / k, Index: acc.Index / k,
				Food: acc.Food / k, Collide: acc.Collide / k, Snapshots: acc.Snapshots / k,
			}
			a.phaseAcc, a.phaseN = PhaseStats{}, 0
		}
	}
	connected := 0
	for _, p := range a.players {
		if p.Conn != nil {
			connected++
		}
	}

	a.statsMu.Lock()
	a.stats = Stats{
		Players:          len(a.players),
		Connected:        connected,
		Snakes:           len(a.snakes),
		Orbs:             a.aliveOrbCount(),
		Food:             a.foodAlive,
		FoodTarget:       a.foodTarget,
		Tick:             a.tick,
		TickMS:           tickMS,
		TickAvgMS:        avg,
		TickP95MS:        p95,
		TickP99MS:        p99,
		TickOverBudget:   a.tickOverBudget,
		Phases:           a.phaseAvg,
		ArenaRadius:      a.arenaRadius,
		Joins:            a.joins,
		Resumes:          a.resumes,
		Deaths:           a.deathsTotal,
		SnapshotsSent:    a.snapshotsSent,
		SnapshotBytes:    a.snapshotBytes,
		SnapshotsDropped: a.snapshotsDropped,
		FoodResyncs:      a.foodResyncs,
		EatRequests:      a.eatRequests,
		EatAccepted:      a.eatAccepted,
		EatRejected:      a.eatRejected,
		IdleKicks:        a.idleKicks,
	}
	a.statsMu.Unlock()
}

// rebuildOrder refreshes the ID-sorted snake list and every snake's slot.
func (a *Arena) rebuildOrder() {
	a.order = a.order[:0]
	for _, s := range a.snakes {
		a.order = append(a.order, s)
	}
	slices.SortFunc(a.order, func(x, y *Snake) int {
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	for i, s := range a.order {
		s.slot = int32(i)
		s.removed = false
	}
}

// updateRanks assigns each alive snake its 1-based place by mass among all
// alive snakes (humans + bots) for the HUD rank and snapshot header.
func (a *Arena) updateRanks() {
	a.rankScratch = a.rankScratch[:0]
	for _, s := range a.order {
		if s.removed || a.snakes[s.ID] != s {
			s.Rank = 0
			continue
		}
		a.rankScratch = append(a.rankScratch, s)
	}
	slices.SortStableFunc(a.rankScratch, func(x, y *Snake) int {
		switch {
		case x.Mass > y.Mass:
			return -1
		case x.Mass < y.Mass:
			return 1
		}
		return 0
	})
	for i, s := range a.rankScratch {
		s.Rank = uint16(i + 1)
	}
	a.aliveCount = len(a.rankScratch)
}

// addSnake registers a new snake mid-tick: it becomes visible to lookups,
// the spatial index and the current order immediately.
func (a *Arena) addSnake(s *Snake) {
	a.snakes[s.ID] = s
	s.removed = false
	s.slot = int32(len(a.order))
	a.order = append(a.order, s)
	a.indexSnake(s)
}

// removeSnake deletes a snake; stale order/grid entries are skipped until the
// next rebuild.
func (a *Arena) removeSnake(id uint32) {
	if s := a.snakes[id]; s != nil {
		s.removed = true
		delete(a.snakes, id)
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
		minDist := math.MaxFloat64
		for _, e := range entries {
			if a.snakes[e.SnakeID] == nil {
				continue // stale entry of a snake removed this tick
			}
			if e.Dist < minDist {
				minDist = e.Dist
			}
		}
		a.segScratch = entries[:0]
		if minDist == math.MaxFloat64 {
			return pos, a.rng.Float64() * 2 * math.Pi, true
		}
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
	// All bots (regular and super) start in the same 30..100 mass range.
	mass := a.cfg.StartMass
	if mass < 100 {
		mass += a.rng.Float64() * (100 - mass)
	}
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

func (a *Arena) indexSnake(s *Snake) {
	n := len(s.Segments)
	if n == 0 {
		return
	}
	a.segGrid.insertSegment(s.ID, s.slot, s.Segments[0], s.Segments[0], true)
	lo, hi := s.Segments[0], s.Segments[0]
	for i := 0; i+1 < n; i++ {
		a.segGrid.insertSegment(s.ID, s.slot, s.Segments[i], s.Segments[i+1], false)
		q := s.Segments[i+1]
		lo.X, lo.Y = math.Min(lo.X, q.X), math.Min(lo.Y, q.Y)
		hi.X, hi.Y = math.Max(hi.X, q.X), math.Max(hi.Y, q.Y)
	}
	s.bbMin, s.bbMax = lo, hi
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
	humans := a.aliveHumanCount()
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

// applyInputs copies each connected player's latest steering into the player.
func (a *Arena) applyInputs() {
	for _, p := range a.players {
		if p.Input == nil || !p.Alive || p.Conn == nil {
			continue
		}
		seq, angle, boost := p.Input.Load()
		if seq == 0 || seq <= p.LastSeq {
			continue
		}
		p.LastSeq = seq
		p.InputAngle = angle
		p.InputBoost = boost
	}
}

func (a *Arena) step() {
	start := time.Now()
	a.drainEvents()
	a.processLeaves()
	tEvents := time.Now()

	a.tick++
	dt := 1.0 / float64(a.cfg.TickRate)

	oldRadius := a.arenaRadius
	a.updateArenaRadius(dt)
	if a.arenaRadius < oldRadius {
		a.trimFoodOutsideArena()
	}
	a.foodTarget = a.foodTargetForRadius(a.arenaRadius, a.aliveHumanCount())
	a.maxFood = a.foodAmbientCap()

	a.rebuildOrder()
	a.applyInputs()

	a.updateBots()
	// Do not let bots grow into monsters while the server is empty.
	if len(a.players) == 0 && a.activeBotCount() > 0 &&
		a.tick-a.lastHumanTick > uint64(a.cfg.TickRate*60) {
		for id := range a.bots {
			a.removeSnake(id)
		}
		for _, b := range a.botList {
			if b.Disabled {
				continue
			}
			b.NextThink = 0
			a.spawnBotSnake(b)
		}
		a.lastHumanTick = a.tick
	}
	tBots := time.Now()

	for _, s := range a.order {
		if s.removed {
			continue
		}
		if p, ok := a.players[s.ID]; ok {
			s.TargetAngle = p.InputAngle
			s.Boost = p.InputBoost && p.Conn != nil
		}
		a.moveSnake(s, dt)
	}

	// Boost crumbs: fixed count per second, random 1..5 displayed units each.
	for _, s := range a.order {
		if s.removed {
			continue
		}
		a.spawnBoostCrumbs(s, dt)
	}
	tMove := time.Now()

	// Rebuild the segment index after movement. Every spine segment is a
	// capsule, matching the thick stroke the client draws.
	a.rebuildOrder()
	a.segGrid.reset()
	for _, s := range a.order {
		a.indexSnake(s)
	}
	a.updateOrbs(dt)
	tIndex := time.Now()

	a.eatFood()
	a.expireFoods()
	a.trimExcessFood(dt)
	a.fillFoodToTarget()
	tFood := time.Now()

	clear(a.deaths)
	clear(a.bombVictims)
	a.detectCollisions()
	a.detectOrbHits()
	a.expireDisconnected()
	a.applyDeaths()
	if a.tick%uint64(a.cfg.TickRate) == 0 {
		a.kickIdle()
	}
	tCollide := time.Now()

	if a.tick%uint64(a.cfg.TickRate*rankUpdateSeconds) == 0 {
		a.updateRanks()
	}
	if a.tick%uint64(a.cfg.TickRate*liveBotScoreEverySeconds) == 0 {
		a.reportLiveBotScores()
	}
	if a.tick%uint64(a.leaderboardEvery) == 0 {
		a.sendLeaderboard()
	}
	a.sendSnapshots()
	end := time.Now()

	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	a.phaseAcc.Events += ms(tEvents.Sub(start))
	a.phaseAcc.Bots += ms(tBots.Sub(tEvents))
	a.phaseAcc.Move += ms(tMove.Sub(tBots))
	a.phaseAcc.Index += ms(tIndex.Sub(tMove))
	a.phaseAcc.Food += ms(tFood.Sub(tIndex))
	a.phaseAcc.Collide += ms(tCollide.Sub(tFood))
	a.phaseAcc.Snapshots += ms(end.Sub(tCollide))
	a.phaseN++

	total := ms(end.Sub(start))
	budget := ms(a.cfg.TickDuration())
	if total > budget {
		a.tickOverBudget++
	}
	a.updateStats(total)
	if a.tick%uint64(a.cfg.TickRate*5) == 0 {
		a.logger.Info("arena",
			"players", len(a.players),
			"snakes", len(a.snakes),
			"food", a.foodAlive,
			"tick_ms", math.Round(total*100)/100,
			"tick", a.tick,
		)
	}
	if total > budget {
		a.logger.Warn("tick over budget", "tick_ms", total, "budget_ms", budget)
	}
}

func (a *Arena) eatFood() {
	for _, s := range a.order {
		if s.removed {
			continue
		}
		headR := s.Radius(a.cfg)
		// Query radius must cover the largest possible pellet (25) so large
		// corpse chunks inside eat reach are never skipped by the grid query.
		queryR := headR + 25 + headR*0.08 + 2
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

func (a *Arena) sendLeaderboard() {
	snakes := a.deathScratch.board[:0]
	for _, s := range a.order {
		if !s.removed {
			snakes = append(snakes, s)
		}
	}
	slices.SortStableFunc(snakes, func(x, y *Snake) int {
		switch {
		case x.Mass > y.Mass:
			return -1
		case x.Mass < y.Mass:
			return 1
		}
		return 0
	})
	if len(snakes) > 10 {
		snakes = snakes[:10]
	}
	a.trackBestRanks(snakes)
	msg := a.encodeLeaderboard(snakes)
	clear(snakes)
	a.deathScratch.board = snakes[:0]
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
