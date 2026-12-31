package game

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"runtime/debug"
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
	foodSubs   foodWindow
	known      map[uint16]knownSnake
	snapCount  uint32
	needResync bool
	sync       viewerSync
	// greetPending asks the next snapshot phase to send this player a
	// snapshot regardless of its stagger slot (join, resume, respawn). If
	// that one cannot be queued the player is disconnected.
	greetPending bool
	// lbDue asks the player's next snapshot to carry the leaderboard.
	lbDue bool
	// deathMsg is a Death message the full send queue refused; it is
	// retried every tick (S12) and the player is only disconnected if the
	// queue stays full for deathRetrySeconds.
	deathMsg     []byte
	deathMsgTick uint64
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

	// Joins and respawns each run safeSpawn; a reconnect wave (deploy,
	// restart) would otherwise spend seconds of arena time in one tick.
	// At most spawnsPerTick run per tick, the rest wait here in order.
	foodTrimScratch []*Food // trimFoodOutsideArena

	spawnQueue  []Event
	spawnBudget int

	// deathRetries lists players holding an unsent Death message.
	deathRetries []uint32
	// deathLog lists recent deaths for the snapshots' SnapDeaths blocks.
	deathLog []deathLogEntry
	// lbTop is the latest leaderboard, sent inside the snapshots of players
	// with lbDue set (once a second, and right after join/respawn).
	lbTop []lbEntry

	players        map[uint32]*Player
	snakes         map[uint32]*Snake
	bots           map[uint32]*Bot
	botList        []*Bot
	activeProfiles map[uint32]uint32 // profileID -> playerID

	// order is every snake sorted by ID, rebuilt at the start of each tick.
	// Iterating it (instead of the map) makes simulation order deterministic.
	order       []*Snake
	rankScratch []*Snake
	aliveCount  int // alive snakes at the last updateRanks
	aliveHumans int
	rankHumans  int // aliveHumans latched at the last updateRanks
	// ranksDirty requests updateRanks before the next snapshot phase
	// (join/respawn) instead of re-sorting all snakes inside the event.
	ranksDirty bool
	ranksTick  uint64 // tick of the last updateRanks
	// greetsPending is set when some player has greetPending (cheap check
	// for the per-tick leaderboard/snapshot greet path).
	greetsPending bool
	// orbWire is the per-tick quantized orb table shared by snapshot workers.
	orbWire          []orbWire
	orbWireTick      uint64 // tick+1 when orbWire was built
	snapshotsSkipped uint64
	identSeq         uint32
	bodyEpochSeq     uint32
	encoders         []*snapEncoder
	visGrid          visGrid // snake bounding boxes for selectVisible
	foodPosBits      uint8   // low coordinate bits of grouped food adds
	dueScratch       []*Player

	foods    []*Food
	foodByID map[uint32]*Food
	foodGrid *foodGrid
	segGrid  *segGrid
	orbs     []*Orb
	mouths   []*Mouth
	// Ticks when hidden fake-mouth slots become visible again (5..15s pause).
	fakeMouthRespawns []uint64
	deathCauses       map[uint32]uint8
	deathChances      map[uint32]uint8
	nextOrbID         uint32
	nextMouthID       uint32
	mouthWire         []mouthWire
	mouthWireTick     uint64
	// Mouth spawn scratch: snake groups found once per updateMouths call
	// (mouthClustersOK) and the bucketed heads they come from.
	mouthHeads          []mouthHead
	mouthHeadsSorted    []mouthHead
	mouthCellStart      []int
	mouthCellFill       []int
	mouthClusters       []mouthCluster
	mouthHeadCount      int
	mouthClustersOK     bool
	mouthClustersInTick bool
	// mouthWireBySlot[slot] is the mouthWire index of the mouth in that
	// global slot, -1 for a free slot.
	mouthWireBySlot []int32
	// Global mouth wire slots (see prepareMouthWire): owner, last prepared
	// state and the batch stamp of each slot. mouthGen changes whenever a
	// slot's wire state changes; viewers synced at it skip the mouth diff.
	mouthOwners      []*Mouth
	mouthSlots       []mouthSlot
	mouthSeen        []uint64
	mouthStamp       uint64
	mouthGen         uint64
	orbSegScratch    []segEntry
	mouthSegScratch  []segEntry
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

	tick           uint64
	lastHumanTick  uint64
	arenaRadius    float64 // current playable circle, driven by alive snakes
	arenaRadiusVel float64 // units/sec, smoothed toward the target for inertia
	rng            *rand.Rand
	netIDs         *netIDAlloc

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
	tickFactors     tickFactors
	slotRadius      []float64 // Radius by a.order slot, see refreshSlotRadii
	slotRadiusTick  uint64    // tick slotRadius was filled in
	corpseCum       []float64 // spawnCorpseFood scratch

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
		spawnBudget:     spawnsPerTick,
		players:         make(map[uint32]*Player, cfg.MaxPlayers),
		snakes:          make(map[uint32]*Snake, cfg.MaxPlayers+cfg.Bots),
		bots:            make(map[uint32]*Bot, cfg.Bots),
		activeProfiles:  make(map[uint32]uint32, cfg.MaxPlayers),
		foodByID:        make(map[uint32]*Food, 32768),
		foodGrid:        newFoodGrid(400, half),
		visGrid:         newVisGrid(half),
		segGrid:         newSegGrid(300, half),
		rng:             rand.New(rand.NewSource(seed)),
		netIDs:          newNetIDAlloc(seed),
		deaths:          make(map[uint32]uint32, 64),
		deathCauses:     make(map[uint32]uint8, 64),
		deathChances:    make(map[uint32]uint8, 64),
		bombVictims:     make(map[uint32]bool, 16),
		nextOrbID:       1,
		nextMouthID:     1,
		orbSegScratch:   make([]segEntry, 0, 64),
		mouthSegScratch: make([]segEntry, 0, 64),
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
	a.foodPosBits = foodPosBits(a.foodGrid.cellSize, a.quantRadius())
	a.snapshotEvery = cfg.SnapshotEvery()
	a.leaderboardEvery = maxInt(1, cfg.TickRate*rankUpdateSeconds) // UI values refresh every second
	// The arena starts at the radius for the initial bot roster (bots count
	// as snakes for map sizing; human players join later).
	a.arenaRadius = a.arenaRadiusTargetFor(cfg.Bots)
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
	// Arena radius scaling by the total number of snakes on the map (humans
	// and bots). With the default base radius of 16000 the anchors are:
	// 2 snakes -> 1000, 10 -> 2000, 50 -> 4000, 150 -> 8000; above 150 the
	// radius grows linearly to 120% at MaxPlayers (1000).
	arenaMaxRadiusRatio   = 1.2
	arenaRadiusFullSnakes = 150
	arenaGrowRatePerSec   = 1.0 / 60.0  // fraction of configured radius per second
	arenaShrinkRatePerSec = 1.0 / 300.0 // fraction of configured radius per second
	// The wall never closes in faster than this share of base speed, so a
	// snake heading inward always outruns it: 36 units/s at base speed 180
	// (was 1/15, 12 units/s: 1000 -> 150 snakes took ~15 minutes to shrink).
	arenaShrinkMaxSpeedShare = 1.0 / 5.0
	// Time to accelerate from rest to full speed (or brake back to rest):
	// gives the zone a smooth, readable inertia instead of snapping at joins
	// and stops.
	arenaRadiusInertiaSeconds = 2.0
	arenaRadiusStepSeconds    = 1.0 / 60.0
	// For this long after the process starts the zone grows to its target
	// at once (R13.3). Nobody has seen the arena yet, and a restart (deploy)
	// brings the whole online back at once: growing at the normal rate kept
	// them packed in the start-size circle for half a minute.
	arenaWarmupSeconds = 15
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

