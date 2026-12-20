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
	// PhaseTick is the tick the current phase (warning or active) began. A
	// viewer whose previous snapshot predates it sees the mouth appear or
	// activate in place; otherwise a newly sent mouth merely entered its view.
	PhaseTick uint64

	// Wire slot, assigned by prepareMouthWire.
	slot   int
	slotOK bool
}

// Ground mouths are stationary enemies. Each one marks its future spot with
// expanding red warning ripples for 5 seconds, stays active for 10..20
// seconds (killing any unprotected snake that touches it), then relocates.
const (
	mouthCountDivisor   = 10
	mouthWarningSeconds = 5
	mouthLifeMinSeconds = 15
	mouthLifeMaxSeconds = 30
	mouthStateWarning   = uint8(0)
	mouthStateActive    = uint8(1)
	// Mouths are sent only to viewers within their view radius plus the
	// mouth radius; a known mouth is kept until it is this much farther, so
	// one sitting on the edge does not flicker in and out of the table.
	mouthViewHysteresis = 200.0
	// Mouths are rendered and collide at half the head radius of a maximum
	// mass snake.
	mouthRadiusScale = 0.5
)

// mouthRadius is half the head radius of a maximum-mass (5000) snake.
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

func (a *Arena) pickMouthSpawnPos() Vec2 {
	radius := a.mouthRadius()
	maxR := a.arenaRadius - radius
	if maxR <= 0 {
		return Vec2{}
	}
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

func (a *Arena) newMouthWarning() *Mouth {
	id := a.nextMouthID
	a.nextMouthID++
	if a.nextMouthID == 0 {
		a.nextMouthID = 1
	}
	return &Mouth{
		ID:        id,
		Pos:       a.pickMouthSpawnPos(),
		State:     mouthStateWarning,
		Until:     a.tick + uint64(a.cfg.TickRate*mouthWarningSeconds),
		PhaseTick: a.tick,
	}
}

// updateMouths keeps the mouth count at ceil(live snakes / 10), advances
// warning ripples to active mouths, retires expired mouths at a new spot,
// and relocates any mouth that falls outside a shrinking arena.
//
// When there are more mouths than the target, pending warnings (not yet
// dangerous) are dropped at once, newest first; an active mouth is never cut
// off mid-life: it finishes its life and is then retired without a
// replacement. (Truncating the slice used to delete whichever mouth was
// last, active or not.)
func (a *Arena) updateMouths() {
	target := a.targetMouthCount()
	limit := a.arenaRadius - a.mouthRadius()
	limit2 := limit * limit
	for i := len(a.mouths) - 1; i >= 0 && len(a.mouths) > target; i-- {
		if a.mouths[i].State == mouthStateWarning {
			a.mouths = slices.Delete(a.mouths, i, i+1)
		}
	}
	for i := 0; i < len(a.mouths); {
		m := a.mouths[i]
		outside := limit < 0 || m.Pos.X*m.Pos.X+m.Pos.Y*m.Pos.Y > limit2
		if outside || (m.State == mouthStateActive && a.tick >= m.Until) {
			if len(a.mouths) > target {
				a.mouths = slices.Delete(a.mouths, i, i+1)
				continue
			}
			a.mouths[i] = a.newMouthWarning()
		} else if m.State == mouthStateWarning && a.tick >= m.Until {
			m.State = mouthStateActive
			m.PhaseTick = a.tick
			life := mouthLifeMinSeconds + a.rng.Intn(mouthLifeMaxSeconds-mouthLifeMinSeconds+1)
			m.Until = a.tick + uint64(a.cfg.TickRate*life)
		}
		i++
	}
	for len(a.mouths) < target {
		a.mouths = append(a.mouths, a.newMouthWarning())
	}
}

// detectMouthHits kills any unprotected snake whose head or body touches an
// active mouth. A mouth that catches at least one snake increments its chew
// sequence so clients play the chewing animation.
func (a *Arena) detectMouthHits() {
	if len(a.mouths) == 0 {
		return
	}
	a.refreshSlotRadii()
	mouthR := a.mouthRadius()
	for _, m := range a.mouths {
		if m == nil || m.State != mouthStateActive {
			continue
		}
		queryR := mouthR + maxBodyRadius + 4
		items := a.segGrid.query(m.Pos.X, m.Pos.Y, queryR, a.mouthSegScratch)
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
