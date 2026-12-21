package game

import (
	"math"
	"slices"

	"leasy/server/internal/protocol"
)

// Mouth is a stationary ground hazard. State 0 marks the 5-second warning
// ripple, state 1 is the active chewing maw; Until is the tick when the
// current phase ends.
type Mouth struct {
	ID      uint32
	Pos     Vec2
	State   uint8
	Until   uint64
	ChewSeq uint8
	// DangerTick is the tick when an active mouth starts killing snakes:
	// during the warning phase there is no collision, and after activation
	// the mouth is harmless until its client appear animation finishes.
	DangerTick uint64
	// PhaseTick is the tick the current phase (warning or active) began. A
	// viewer whose previous snapshot predates it sees the mouth appear or
	// activate in place; otherwise a newly sent mouth merely entered its view.
	PhaseTick uint64
	// spinMoved marks a mouth relocated for a spinning snake: it keeps its
	// normal warning + active lifecycle and is not retargeted until retired.
	spinMoved bool
	// Fake mouths only show the 5-second warning circles and then vanish:
	// they never become active and never kill.
	Fake bool

	// Wire slot, assigned by prepareMouthWire.
	slot   int
	slotOK bool
}

// Ground mouths are stationary enemies. Each one marks its future spot with
// expanding red warning ripples for 5 seconds, stays active for 15..30
// seconds (killing any unprotected snake that touches it), then relocates.
const (
	mouthCountDivisor   = 10
	mouthWarningSeconds = 5
	mouthLifeMinSeconds = 15
	mouthLifeMaxSeconds = 30
	mouthStateWarning   = uint8(0)
	mouthStateActive    = uint8(1)
	// A fake warning vanishes after 5 seconds and its slot waits 5..15
	// seconds before another fake warning appears elsewhere. Real mouths do
	// not use this delay.
	mouthFakeRespawnMinSeconds = 5
	mouthFakeRespawnMaxSeconds = 15
	// Spinner punishment: when a snake keeps spinning for >5s without a
	// mouth nearby, relocate the nearest mouth to touch the spinner.
	mouthSpinNearRadius   = 1000.0
	mouthSpinNearRadius2  = mouthSpinNearRadius * mouthSpinNearRadius
	mouthSpinCooldownSecs = 10
	// Mouths are sent only to viewers within their view radius plus the
	// mouth radius; a known mouth is kept until it is this much farther, so
	// one sitting on the edge does not flicker in and out of the table.
	mouthViewHysteresis = 200.0
	// Mouths are rendered and collide at half the head radius of a maximum
	// mass snake.
	mouthRadiusScale = 0.5
	// Match MOUTH_APPEAR_MS in client/src/game/mouth-animation.ts.
	mouthAppearMs = 450
	// A mouth should appear in the middle of a nearby group of snakes: live
	// snake heads within this radius vote for a spawn center.
	mouthClusterRadius    = 1000.0
	mouthClusterRadius2   = mouthClusterRadius * mouthClusterRadius
	mouthClusterMinSnakes = 3
	// Keep a new cluster spawn away from existing mouths, as before.
	mouthClusterMinGap  = 1000.0
	mouthClusterMinGap2 = mouthClusterMinGap * mouthClusterMinGap
)

// mouthRadius is half the head radius of a maximum-mass (5000) snake.
// mouthArmDelayTicks covers the client's appear animation plus one snapshot
// interval, so a mouth that just finished its red-line warning cannot kill
// before players can actually see the mouth on screen.
func (a *Arena) mouthArmDelayTicks() uint64 {
	ms := mouthAppearMs + 1000/a.cfg.SnapshotRate
	ticks := (a.cfg.TickRate*ms + 999) / 1000
	if ticks < 1 {
		ticks = 1
	}
	return uint64(ticks)
}

func (a *Arena) mouthRadius() float64 {
	return radiusForMass(a.cfg, maxSnakeMass) * mouthRadiusScale
}

func (a *Arena) targetMouthCount() int {
	n := len(a.snakes)
	if n <= 0 {
		return 0
	}
	return (n + mouthCountDivisor - 1) / mouthCountDivisor
}

// targetFakeMouthCount adds harmless warning-only scares on top of the real
// mouths: half of the real count, rounded down.
func (a *Arena) targetFakeMouthCount() int {
	return a.targetMouthCount() / 2
}