// aliveSnakeCount returns the number of live snakes including bots:
// removeSnake deletes the map entry, so the map holds live snakes only.
func (a *Arena) aliveSnakeCount() int {
	return len(a.snakes)
}

// arenaRadiusAnchors maps the total number of snakes (humans + bots) to a
// fraction of the configured ArenaRadius. Linear interpolation between the
// anchors gives a smooth map size; below 2 snakes the smallest anchor is used.
var arenaRadiusAnchors = [...]struct {
	snakes int
	ratio  float64
}{
	{2, 1.0 / 16.0},
	{10, 1.0 / 8.0},
	{50, 1.0 / 4.0},
	{150, 1.0 / 2.0},
}

func arenaRadiusRatioForSnakes(snakes int) float64 {
	if snakes <= arenaRadiusAnchors[0].snakes {
		return arenaRadiusAnchors[0].ratio
	}
	for i := 1; i < len(arenaRadiusAnchors); i++ {
		cur := arenaRadiusAnchors[i]
		if snakes <= cur.snakes {
			prev := arenaRadiusAnchors[i-1]
			t := float64(snakes-prev.snakes) / float64(cur.snakes-prev.snakes)
			return prev.ratio + (cur.ratio-prev.ratio)*t
		}
	}
	return arenaRadiusAnchors[len(arenaRadiusAnchors)-1].ratio
}

