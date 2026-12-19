package game

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"leasy/server/internal/protocol"
)

// orbVelocityWire compresses an orb's velocity into a quantized direction
// (u16 angle) and speed (u8 fraction of orbSpeedMax) so clients can draw the
// orb at its current server position between 10 Hz snapshots. Without this
// the visual orb lags behind the authoritative collision position.
func orbVelocityWire(o *Orb) (uint16, uint8) {
	speed := math.Hypot(o.Vel.X, o.Vel.Y)
	if speed <= 1e-6 {
		return 0, 0
	}
	q := int(math.Round(math.Min(1, speed/orbSpeedMax) * 255))
	if q < 0 {
		q = 0
	} else if q > 255 {
		q = 255
	}
	if q == 0 {
		return 0, 0
	}
	return protocol.QuantizeAngle(math.Atan2(o.Vel.Y, o.Vel.X)), uint8(q)
}

// ---- per-viewer sync state ----

// foodRef is the identity and wire value of a known pellet.
type foodRef struct {
	id    uint32
	value uint16
}

// foodSub is what a viewer knows about one food cell.
type foodSub struct {
	version uint32
	seen    uint32    // viewer snapshot counter when the cell was last in view
	foods   []foodRef // sorted by pellet ID
}

// knownSnake records which identity (name/skin) of a snake ID the viewer has.
type knownSnake struct {
	ident uint32
	seen  uint32
}

// snapEncoder holds all scratch state for building snapshots. There is one per
// worker goroutine; nothing in it is shared, which is what lets snapshots be
// encoded in parallel.
type snapEncoder struct {
	cand    []renderSnake
	pellets []*Food
	adds    []*Food
	removes []uint32
	updates []foodRef
	refs    []foodRef
	orbs    []*Orb
	lod     lodScratch

	sent, bytes, dropped, resyncs uint64
}

type renderSnake struct {
	snake *Snake
	dist  float64 // squared distance from the viewer to the nearest body point
	level int
	pts   []uint16
}