func (a *Arena) targetTotalMouthCount() int {
	return a.targetMouthCount() + a.targetFakeMouthCount()
}

type mouthClusterCandidate struct {
	pos       Vec2
	count     int
	gap2      float64 // squared distance to the nearest existing mouth
	tightness float64 // mean squared distance from the center
}

// mouthHead is a live snake head with its mouthClusterRadius-wide cell.
type mouthHead struct {
	cx, cy int
	pos    Vec2
}

// mouthCluster is a group of at least mouthClusterMinSnakes heads around a
// spawn-worthy center inside the arena.
type mouthCluster struct {
	pos       Vec2
	count     int
	tightness float64 // mean squared distance from the center
}

func mouthCellOf(p Vec2) (int, int) {
	return int(math.Floor(p.X / mouthClusterRadius)), int(math.Floor(p.Y / mouthClusterRadius))
}

// pickMouthSpawnPos places a mouth in the center of the local snake group
// with the most live heads nearby (at least 3, typically 3-4). If no such
// group exists (or every group is next to an existing mouth), fall back to
// the old spread-out random placement.
//
// The groups depend only on snake heads, so updateMouths computes them once
// per tick (mouthClustersOK) however many mouths it spawns; each spawn only
// measures the groups' distance to the mouths placed so far. (Rebuilding
// them per mouth cost ~0.9 ms and 1150 allocations each: ~100 ms for the
// 115 mouths of a full arena spawned in one tick.)
func (a *Arena) pickMouthSpawnPos() Vec2 {
	radius := a.mouthRadius()
	maxR := a.arenaRadius - radius
	if maxR <= 0 {
		return Vec2{}
	}
	if !a.mouthClustersOK {
		a.buildMouthClusters(maxR)
	}
	if a.mouthHeadCount < mouthClusterMinSnakes {
		return a.pickMouthSpawnSpread(maxR)
	}

	var bestFar, bestNear mouthClusterCandidate
	bestFarOK, bestNearOK := false, false
	consider := func(best *mouthClusterCandidate, bestOK *bool, candidate mouthClusterCandidate) {
		if !*bestOK {
			*best, *bestOK = candidate, true
			return
		}
		better := candidate.count > best.count
		if candidate.count == best.count {
			switch {
			case candidate.gap2 != best.gap2:
				better = candidate.gap2 > best.gap2
			case candidate.tightness != best.tightness:
				better = candidate.tightness < best.tightness
			case candidate.pos.X != best.pos.X:
				better = candidate.pos.X < best.pos.X
			case candidate.pos.Y != best.pos.Y:
				better = candidate.pos.Y < best.pos.Y
			}
		}
		if better {
			*best = candidate
		}
	}
	minOverlap := 2*radius + 40
	minOverlap2 := minOverlap * minOverlap
	for i := range a.mouthClusters {
		cl := &a.mouthClusters[i]
		gap2 := math.MaxFloat64
		for _, m := range a.mouths {
			if m == nil {
				continue
			}
			if d2 := dist2(cl.pos, m.Pos); d2 < gap2 {
				gap2 = d2
			}
		}
		candidate := mouthClusterCandidate{
			pos:       cl.pos,
			count:     cl.count,
			gap2:      gap2,
			tightness: cl.tightness,
		}
		if gap2 >= mouthClusterMinGap2 {
			consider(&bestFar, &bestFarOK, candidate)
		}
		if gap2 >= minOverlap2 {
			consider(&bestNear, &bestNearOK, candidate)
		}
	}
	if bestFarOK {
		return bestFar.pos
	}
	if bestNearOK {
		return bestNear.pos
	}
	return a.pickMouthSpawnSpread(maxR)
}

