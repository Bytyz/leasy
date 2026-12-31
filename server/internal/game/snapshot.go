package game

import (
	"math"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"leasy/server/internal/protocol"
)

// foodRef is the identity of a known pellet.
type foodRef struct {
	id    uint32
	value uint16
}

// foodSub is what a viewer knows about one food cell.
type foodSub struct {
	foods []foodRef // sorted by pellet ID
}

// knownSnake is what the viewer's client holds for one net ID. Body deltas
// are only valid against the state of the viewer's previous snapshot, so
// seen must be exactly snapCount-1 for anything but a fresh seed.
type knownSnake struct {
	ident    uint32 // identity (name/skin) the client has
	seen     uint32 // viewer snapCount of the last snapshot carrying the snake
	epoch    uint32 // Snake.bodyEpoch the client's trail belongs to
	trailSeq uint64 // last trail point the client has
	level    int8   // LOD level of the last seed (re-seed when moving closer)
	mass     uint32 // last sent mass: mass*10 (remote) or float32 bits (self)
	score    uint32 // last sent self score
	bodyLen  uint32 // last sent body length * 2 (remote)
	hx, hy   uint16 // last sent quantized self head
}

// orbSlot is one entry of the viewer's orb table (see writeOrbs).
type orbSlot struct {
	id    uint32
	used  bool
	seen  uint32
	typ   uint8
	x, y  uint16
	dir   uint16
	speed uint8
}

// mouthSlot is one entry of a mouth table: the viewer's (what the client
// was last sent) or the arena's (the last prepared wire state per slot).
type mouthSlot struct {
	id    uint32
	used  bool
	x, y  uint16
	state uint8
	chew  uint8
}

type mouthChange struct {
	slot int
	wire int
}

// viewerSync holds the per-connection header/orb/leaderboard state that the
// v19 delta encoding is relative to. Reset whenever the client is told to
// reset (first snapshot, or after a snapshot was dropped).
type viewerSync struct {
	valid    bool
	tick     uint32
	ack      uint32
	playR8   int32 // play radius in 1/8 units
	rank     uint16
	total    uint16
	real     uint16
	orbTotal uint16
	orbs     []orbSlot
	mouths   []mouthSlot
	mouthGen uint64 // Arena.mouthGen the mouth table matches; 0 = never
	// Center and radius of the viewer's mouth visibility: the head and view
	// radius of its last live snapshot, kept while dead so the mouth that
	// caught the snake still chews on its screen.
	mouthCenter Vec2
	mouthViewR  float64
	mouthViewOK bool
	lbNames     map[uint16]uint32 // leaderboard names sent: net ID -> ident
	slots       slotTable         // remote record slots (N15)
}

// slotTable maps net IDs to the one-byte record slots of one viewer. A slot
// is bound on the wire (FlagBind) the first time it carries a net ID; when
// all are taken the least recently used one not in the current snapshot is
// rebound. Slot SlotUnbound is never stored.
type slotTable struct {
	net   [protocol.SlotUnbound]uint16
	last  [protocol.SlotUnbound]uint32 // snapCount of the last record using it
	used  [protocol.SlotUnbound]bool
	byNet map[uint16]uint8
}

func (t *slotTable) reset() {
	clear(t.byNet)
	t.used = [protocol.SlotUnbound]bool{}
}

// slotFor returns netID's slot and whether the record must bind it.
func (t *slotTable) slotFor(netID uint16, snap uint32) (uint8, bool) {
	if t.byNet == nil {
		t.byNet = make(map[uint16]uint8, 64)
	}
	if slot, ok := t.byNet[netID]; ok {
		t.last[slot] = snap
		return slot, false
	}
	pick := -1
	for i := range t.used {
		if !t.used[i] {
			pick = i
			break
		}
		if t.last[i] != snap && (pick < 0 || t.last[i] < t.last[pick]) {
			pick = i
		}
	}
	if pick < 0 {
		return protocol.SlotUnbound, true
	}
	if t.used[pick] {
		delete(t.byNet, t.net[pick])
	}
	t.used[pick] = true
	t.net[pick] = netID
	t.last[pick] = snap
	t.byNet[netID] = uint8(pick)
	return uint8(pick), true
}