func (a *Arena) arenaRadiusTargetFor(snakes int) float64 {
	if snakes < 0 {
		snakes = 0
	}
	if snakes <= arenaRadiusFullSnakes {
		return a.cfg.ArenaRadius * arenaRadiusRatioForSnakes(snakes)
	}
	if a.cfg.MaxPlayers <= arenaRadiusFullSnakes {
		return a.cfg.ArenaRadius * arenaRadiusRatioForSnakes(arenaRadiusFullSnakes)
	}
	if snakes > a.cfg.MaxPlayers {
		snakes = a.cfg.MaxPlayers
	}
	fullRatio := arenaRadiusAnchors[len(arenaRadiusAnchors)-1].ratio
	span := a.cfg.MaxPlayers - arenaRadiusFullSnakes
	frac := float64(snakes-arenaRadiusFullSnakes) / float64(span)
	return a.cfg.ArenaRadius * (fullRatio + (arenaMaxRadiusRatio-fullRatio)*frac)
}

// targetArenaRadius scales with the total number of snakes on the map,
// including bots (dead and menu players do not count).
func (a *Arena) targetArenaRadius() float64 {
	return a.arenaRadiusTargetFor(a.aliveSnakeCount())
}

// updateArenaRadius moves the playable circle toward its target. Growth is
// quick, shrinking is slow enough for snakes near the edge to turn inward.
// Speed changes are acceleration-limited with a little inertia, so joins,
// deaths and target changes ease in and out instead of snapping.
func (a *Arena) updateArenaRadius(dt float64) {
	if dt <= 0 {
		return
	}
	if a.snapArenaGrowth() {
		return
	}
	for dt > arenaRadiusStepSeconds {
		a.updateArenaRadiusStep(arenaRadiusStepSeconds)
		dt -= arenaRadiusStepSeconds
	}
	a.updateArenaRadiusStep(dt)
}

func (a *Arena) updateArenaRadiusStep(dt float64) {
	target := a.targetArenaRadius()
	diff := target - a.arenaRadius
	if math.Abs(diff) < 1e-9 {
		a.arenaRadius = target
		a.arenaRadiusVel = 0
		return
	}
	growMax := a.cfg.ArenaRadius * arenaGrowRatePerSec
	shrinkMax := math.Min(a.cfg.ArenaRadius*arenaShrinkRatePerSec, a.cfg.BaseSpeed*arenaShrinkMaxSpeedShare)
	growAccel := growMax / arenaRadiusInertiaSeconds
	shrinkAccel := shrinkMax / arenaRadiusInertiaSeconds

	moveMax, moveAccel := growMax, growAccel
	if diff < 0 {
		moveMax, moveAccel = shrinkMax, shrinkAccel
	}
	// Braking curve: top speed tapers near the target so the zone settles
	// without a hard stop.
	desiredSpeed := math.Min(moveMax, math.Sqrt(2*moveAccel*math.Abs(diff)))
	desiredVel := desiredSpeed
	if diff < 0 {
		desiredVel = -desiredSpeed
	}

	// Inertia: positive motion ramps with growth acceleration, negative
	// motion with shrink acceleration; reversing crosses zero smoothly.
	oldV := a.arenaRadiusVel
	v := approachArenaVelocity(oldV, desiredVel, dt, growAccel, shrinkAccel)

	next := a.arenaRadius + (oldV+v)*0.5*dt
	if (diff > 0 && next >= target) || (diff < 0 && next <= target) {
		a.arenaRadius = target
		a.arenaRadiusVel = 0
		return
	}
	a.arenaRadius = next
	a.arenaRadiusVel = v
}

// snapArenaGrowth sets the zone straight to a larger target during the
// warm-up after start and while a join wave waits in the spawn queue (more
// than spawnsPerTick joins at once). The target then counts the queued
// spawns too, so the wave spawns into a circle already sized for it.
// Shrinking always follows the normal, inertial path. Clients ease the jump
// (RadiusSmoother), and a zone larger than drawn is on the safe side.
func (a *Arena) snapArenaGrowth() bool {
	warmup := a.tick < uint64(arenaWarmupSeconds*a.cfg.TickRate)
	if !warmup && len(a.spawnQueue) == 0 {
		return false
	}
	target := a.arenaRadiusTargetFor(a.aliveSnakeCount() + len(a.spawnQueue))
	if target <= a.arenaRadius {
		return false
	}
	a.arenaRadius = target
	a.arenaRadiusVel = 0
	return true
}