// buildMouthClusters fills a.mouthClusters with the snake groups a mouth may
// spawn in, reusing the arena's scratch buffers. Heads are bucketed in cells
// as wide as the cluster radius on a dense grid over their bounding box (a
// stable counting sort, so the per-cell sum order matches the snake order);
// a head within mouthClusterRadius of a point can only be in the 3x3 cells
// around it.
func (a *Arena) buildMouthClusters(maxR float64) {
	a.mouthClustersOK = a.mouthClustersInTick
	heads := a.mouthHeads[:0]
	minX, minY, maxX, maxY := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for _, s := range a.order {
		if s == nil || s.removed || a.snakes[s.ID] != s {
			continue
		}
		cx, cy := mouthCellOf(s.Head)
		minX, minY = min(minX, cx), min(minY, cy)
		maxX, maxY = max(maxX, cx), max(maxY, cy)
		heads = append(heads, mouthHead{cx: cx, cy: cy, pos: s.Head})
	}
	a.mouthHeads = heads
	a.mouthHeadCount = len(heads)
	a.mouthClusters = a.mouthClusters[:0]
	if len(heads) < mouthClusterMinSnakes {
		return
	}
	w, h := maxX-minX+1, maxY-minY+1
	cells := w * h
	start := a.mouthCellStart[:0]
	for i := 0; i <= cells; i++ {
		start = append(start, 0)
	}
	cellIndex := func(cx, cy int) int { return (cx-minX)*h + (cy - minY) }
	for _, hd := range heads {
		start[cellIndex(hd.cx, hd.cy)+1]++
	}
	for i := 1; i <= cells; i++ {
		start[i] += start[i-1]
	}
	sorted := a.mouthHeadsSorted[:0]
	sorted = append(sorted, heads...)
	fill := a.mouthCellFill[:0]
	fill = append(fill, start[:cells]...)
	for _, hd := range heads {
		ci := cellIndex(hd.cx, hd.cy)
		sorted[fill[ci]] = hd
		fill[ci]++
	}
	a.mouthCellStart, a.mouthHeadsSorted, a.mouthCellFill = start, sorted, fill
	collect := func(seed Vec2) mouthCluster {
		cx, cy := mouthCellOf(seed)
		var sx, sy, sxx, syy float64
		count := 0
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				x, y := cx+dx, cy+dy
				if x < minX || x > maxX || y < minY || y > maxY {
					continue
				}
				ci := cellIndex(x, y)
				for _, hd := range sorted[start[ci]:start[ci+1]] {
					p := hd.pos
					px, py := p.X-seed.X, p.Y-seed.Y
					if px*px+py*py > mouthClusterRadius2 {
						continue
					}
					sx += p.X
					sy += p.Y
					sxx += p.X * p.X
					syy += p.Y * p.Y
					count++
				}
			}
		}
		if count == 0 {
			return mouthCluster{}
		}
		fn := float64(count)
		center := Vec2{X: sx / fn, Y: sy / fn}
		variance := (sxx - sx*sx/fn + syy - sy*sy/fn) / fn
		if variance < 0 {
			variance = 0
		}
		return mouthCluster{pos: center, count: count, tightness: variance}
	}
	maxR2 := maxR * maxR
	for ci := 0; ci < cells; ci++ {
		bucket := sorted[start[ci]:start[ci+1]]
		if len(bucket) == 0 {
			continue
		}
		var sx, sy float64
		for _, hd := range bucket {
			sx += hd.pos.X
			sy += hd.pos.Y
		}
		seed := Vec2{X: sx / float64(len(bucket)), Y: sy / float64(len(bucket))}
		cluster := collect(seed)
		if cluster.count < mouthClusterMinSnakes {
			continue
		}
		// Recenter once on the centroid so the mouth lands in the middle of
		// the whole group, not on the seed snake's side of it.
		cluster = collect(cluster.pos)
		if cluster.count < mouthClusterMinSnakes {
			continue
		}
		if cluster.pos.X*cluster.pos.X+cluster.pos.Y*cluster.pos.Y > maxR2 {
			continue
		}
		a.mouthClusters = append(a.mouthClusters, cluster)
	}
}