// orbWire is an orb's quantized state, computed once per tick for all
// viewers (R4: workers used to redo Hypot/Atan2 per viewer).
type orbWire struct {
	orb   *Orb
	x, y  uint16
	dir   uint16
	speed uint8
	arm   uint32 // remaining bomb arming ticks, 0 = armed / not a bomb
}

// mouthWire is a mouth's quantized state, prepared once per snapshot batch.
type mouthWire struct {
	mouth  *Mouth
	slot   int // the mouth's wire slot, the same for every viewer
	x, y   uint16
	state  uint8
	remain uint32
	chew   uint8
}

// snapEncoder holds all scratch state for building snapshots. There is one per
// worker goroutine; nothing in it is shared, which is what lets snapshots be
// encoded in parallel.
type snapEncoder struct {
	cand      []renderSnake
	adds      []*Food
	removes   []uint32
	dropCells []int32
	refs      []foodRef
	deaths    []uint16 // net IDs for the SnapDeaths block
	groups    []foodGroup
	loose     []*Food
	orbs      []int // indices into Arena.orbWire
	orbNew    []int
	orbUpd    []int
	orbGone   []int
	mouthNew  []int
	mouthUpd  []mouthChange
	mouthGone []int
	mouthVis  []bool // per Arena.mouthWire entry: in this viewer's view
	// mouthSince is the viewer's previous snapshot tick: mouths whose phase
	// began later appear in place, others entered the view. After a reset
	// it is the maximum, so everything already there just enters the view.
	mouthSince uint64
	subPool    []*foodSub
	lod        lodScratch
	// visStamp[slot] == visGen marks a snake of Arena.order already tested
	// for the current viewer (a snake can sit in several visGrid cells).
	visStamp []uint32
	visGen   uint32

	sent, bytes, dropped, resyncs, skipped uint64
	// failed collects players whose greet snapshot could not be queued or
	// whose snapshot panicked; they are disconnected on the arena goroutine
	// after the parallel phase.
	failed []*Player
}

type renderSnake struct {
	snake *Snake
	dist  float64 // squared distance from the viewer to the nearest body point
	level int
	seed  *bodyLOD // non-nil: send the full outline seed
	delta int      // otherwise: number of new trail points to send
}

func newSnapEncoder() *snapEncoder {
	return &snapEncoder{
		cand:      make([]renderSnake, 0, 64),
		adds:      make([]*Food, 0, 512),
		removes:   make([]uint32, 0, 512),
		dropCells: make([]int32, 0, 64),
		refs:      make([]foodRef, 0, 64),
		orbs:      make([]int, 0, 32),
	}
}

func (a *Arena) encoderCount() int {
	n := runtime.GOMAXPROCS(0)
	if n < 1 {
		n = 1
	}
	if n > 64 {
		n = 64
	}
	return n
}

// ---- dispatch ----

// backlogger is implemented by connections that can report a full send
// queue (transport.Session). Snapshots for such a viewer are skipped before
// encoding: nothing is committed to its sync state, so the next snapshot is
// still a valid delta instead of a full resync that would be dropped too.
type backlogger interface {
	Backlogged() bool
}

func connBacklogged(c Conn) bool {
	b, ok := c.(backlogger)
	return ok && b.Backlogged()
}