func newSnapEncoder() *snapEncoder {
	return &snapEncoder{
		cand:    make([]renderSnake, 0, 64),
		pellets: make([]*Food, 0, 256),
		adds:    make([]*Food, 0, 512),
		removes: make([]uint32, 0, 512),
		updates: make([]foodRef, 0, 64),
		refs:    make([]foodRef, 0, 64),
		orbs:    make([]*Orb, 0, 32),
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

// sendSnapshots encodes and queues snapshots for every player due this tick.
// The world is read-only during this phase, so viewers are split across
// workers; each player is touched by exactly one worker.
func (a *Arena) sendSnapshots() {
	// Refresh the real-player count once per tick for all viewers' snapshots.
	a.aliveHumans = a.aliveHumanCount()
	every := uint64(a.snapshotEvery)
	due := a.dueScratch[:0]
	for _, p := range a.players {
		// Dead players keep their frozen view under the death overlay; the
		// next snapshot they need is sent immediately on respawn.
		if p.Conn != nil && p.Alive && a.tick%every == p.SnapshotOffset%every {
			due = append(due, p)
		}
	}
	a.dueScratch = due
	if len(due) == 0 {
		return
	}
	const chunk = 16
	workers := (len(due) + chunk - 1) / chunk
	if workers > len(a.encoders) {
		workers = len(a.encoders)
	}
	if workers <= 1 {
		enc := a.encoders[0]
		for _, p := range due {
			a.sendSnapshotWith(p, enc)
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
						a.sendSnapshotWith(p, enc)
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
		a.foodResyncs += enc.resyncs
		enc.sent, enc.bytes, enc.dropped, enc.resyncs = 0, 0, 0, 0
	}
}

// sendSnapshot is the single-threaded entry point used outside the snapshot
// phase (join, respawn, resume).
func (a *Arena) sendSnapshot(p *Player) bool {
	ok := a.sendSnapshotWith(p, a.encoders[0])
	a.collectEncoderStats()
	return ok
}

func (a *Arena) sendSnapshotWith(p *Player, enc *snapEncoder) bool {
	if p.Conn == nil {
		return false
	}
	msg := a.encodeSnapshot(p, enc)
	if p.Conn.TrySend(msg) {
		enc.sent++
		enc.bytes += uint64(len(msg))
		return true
	}
	protocol.PutBuffer(msg)
	enc.dropped++
	// The food diff and identity cache inside msg were already committed to
	// the viewer's state; resynchronize from scratch next time so the client
	// never keeps ghost pellets or misses new ones.
	p.needResync = true
	return false
}

// ---- encoding ----

func (a *Arena) encodeSnapshot(p *Player, enc *snapEncoder) []byte {
	radius := a.quantRadius()
	self := a.snakes[p.ID]
	alive := p.Alive && self != nil
	p.snapCount++

	headerFlags := uint8(0)
	if p.needResync {
		p.needResync = false
		headerFlags |= protocol.SnapFoodReset
		clear(p.foodSubs)
		clear(p.known)
		enc.resyncs++
	}

	var stopRemaining, stopCooldown, bonusRemaining, invisRemaining, zoomRemaining, antiZoomRemaining, invertRemaining, magnetRemaining float64
	if self != nil {
		if a.snakeSlowed(self) {
			stopRemaining = float64(self.StopUntil-a.tick+1) / float64(a.cfg.TickRate)
		}
		if self.StopReadyAt > a.tick {
			stopCooldown = float64(self.StopReadyAt-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.SpeedBonusUntil {
			bonusRemaining = float64(self.SpeedBonusUntil-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.InvisUntil {
			invisRemaining = float64(self.InvisUntil-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.ZoomUntil {
			zoomRemaining = float64(self.ZoomUntil-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.AntiZoomUntil {
			antiZoomRemaining = float64(self.AntiZoomUntil-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.InvertUntil {
			invertRemaining = float64(self.InvertUntil-a.tick) / float64(a.cfg.TickRate)
		}
		if a.tick < self.MagnetUntil {
			magnetRemaining = float64(self.MagnetUntil-a.tick) / float64(a.cfg.TickRate)
		}
	}

	viewR := a.cfg.ViewRadius
	if self != nil {
		viewR = a.viewRadiusForSnake(self)
	}
	enc.adds = enc.adds[:0]
	enc.removes = enc.removes[:0]
	enc.updates = enc.updates[:0]
	enc.orbs = enc.orbs[:0]
	enc.cand = enc.cand[:0]
	if alive {
		// While dead the food diff is left untouched: the client keeps a frozen
		// view under the death overlay and the respawn snapshot fixes it up.
		a.diffFood(p, enc, self.Head, viewR)
		a.selectVisible(p, enc, self, viewR)
	}

	w := protocol.NewPooled(protocol.MsgSnapshot)
	w.U32(uint32(a.tick))
	w.U32(p.LastSeq)
	w.F32(float32(a.arenaRadius))
	// Compact timer header: bitmask of non-zero timers + f32 only for set bits
	// in this fixed order (lossless, typically saves ~31 bytes per snapshot).
	timers := [8]float32{
		float32(stopRemaining),
		float32(stopCooldown),
		float32(bonusRemaining),
		float32(invisRemaining),
		float32(zoomRemaining),
		float32(antiZoomRemaining),
		float32(invertRemaining),
		float32(magnetRemaining),
	}
	var timerMask uint8
	for i, v := range timers {
		if v > 0 {
			timerMask |= 1 << uint(i)
		}
	}
	w.U8(timerMask)
	for i, v := range timers {
		if timerMask&(1<<uint(i)) != 0 {
			w.F32(v)
		}
	}
	rank := uint16(0)
	if alive && self != nil {
		rank = self.Rank
	}
	w.U16(rank)
	w.U16(uint16(a.aliveCount))
	w.U16(uint16(a.aliveHumans))
	w.U8(headerFlags)
	count := len(enc.cand)
	if alive {
		count++
	}
	w.U16(uint16(count))
	if alive {
		a.writeSnake(w, p, self, nil)
	}
	for i := range enc.cand {
		a.writeSnake(w, p, enc.cand[i].snake, enc.cand[i].pts)
	}

	// Sort by food ID so adds/removes can use small delta-varint IDs; order
	// within each list is irrelevant to the client.
	slices.SortFunc(enc.adds, func(x, y *Food) int {
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	w.U16(uint16(len(enc.adds)))
	prevFoodID := uint32(0)
	for _, f := range enc.adds {
		w.Uvarint(uint64(f.ID - prevFoodID))
		prevFoodID = f.ID
		w.U16(protocol.Quantize(f.Pos.X, radius))
		w.U16(protocol.Quantize(f.Pos.Y, radius))
		// color (6 bits, max 39) + kind (2 bits) packed into one byte.
		w.U8(((uint8(f.Kind) & 0x03) << 6) | (f.Color & 0x3f))
		w.Uvarint(uint64(foodWireValue(f.Value)))
	}
	slices.Sort(enc.removes)
	w.U16(uint16(len(enc.removes)))
	prevFoodID = 0
	for _, id := range enc.removes {
		w.Uvarint(uint64(id - prevFoodID))
		prevFoodID = id
	}
	w.U16(uint16(len(enc.updates)))
	for _, u := range enc.updates {
		w.U32(u.id)
		w.U16(u.value)
	}

	if alive && self != nil {
		limit := viewR + orbRadius
		limit2 := limit * limit
		for _, o := range a.orbs {
			if o == nil || !o.Alive {
				continue
			}
			dx, dy := o.Pos.X-self.Head.X, o.Pos.Y-self.Head.Y
			if dx*dx+dy*dy <= limit2 {
				enc.orbs = append(enc.orbs, o)
			}
		}
	}
	w.U16(uint16(len(enc.orbs)))
	for _, o := range enc.orbs {
		w.U32(o.ID)
		w.U16(protocol.Quantize(o.Pos.X, radius))
		w.U16(protocol.Quantize(o.Pos.Y, radius))
		w.U8(o.Type)
		dir, speed := orbVelocityWire(o)
		w.U16(dir)
		w.U8(speed)
	}
	w.U16(uint16(a.aliveOrbCount()))

	// Forget identities of snakes not seen for a while so the map stays small.
	if p.snapCount%64 == 0 {
		for id, k := range p.known {
			if p.snapCount-k.seen > 64 {
				delete(p.known, id)
			}
		}
	}
	return w.B
}

func (a *Arena) writeSnake(w *protocol.Writer, p *Player, s *Snake, pts []uint16) {
	radius := a.quantRadius()
	flags := uint16(0)
	if s.Boosting {
		flags |= protocol.FlagBoost
	}
	isSelf := s.ID == p.ID
	if isSelf {
		flags |= protocol.FlagSelf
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
	if s.EmoteUntil > a.tick {
		flags |= protocol.FlagEmote
	}
	k, ok := p.known[s.ID]
	if !ok || k.ident != s.ident {
		flags |= protocol.FlagIdentity
	}
	p.known[s.ID] = knownSnake{ident: s.ident, seen: p.snapCount}

	w.U32(s.ID)
	w.U16(flags)
	if flags&protocol.FlagIdentity != 0 {
		w.U8(s.Skin)
		w.Str(s.Name)
	}
	if flags&protocol.FlagEmote != 0 {
		w.U8(s.Emote)
	}
	w.F32(float32(s.Mass))
	hx := protocol.Quantize(s.Head.X, radius)
	hy := protocol.Quantize(s.Head.Y, radius)
	w.U16(hx)
	w.U16(hy)
	w.U16(protocol.QuantizeAngle(s.Angle))
	if isSelf {
		w.Uvarint(0) // own body is predicted by the client
		return
	}
	pointCount := len(pts) / 2
	w.Uvarint(uint64(pointCount))
	// Delta-varint body points, starting from the already-sent quantized head.
	prevX, prevY := int32(hx), int32(hy)
	for i := 0; i < len(pts); i += 2 {
		px, py := int32(pts[i]), int32(pts[i+1])
		w.SignedVarint(px - prevX)
		w.SignedVarint(py - prevY)
		prevX, prevY = px, py
	}
}

// selectVisible fills enc.cand with remote snakes for this viewer. Instead of
// a hard "closest N" cut (which hid long bodies crossing the screen and caused
// deaths against invisible snakes), every snake within DangerRadius is always
// sent; farther ones are added by distance until the byte budget or the cap.
func (a *Arena) selectVisible(p *Player, enc *snapEncoder, self *Snake, viewR float64) {
	// Broad phase on per-snake bounding boxes (one cheap test per snake),
	// then the exact nearest body point only for snakes that can be in view.
	hx, hy := self.Head.X, self.Head.Y
	r := viewR + 90
	r2 := r * r
	for _, s := range a.order {
		if s == self || s.removed {
			continue
		}
		nx := clamp(hx, s.bbMin.X, s.bbMax.X) - hx
		ny := clamp(hy, s.bbMin.Y, s.bbMax.Y) - hy
		if nx*nx+ny*ny > r2 {
			continue
		}
		best := math.MaxFloat64
		for _, q := range s.Segments {
			dx, dy := q.X-hx, q.Y-hy
			if d := dx*dx + dy*dy; d < best {
				best = d
			}
		}
		if best <= r2 {
			enc.cand = append(enc.cand, renderSnake{snake: s, dist: best})
		}
	}
	slices.SortFunc(enc.cand, func(x, y renderSnake) int {
		switch {
		case x.dist < y.dist:
			return -1
		case x.dist > y.dist:
			return 1
		}
		return int(x.snake.ID) - int(y.snake.ID)
	})

	danger := a.cfg.DangerRadius + self.Radius(a.cfg)
	danger2 := danger * danger
	budget := a.cfg.SnapshotBudget
	kept := enc.cand[:0]
	for _, c := range enc.cand {
		if len(kept) >= a.cfg.MaxVisibleSnakes && c.dist >= danger2 {
			break
		}
		level := lodLevelForDist(c.dist)
		pts := a.bodyPoints(c.snake, level, &enc.lod)
		cost := 20 + len(pts)*2
		if budget-cost < 0 && c.dist >= danger2 {
			// Over budget: farther snakes are dropped, but try the coarsest
			// outline before giving up on this one.
			if level < lodLevels-1 {
				pts = a.bodyPoints(c.snake, lodLevels-1, &enc.lod)
				cost = 20 + len(pts)*2
			}
			if budget-cost < 0 {
				break
			}
		}
		budget -= cost
		c.level = level
		c.pts = pts
		kept = append(kept, c)
	}
	enc.cand = kept
}

// diffFood brings the viewer's pellet set up to date cell by cell. Cells whose
// version did not change since the viewer last saw them cost one map lookup;
// only changed or newly visible cells are diffed.
func (a *Arena) diffFood(p *Player, enc *snapEncoder, head Vec2, viewR float64) {
	g := a.foodGrid
	x0, x1, y0, y1 := g.span(head.X, head.Y, viewR, 0)
	cnt := p.snapCount
	for cy := y0; cy <= y1; cy++ {
		for cx := x0; cx <= x1; cx++ {
			if !g.cellTouchesCircle(cx, cy, head.X, head.Y, viewR) {
				continue
			}
			idx := int32(cy*g.n + cx)
			cell := &g.cells[idx]
			sub := p.foodSubs[idx]
			if sub == nil {
				sub = &foodSub{version: cell.version}
				p.foodSubs[idx] = sub
				for _, f := range cell.foods {
					enc.adds = append(enc.adds, f)
					sub.foods = append(sub.foods, foodRef{id: f.ID, value: foodWireValue(f.Value)})
				}
				slices.SortFunc(sub.foods, func(x, y foodRef) int {
					switch {
					case x.id < y.id:
						return -1
					case x.id > y.id:
						return 1
					}
					return 0
				})
			} else if sub.version != cell.version {
				a.diffCell(enc, sub, cell)
				sub.version = cell.version
			}
			sub.seen = cnt
		}
	}
	for idx, sub := range p.foodSubs {
		if sub.seen != cnt {
			for _, ref := range sub.foods {
				enc.removes = append(enc.removes, ref.id)
			}
			delete(p.foodSubs, idx)
		}
	}
}

func (a *Arena) diffCell(enc *snapEncoder, sub *foodSub, cell *foodCell) {
	cur := append(enc.pellets[:0], cell.foods...)
	slices.SortFunc(cur, func(x, y *Food) int {
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	old := sub.foods
	refs := enc.refs[:0]
	i, j := 0, 0
	for i < len(old) || j < len(cur) {
		switch {
		case j >= len(cur) || (i < len(old) && old[i].id < cur[j].ID):
			enc.removes = append(enc.removes, old[i].id)
			i++
		case i >= len(old) || cur[j].ID < old[i].id:
			enc.adds = append(enc.adds, cur[j])
			refs = append(refs, foodRef{id: cur[j].ID, value: foodWireValue(cur[j].Value)})
			j++
		default:
			value := foodWireValue(cur[j].Value)
			if value != old[i].value {
				enc.updates = append(enc.updates, foodRef{id: cur[j].ID, value: value})
			}
			refs = append(refs, foodRef{id: cur[j].ID, value: value})
			i++
			j++
		}
	}
	sub.foods = append(sub.foods[:0], refs...)
	enc.refs = refs[:0]
	clear(cur)
	enc.pellets = cur[:0]
}

// ---- other messages ----

func (a *Arena) encodeWelcome(p *Player, s *Snake) []byte {
	w := protocol.NewCap(protocol.MsgWelcome, 512)
	w.U32(p.ID)
	w.U32(uint32(a.tick))
	w.U8(uint8(a.cfg.TickRate))
	w.U8(uint8(a.cfg.SnapshotRate))
	w.U8(p.Skin)
	w.Str(p.Name)
	w.F32(float32(a.quantRadius()))
	w.F32(float32(a.cfg.StartMass))
	w.F32(float32(a.cfg.MinBoostMass))
	w.F32(float32(a.cfg.BaseSpeed))
	w.F32(float32(a.cfg.BoostSpeed))
	w.F32(float32(a.cfg.TurnRate))
	w.F32(float32(a.cfg.BoostDrain))
	w.F32(float32(a.cfg.RadiusBase))
	w.F32(float32(a.cfg.RadiusScale))
	w.F32(float32(a.cfg.SpacingFactor))
	w.F32(float32(a.cfg.SegmentsPerMass))
	w.U16(uint16(a.cfg.BaseSegments))
	w.U16(uint16(a.cfg.MaxSegments))
	// Current playable circle radius (the field above is the full radius used
	// for coordinate quantization).
	w.F32(float32(a.arenaRadius))
	w.U8(protocol.ProtocolVersion)
	return w.B
}

func (a *Arena) encodeOrbBoom(center Vec2, radius float64) []byte {
	w := protocol.NewCap(protocol.MsgOrbBoom, 16)
	w.F32(float32(center.X))
	w.F32(float32(center.Y))
	w.F32(float32(radius))
	return w.B
}

func (a *Arena) encodeLeaderboard(snakes []*Snake) []byte {
	w := protocol.NewCap(protocol.MsgLeaderboard, 1024)
	w.U8(uint8(len(snakes)))
	for _, s := range snakes {
		w.U32(s.ID)
		w.U32(s.Score())
		w.U16(protocol.Quantize(s.Head.X, a.quantRadius()))
		w.U16(protocol.Quantize(s.Head.Y, a.quantRadius()))
		w.Str(s.Name)
	}
	return w.B
}

func encodeKillNotice(victimName string) []byte {
	w := protocol.New(protocol.MsgKillNotice)
	w.Str(victimName)
	return w.B
}

func (a *Arena) encodeDeath(victimID, killerID, score, bestScore uint32, newRecord bool, killerName string, rank uint8) []byte {
	w := protocol.NewCap(protocol.MsgDeath, 512)
	w.U32(victimID)
	w.U32(killerID)
	w.U32(score)
	w.U32(bestScore)
	if newRecord {
		w.U8(1)
	} else {
		w.U8(0)
	}
	w.Str(killerName)
	// Appended after killerName so older clients can still parse the message.
	w.U8(rank)
	return w.B
}

func (a *Arena) encodeRemoteDeath(snakeID uint32) []byte {
	w := protocol.NewCap(protocol.MsgRemoteDeath, 8)
	w.U32(snakeID)
	return w.B
}

func encodeError(code uint8, message string) []byte {
	w := protocol.New(protocol.MsgError)
	w.U8(code)
	w.Str(message)
	return w.B
}

// remoteDeathAudience reports whether viewer vs could plausibly see any part
// of the dying snake d (head, middle or tail inside its view radius).
func (a *Arena) remoteDeathAudience(vs *Snake, d *Snake) bool {
	r := a.viewRadiusForSnake(vs) + 200
	r2 := r * r
	if dist2(vs.Head, d.Head) <= r2 {
		return true
	}
	n := len(d.Segments)
	if n == 0 {
		return false
	}
	return dist2(vs.Head, d.Segments[n/2]) <= r2 || dist2(vs.Head, d.Segments[n-1]) <= r2
}