// approachArenaVelocity moves radius velocity toward desiredVel with the
// growth/shrink acceleration limits, splitting a step at zero when inertia
// carries the zone through a reversal.
func approachArenaVelocity(v, desiredVel, dt, growAccel, shrinkAccel float64) float64 {
	if desiredVel > v {
		if v < 0 {
			stop := -v / shrinkAccel
			if stop >= dt {
				return v + shrinkAccel*dt
			}
			dt -= stop
			return math.Min(desiredVel, growAccel*dt)
		}
		return math.Min(desiredVel, v+growAccel*dt)
	}
	if desiredVel < v {
		if v > 0 {
			stop := v / growAccel
			if stop >= dt {
				return v - growAccel*dt
			}
			dt -= stop
			return math.Max(desiredVel, -shrinkAccel*dt)
		}
		return math.Max(desiredVel, v-shrinkAccel*dt)
	}
	return v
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

func (a *Arena) nextBodyEpoch() uint32 {
	a.bodyEpochSeq++
	if a.bodyEpochSeq == 0 {
		a.bodyEpochSeq = 1
	}
	return a.bodyEpochSeq
}

// Run drives the simulation. Ticks are scheduled against absolute deadlines,
// not a time.Ticker: a ticker silently drops ticks when one overruns, which
// slowed the whole game down under load. If the arena falls far behind it
// resynchronizes instead of trying to catch up in a burst.
//
// It returns nil when ctx is done. A panic in a tick leaves the world in an
// unknown state, so it ends the loop and is returned as an error: the caller
// can save its data and close the connections before restarting.
func (a *Arena) Run(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("arena panic at tick %d: %v\n%s", a.tick, r, debug.Stack())
		}
	}()
	period := a.cfg.TickDuration()
	next := time.Now().Add(period)
	timer := time.NewTimer(period)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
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

// spawnsPerTick caps joins plus respawns handled per tick (960/s at 30 Hz).
const spawnsPerTick = 32

// runSpawnQueue refills the spawn budget and handles queued joins and
// respawns in arrival order.
func (a *Arena) runSpawnQueue() {
	a.spawnBudget = spawnsPerTick
	n := 0
	for n < len(a.spawnQueue) && a.spawnBudget > 0 {
		e := a.spawnQueue[n]
		a.spawnQueue[n] = Event{}
		n++
		a.spawnBudget--
		a.handleSpawnEvent(e)
	}
	if n > 0 {
		rest := copy(a.spawnQueue, a.spawnQueue[n:])
		clear(a.spawnQueue[rest:])
		a.spawnQueue = a.spawnQueue[:rest]
	}
}

// cancelQueuedJoin drops a queued join whose connection closed before it
// was handled (conn == nil drops any queued join of id).
func (a *Arena) cancelQueuedJoin(id uint32, conn Conn) {
	q := a.spawnQueue[:0]
	for _, e := range a.spawnQueue {
		if e.Type == EventJoin && e.ID == id && (conn == nil || e.Conn == conn) {
			continue
		}
		q = append(q, e)
	}
	clear(a.spawnQueue[len(q):])
	a.spawnQueue = q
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

func (a *Arena) step() {
	start := time.Now()
	a.runSpawnQueue()
	a.drainEvents()
	a.processLeaves()
	a.retryDeathMessages()
	a.aliveHumans = a.aliveHumanCount()
	tEvents := time.Now()

	a.tick++
	dt := 1.0 / float64(a.cfg.TickRate)

	oldRadius := a.arenaRadius
	a.updateArenaRadius(dt)
	if a.arenaRadius < oldRadius {
		a.trimFoodOutsideArena()
	}
	a.foodTarget = a.foodTargetForRadius(a.arenaRadius, a.aliveHumans)
	a.maxFood = a.foodAmbientCap()
	a.updateSpinTracking()
	a.updateMouths()

	a.rebuildOrder()
	// End inversions before applying this tick's input: a client that already
	// re-anchored its pointer for the end of the debuff sends a post-inversion
	// angle, which must not be mirrored a second time by the expiry re-anchor.
	a.expireControlInversion()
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
			s.TargetAngle = a.steerAngle(s, p.InputAngle)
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
	clear(a.deathCauses)
	clear(a.deathChances)
	clear(a.bombVictims)
	a.detectCollisions()
	a.detectOrbHits()
	a.detectMouthHits()
	a.expireDisconnected()
	a.applyDeaths()
	if a.tick%uint64(a.cfg.TickRate) == 0 {
		a.kickIdle()
	}
	tCollide := time.Now()

	if a.ranksDirty || a.tick%uint64(a.cfg.TickRate*rankUpdateSeconds) == 0 {
		a.updateRanks()
	}
	if a.tick%uint64(a.cfg.TickRate*liveBotScoreEverySeconds) == 0 {
		a.reportLiveBotScores()
	}
	a.sendLeaderboard(a.tick%uint64(a.leaderboardEvery) == 0)
	a.updateViewFactors(dt)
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