// sendSnapshots encodes and queues snapshots for every player due this tick.
// The world is read-only during this phase, so viewers are split across
// workers; each player is touched by exactly one worker.
func (a *Arena) sendSnapshots() {
	// Refresh the real-player count after this tick's deaths.
	a.aliveHumans = a.aliveHumanCount()
	every := uint64(a.snapshotEvery)
	due := a.dueScratch[:0]
	for _, p := range a.players {
		// Dead players keep their frozen view under the death overlay; the
		// next snapshot they need is sent right after respawn (greetPending).
		if p.Conn == nil {
			continue
		}
		if p.greetPending || (p.Alive && a.tick%every == p.SnapshotOffset%every) {
			due = append(due, p)
		}
	}
	a.dueScratch = due
	a.greetsPending = false
	if len(due) == 0 {
		return
	}
	a.prepareOrbWire()
	a.prepareVisGrid()
	a.foodGrid.sortDirty()
	a.prepareMouthWire()
	const chunk = 16
	workers := (len(due) + chunk - 1) / chunk
	if workers > len(a.encoders) {
		workers = len(a.encoders)
	}
	if workers <= 1 {
		enc := a.encoders[0]
		for _, p := range due {
			a.sendSnapshotGuarded(p, enc)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			enc := a.encoders[w]
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					start := int(next.Add(chunk)) - chunk
					if start >= len(due) {
						return
					}
					end := min(start+chunk, len(due))
					for _, p := range due[start:end] {
						a.sendSnapshotGuarded(p, enc)
					}
				}
			}()
		}
		wg.Wait()
	}
	clear(a.dueScratch)
	a.collectEncoderStats()
}

func (a *Arena) collectEncoderStats() {
	for _, enc := range a.encoders {
		a.snapshotsSent += enc.sent
		a.snapshotBytes += enc.bytes
		a.snapshotsDropped += enc.dropped
		a.snapshotsSkipped += enc.skipped
		a.foodResyncs += enc.resyncs
		enc.sent, enc.bytes, enc.dropped, enc.resyncs, enc.skipped = 0, 0, 0, 0, 0
		for i, p := range enc.failed {
			if conn := p.Conn; conn != nil {
				a.disconnectPlayer(p)
				conn.Close()
			}
			enc.failed[i] = nil
		}
		enc.failed = enc.failed[:0]
	}
}

// sendSnapshot is the single-threaded entry point used outside the snapshot
// phase (tests and tools).
func (a *Arena) sendSnapshot(p *Player) bool {
	if a.orbWireTick != a.tick+1 {
		a.prepareOrbWire()
	}
	// Tests move snakes between calls within a tick: always re-index.
	a.prepareVisGrid()
	a.foodGrid.sortDirty()
	if a.mouthWireTick != a.tick+1 {
		a.prepareMouthWire()
	}
	ok := a.sendSnapshotWith(p, a.encoders[0])
	a.collectEncoderStats()
	return ok
}

// sendSnapshotGuarded confines a panic while building one viewer's snapshot to
// that viewer: they are disconnected (and may resume their snake) while
// everyone else plays on. Snapshot workers only write the viewer's own state
// and enc, so nothing shared is left half-written.
func (a *Arena) sendSnapshotGuarded(p *Player, enc *snapEncoder) {
	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("snapshot panic, disconnecting the viewer",
				"player", p.ID, "tick", a.tick, "panic", r, "stack", string(debug.Stack()))
			enc.failed = append(enc.failed, p)
			// The scratch buffers may be in any state: start with fresh ones.
			fresh := newSnapEncoder()
			fresh.sent, fresh.bytes, fresh.dropped = enc.sent, enc.bytes, enc.dropped
			fresh.resyncs, fresh.skipped = enc.resyncs, enc.skipped
			fresh.failed = enc.failed
			*enc = *fresh
		}
	}()
	a.sendSnapshotWith(p, enc)
}

func (a *Arena) sendSnapshotWith(p *Player, enc *snapEncoder) bool {
	if p.Conn == nil {
		return false
	}
	if connBacklogged(p.Conn) {
		// The frame would be dropped anyway; skip it without touching the
		// sync state (a pending greet is retried next tick).
		enc.skipped++
		return false
	}
	greet := p.greetPending
	p.greetPending = false
	msg := a.encodeSnapshot(p, enc)
	if p.Conn.TrySend(msg) {
		enc.sent++
		enc.bytes += uint64(len(msg))
		return true
	}
	protocol.PutBuffer(msg)
	enc.dropped++
	// The board it may have carried is resent with the next snapshot.
	p.lbDue = p.lbDue || a.lbTop != nil
	if greet {
		enc.failed = append(enc.failed, p)
	}
	// The diffs inside msg were already committed to the viewer's state;
	// resynchronize from scratch next time so the client never keeps ghost
	// pellets, misses new ones or applies a body delta to the wrong base.
	p.needResync = true
	return false
}