// pickMouthSpawnSpread is the fallback when no cluster is available: sample
// several candidates and keep the one farthest from existing mouths.
func (a *Arena) pickMouthSpawnSpread(maxR float64) Vec2 {
	radius := a.mouthRadius()
	// Prefer spots away from existing mouths: sample several candidates and
	// keep the roomiest one. The target separation shrinks as the map fills
	// with mouths, so dense arenas still find valid positions.
	count := len(a.mouths) + 1
	targetSep := math.Max(2*radius+40, maxR*0.9/math.Sqrt(float64(count)))
	targetSep2 := targetSep * targetSep
	best := Vec2{}
	bestMinD2 := -1.0
	for try := 0; try < 64; try++ {
		r := maxR * 0.98 * math.Sqrt(a.rng.Float64())
		ang := a.rng.Float64() * 2 * math.Pi
		pos := Vec2{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
		minD2 := math.MaxFloat64
		for _, m := range a.mouths {
			if m == nil {
				continue
			}
			if d2 := dist2(pos, m.Pos); d2 < minD2 {
				minD2 = d2
			}
		}
		if minD2 > bestMinD2 {
			bestMinD2 = minD2
			best = pos
			if bestMinD2 >= targetSep2 {
				break
			}
		}
	}
	return best
}

func (a *Arena) resetMouthWarning(m *Mouth, pos Vec2) {
	id := a.nextMouthID
	a.nextMouthID++
	if a.nextMouthID == 0 {
		a.nextMouthID = 1
	}
	m.ID = id
	m.Pos = pos
	m.State = mouthStateWarning
	m.Until = a.tick + uint64(a.cfg.TickRate*mouthWarningSeconds)
	m.PhaseTick = a.tick
	m.DangerTick = 0
	m.ChewSeq = 0
	m.Fake = false
	m.spinMoved = false
}

func (a *Arena) newMouthWarningAt(pos Vec2) *Mouth {
	m := &Mouth{}
	a.resetMouthWarning(m, pos)
	return m
}

func (a *Arena) newMouthWarning() *Mouth {
	return a.newMouthWarningAt(a.pickMouthSpawnPos())
}

func (a *Arena) newFakeMouthWarning() *Mouth {
	m := a.newMouthWarningAt(a.pickMouthSpawnPos())
	m.Fake = true
	return m
}

func (a *Arena) scheduleFakeMouthRespawn() {
	span := mouthFakeRespawnMaxSeconds - mouthFakeRespawnMinSeconds
	delay := mouthFakeRespawnMinSeconds + a.rng.Intn(span+1)
	a.fakeMouthRespawns = append(a.fakeMouthRespawns, a.tick+uint64(a.cfg.TickRate*delay))
}

// ensureSpinnerMouths moves the nearest mouth to a snake that has been
// continuously spinning for more than 5 seconds when no mouth is within
// mouthSpinNearRadius of its head. The relocated mouth starts a fresh warning
// directly at the spinner, so it touches the snake and can catch it if the
// spinning continues.
func (a *Arena) ensureSpinnerMouths() {
	triggerTicks := a.spinTriggerTicks()
	cooldown := uint64(a.cfg.TickRate * mouthSpinCooldownSecs)
	maxR := a.arenaRadius - a.mouthRadius()
	if maxR <= 0 {
		return
	}
	for _, s := range a.order {
		if s == nil || s.removed || a.snakes[s.ID] != s {
			continue
		}
		if !s.spinActive || a.tick < s.spinSince+triggerTicks || a.tick < s.spinMouthAt {
			continue
		}
		nearest := -1
		best := math.MaxFloat64
		near := false
		for i, m := range a.mouths {
			if m == nil || m.Fake {
				continue
			}
			d2 := dist2(m.Pos, s.Head)
			if d2 <= mouthSpinNearRadius2 {
				near = true
				break
			}
			// A mouth already relocated for a spinner finishes its normal
			// warning + active life before it can be chosen again.
			if m.spinMoved {
				continue
			}
			if d2 < best {
				best = d2
				nearest = i
			}
		}
		if near {
			continue
		}
		pos := s.Head
		if d := math.Hypot(pos.X, pos.Y); d > maxR {
			pos.X *= maxR / d
			pos.Y *= maxR / d
		}
		if nearest < 0 {
			continue
		}
		a.resetMouthWarning(a.mouths[nearest], pos)
		a.mouths[nearest].spinMoved = true
		s.spinMouthAt = a.tick + cooldown
	}
}

// updateMouths keeps the real mouths at ceil(live snakes / 10) and adds half
// as many (rounded down) fake warning-only mouths on top. Real mouths follow
// the warning -> active lifecycle and relocate immediately; fake warnings
// vanish after 5 seconds and their slot waits a random 5..15 seconds before
// another fake warning appears. It also relocates mouths that fall outside a
// shrinking arena.
//
// When there are more mouths than the target, pending warnings (not yet
// dangerous) are dropped at once; an active real mouth is never cut off
// mid-life: it finishes its life and is then retired without a replacement.
func (a *Arena) updateMouths() {
	// Snake groups are computed at most once for all spawns of this call.
	a.mouthClustersInTick = true
	a.mouthClustersOK = false
	defer func() {
		a.mouthClustersInTick = false
		a.mouthClustersOK = false
	}()
	realTarget := a.targetMouthCount()
	fakeTarget := a.targetFakeMouthCount()
	limit := a.arenaRadius - a.mouthRadius()
	limit2 := limit * limit

	realCount, fakeCount := 0, 0
	for i := 0; i < len(a.mouths); {
		m := a.mouths[i]
		if m == nil {
			a.mouths = slices.Delete(a.mouths, i, i+1)
			continue
		}
		if m.Fake {
			fakeCount++
		} else {
			realCount++
		}
		i++
	}

	// Drop excess fake slots: visible warnings first, then pending respawns.
	for i := len(a.mouths) - 1; i >= 0 && fakeCount+len(a.fakeMouthRespawns) > fakeTarget; i-- {
		m := a.mouths[i]
		if m != nil && m.Fake {
			a.mouths = slices.Delete(a.mouths, i, i+1)
			fakeCount--
		}
	}
	if excess := fakeCount + len(a.fakeMouthRespawns) - fakeTarget; excess > 0 {
		if excess >= len(a.fakeMouthRespawns) {
			a.fakeMouthRespawns = a.fakeMouthRespawns[:0]
		} else {
			a.fakeMouthRespawns = a.fakeMouthRespawns[:len(a.fakeMouthRespawns)-excess]
		}
	}

	for i := len(a.mouths) - 1; i >= 0 && realCount > realTarget; i-- {
		m := a.mouths[i]
		if m != nil && !m.Fake && m.State == mouthStateWarning {
			a.mouths = slices.Delete(a.mouths, i, i+1)
			realCount--
		}
	}

	for i := 0; i < len(a.mouths); {
		m := a.mouths[i]
		if m == nil {
			a.mouths = slices.Delete(a.mouths, i, i+1)
			continue
		}
		outside := limit < 0 || m.Pos.X*m.Pos.X+m.Pos.Y*m.Pos.Y > limit2
		if m.Fake {
			if outside || a.tick >= m.Until {
				a.mouths = slices.Delete(a.mouths, i, i+1)
				fakeCount--
				if fakeCount+len(a.fakeMouthRespawns) < fakeTarget {
					a.scheduleFakeMouthRespawn()
				}
				continue
			}
			i++
			continue
		}
		if outside || (m.State == mouthStateActive && a.tick >= m.Until) {
			if realCount > realTarget {
				a.mouths = slices.Delete(a.mouths, i, i+1)
				realCount--
				continue
			}
			a.mouths[i] = a.newMouthWarning()
		} else if m.State == mouthStateWarning && a.tick >= m.Until {
			m.State = mouthStateActive
			m.PhaseTick = a.tick
			m.DangerTick = a.tick + a.mouthArmDelayTicks()
			life := mouthLifeMinSeconds + a.rng.Intn(mouthLifeMaxSeconds-mouthLifeMinSeconds+1)
			m.Until = a.tick + uint64(a.cfg.TickRate*life)
		}
		i++
	}

	if len(a.fakeMouthRespawns) > 0 {
		remaining := a.fakeMouthRespawns[:0]
		for _, at := range a.fakeMouthRespawns {
			if at <= a.tick {
				if fakeCount < fakeTarget {
					a.mouths = append(a.mouths, a.newFakeMouthWarning())
					fakeCount++
				}
				continue
			}
			remaining = append(remaining, at)
		}
		a.fakeMouthRespawns = remaining
	}

	for realCount < realTarget {
		a.mouths = append(a.mouths, a.newMouthWarning())
		realCount++
	}
	// New fake slots (target grew) appear at once; hidden slots wait for
	// their 5..15 second respawn timer.
	for fakeCount+len(a.fakeMouthRespawns) < fakeTarget {
		a.mouths = append(a.mouths, a.newFakeMouthWarning())
		fakeCount++
	}
	a.ensureSpinnerMouths()
}

// detectMouthHits kills any unprotected snake whose head touches an active
// mouth. The body sliding over a mouth is harmless. A mouth that catches at
// least one snake increments its chew sequence so clients play the chewing
// animation.
func (a *Arena) detectMouthHits() {
	if len(a.mouths) == 0 {
		return
	}
	a.refreshSlotRadii()
	mouthR := a.mouthRadius()
	for _, m := range a.mouths {
		if m == nil || m.Fake || m.State != mouthStateActive || a.tick < m.DangerTick {
			continue
		}
		queryR := mouthR + maxBodyRadius + 4
		items := a.segGrid.queryHeads(m.Pos.X, m.Pos.Y, queryR, a.mouthSegScratch)
		a.mouthSegScratch = items[:0]
		chewed := false
		for i := range items {
			e := &items[i]
			s := a.entrySnake(e)
			if s == nil || s.removed || a.tick < s.ProtectUntil {
				continue
			}
			if _, dead := a.deaths[s.ID]; dead {
				continue
			}
			if e.Dist > mouthR+a.radiusOf(s) {
				continue
			}
			a.deaths[s.ID] = 0
			a.deathCauses[s.ID] = protocol.DeathCauseMouth
			chewed = true
		}
		if chewed {
			m.ChewSeq++
		}
	}
}

// prepareMouthWire snapshots the mouth state once per snapshot batch, shared
// by all snapshot workers, and keeps the global slot table: every mouth owns
// one wire slot for its whole life, the same for every viewer (a freed slot
// is reused by the next new mouth, lowest first).
//
// mouthGen changes whenever anything a viewer would be sent changed since
// the last batch (a slot freed or taken, a position, phase or chew).
// Viewers synced at the current generation skip the mouth diff entirely.
func (a *Arena) prepareMouthWire() {
	a.mouthStamp++
	stamp := a.mouthStamp
	changed := a.mouthGen == 0
	// Mouths that still own their slot keep it.
	for _, m := range a.mouths {
		if m != nil && m.slotOK && m.slot < len(a.mouthOwners) && a.mouthOwners[m.slot] == m {
			a.mouthSeen[m.slot] = stamp
		}
	}
	// Free the slots of mouths that are gone.
	for si, owner := range a.mouthOwners {
		if owner != nil && a.mouthSeen[si] != stamp {
			owner.slotOK = false
			a.mouthOwners[si] = nil
			a.mouthSlots[si].used = false
			changed = true
		}
	}
	w := a.mouthWire[:0]
	bySlot := a.mouthWireBySlot[:0]
	for range a.mouthOwners {
		bySlot = append(bySlot, -1)
	}
	radius := a.quantRadius()
	for _, m := range a.mouths {
		if m == nil {
			continue
		}
		if !m.slotOK || m.slot >= len(a.mouthOwners) || a.mouthOwners[m.slot] != m {
			m.slot = a.allocMouthSlot(m)
			m.slotOK = true
			a.mouthSeen[m.slot] = stamp
			for len(bySlot) < len(a.mouthOwners) {
				bySlot = append(bySlot, -1)
			}
		}
		bySlot[m.slot] = int32(len(w))
		remain := 0
		if m.Until > a.tick {
			// Remaining time of the current phase (warning or active).
			remain = int(m.Until - a.tick)
		}
		mw := mouthWire{
			mouth:  m,
			slot:   m.slot,
			x:      protocol.Quantize(m.Pos.X, radius),
			y:      protocol.Quantize(m.Pos.Y, radius),
			state:  m.State,
			remain: uint32(remain),
			chew:   m.ChewSeq,
		}
		sl := &a.mouthSlots[m.slot]
		next := mouthSlot{id: m.ID, used: true, x: mw.x, y: mw.y, state: mw.state, chew: mw.chew}
		if *sl != next {
			*sl = next
			changed = true
		}
		w = append(w, mw)
	}
	if changed {
		a.mouthGen++
	}
	a.mouthWire = w
	a.mouthWireBySlot = bySlot
	a.mouthWireTick = a.tick + 1
}

// allocMouthSlot gives m the lowest free wire slot.
func (a *Arena) allocMouthSlot(m *Mouth) int {
	for si, owner := range a.mouthOwners {
		if owner == nil {
			a.mouthOwners[si] = m
			return si
		}
	}
	a.mouthOwners = append(a.mouthOwners, m)
	a.mouthSlots = append(a.mouthSlots, mouthSlot{})
	a.mouthSeen = append(a.mouthSeen, 0)
	return len(a.mouthOwners) - 1
}