// ---- encoding ----

// resetViewer drops everything the client is assumed to know.
func (a *Arena) resetViewer(p *Player, enc *snapEncoder) {
	p.foodSubs.release(enc)
	clear(p.known)
	sy := &p.sync
	sy.orbs = sy.orbs[:0]
	sy.slots.reset()
	// The client drops its leaderboard name cache on reset too.
	clear(sy.lbNames)
	sy.mouths = sy.mouths[:0]
	sy.mouthGen = 0
	sy.valid = true
}

// snapshot timer slots, in wire order.
const (
	timerStop = iota
	timerStopCooldown
	timerBonus
	timerInvis
	timerZoom
	timerAntiZoom
	timerInvert
	timerMagnet
	timerCount
)

func (a *Arena) viewerTimers(self *Snake) (t [timerCount]uint32) {
	if self == nil {
		return
	}
	left := func(until uint64) uint32 {
		if a.tick < until {
			return uint32(until - a.tick)
		}
		return 0
	}
	if a.snakeSlowed(self) {
		t[timerStop] = uint32(self.StopUntil - a.tick + 1)
	}
	t[timerStopCooldown] = left(self.StopReadyAt)
	t[timerBonus] = left(self.SpeedBonusUntil)
	t[timerInvis] = left(self.InvisUntil)
	t[timerZoom] = left(self.ZoomUntil)
	t[timerAntiZoom] = left(self.AntiZoomUntil)
	t[timerInvert] = left(self.InvertUntil)
	t[timerMagnet] = left(self.MagnetUntil)
	return
}

func (a *Arena) encodeSnapshot(p *Player, enc *snapEncoder) []byte {
	self := a.snakes[p.ID]
	alive := p.Alive && self != nil
	p.snapCount++
	sy := &p.sync

	headerFlags := uint8(0)
	if p.needResync || !sy.valid {
		if sy.valid {
			enc.resyncs++
		}
		p.needResync = false
		a.resetViewer(p, enc)
		headerFlags |= protocol.SnapReset | protocol.SnapAbsolute
	}
	reset := headerFlags&protocol.SnapReset != 0

	viewR := a.cfg.ViewRadius
	if self != nil {
		viewR = a.viewRadiusForSnake(self)
	}
	enc.adds = enc.adds[:0]
	enc.removes = enc.removes[:0]
	enc.dropCells = enc.dropCells[:0]
	enc.orbs = enc.orbs[:0]
	enc.cand = enc.cand[:0]
	if alive {
		sy.mouthCenter, sy.mouthViewR, sy.mouthViewOK = self.Head, viewR, true
		// While dead the food diff is left untouched: the client keeps a frozen
		// view under the death overlay and the respawn snapshot fixes it up.
		a.diffFood(p, enc, self.Head, viewR)
		a.selectVisible(p, enc, self, viewR)
		limit := viewR + orbRadius
		limit2 := limit * limit
		for i := range a.orbWire {
			o := a.orbWire[i].orb
			dx, dy := o.Pos.X-self.Head.X, o.Pos.Y-self.Head.Y
			if dx*dx+dy*dy <= limit2 {
				enc.orbs = append(enc.orbs, i)
			}
		}
	}

	tick := uint32(a.tick)
	playR8 := protocol.Q8(a.arenaRadius)
	if reset || playR8 != sy.playR8 {
		headerFlags |= protocol.SnapPlayRadius
	}
	enc.deaths = a.viewerDeaths(p, sy.tick, enc.deaths[:0], reset)
	if len(enc.deaths) > 0 {
		headerFlags |= protocol.SnapDeaths
	}
	if p.lbDue {
		headerFlags |= protocol.SnapLeaderboard
		p.lbDue = false
	}
	timers := a.viewerTimers(self)
	var timerMask uint8
	for i, v := range timers {
		if v > 0 {
			timerMask |= 1 << uint(i)
		}
	}
	if timerMask != 0 {
		headerFlags |= protocol.SnapTimers
	}
	rank := uint16(0)
	if alive {
		rank = self.Rank
	}
	total, real := uint16(a.aliveCount), uint16(a.rankHumans)
	if reset || rank != sy.rank || total != sy.total || real != sy.real {
		headerFlags |= protocol.SnapRanks
	}
	orbTotal := uint16(len(a.orbWire))
	if reset || orbTotal != sy.orbTotal {
		headerFlags |= protocol.SnapOrbTotal
	}

	w := protocol.NewPooled(protocol.MsgSnapshot)
	w.U8(headerFlags)
	if headerFlags&protocol.SnapAbsolute != 0 {
		w.Uvarint(uint64(tick))
		w.Uvarint(uint64(p.LastSeq))
	} else {
		w.Uvarint(uint64(tick - sy.tick))
		w.SignedVarint(int32(p.LastSeq - sy.ack))
	}
	enc.mouthSince = math.MaxUint64
	if !reset {
		enc.mouthSince = uint64(sy.tick)
	}
	sy.tick, sy.ack = tick, p.LastSeq
	if headerFlags&protocol.SnapPlayRadius != 0 {
		if headerFlags&protocol.SnapAbsolute != 0 {
			w.Uvarint(uint64(max(playR8, 0)))
		} else {
			w.SignedVarint(playR8 - sy.playR8)
		}
		sy.playR8 = max(playR8, 0)
	}
	if headerFlags&protocol.SnapTimers != 0 {
		// Remaining time in ticks, only for the set bits, in timer order.
		w.U8(timerMask)
		for _, v := range timers {
			if v > 0 {
				w.Uvarint(uint64(v))
			}
		}
	}
	if headerFlags&protocol.SnapRanks != 0 {
		w.Uvarint(uint64(rank))
		w.Uvarint(uint64(total))
		w.Uvarint(uint64(real))
		sy.rank, sy.total, sy.real = rank, total, real
	}
	if headerFlags&protocol.SnapOrbTotal != 0 {
		w.Uvarint(uint64(orbTotal))
		sy.orbTotal = orbTotal
	}
	if headerFlags&protocol.SnapDeaths != 0 {
		w.Uvarint(uint64(len(enc.deaths)))
		for _, id := range enc.deaths {
			w.U16(id)
		}
	}
	if headerFlags&protocol.SnapLeaderboard != 0 {
		a.writeLeaderboard(w, p)
	}

	count := len(enc.cand)
	if alive {
		count++
	}
	w.Uvarint(uint64(count))
	if alive {
		a.writeSelf(w, p, self)
	}
	for i := range enc.cand {
		a.writeRemote(w, p, &enc.cand[i])
	}

	a.writeFood(w, enc)
	a.writeOrbs(w, p, enc)
	a.writeMouths(w, p, enc)

	// Forget snakes not seen for a while so the map stays small.
	if p.snapCount%64 == 0 {
		for id, k := range p.known {
			if p.snapCount-k.seen > 64 {
				delete(p.known, id)
			}
		}
	}
	return w.B
}

// snakeFlags returns the state bits shared by self and remote records.
func (a *Arena) snakeFlags(s *Snake) uint64 {
	flags := uint64(0)
	if s.Boosting {
		flags |= protocol.FlagBoost
	}
	if a.snakeSlowed(s) {
		flags |= protocol.FlagStopped
	}
	if a.tick < s.SpeedBonusUntil {
		switch s.SpeedBonusKind {
		case orbSpeedBonusKindUp:
			flags |= protocol.FlagSpeedUp
		case orbSpeedBonusKindDown:
			flags |= protocol.FlagSpeedDown
		}
	}
	if a.tick < s.ProtectUntil {
		flags |= protocol.FlagProtected
	}
	if a.tick < s.InvisUntil {
		flags |= protocol.FlagInvisible
	}
	if a.tick < s.InvertUntil {
		flags |= protocol.FlagInverted
	}
	if a.tick < s.MagnetUntil {
		flags |= protocol.FlagMagnet
	}
	if s.EmoteUntil > a.tick {
		flags |= protocol.FlagEmote
	}
	return flags
}
