package game

import (
	"math"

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

// prepareOrbWire quantizes every alive orb once per tick (shared by all
// snapshot workers) and counts them for the header.
func (a *Arena) prepareOrbWire() {
	radius := a.quantRadius()
	w := a.orbWire[:0]
	for _, o := range a.orbs {
		if o == nil || !o.Alive {
			continue
		}
		dir, speed := orbVelocityWire(o)
		w = append(w, orbWire{
			orb:   o,
			x:     protocol.Quantize(o.Pos.X, radius),
			y:     protocol.Quantize(o.Pos.Y, radius),
			dir:   dir,
			speed: speed,
		})
	}
	a.orbWire = w
	a.orbWireTick = a.tick + 1
}

// writeMouths syncs the viewer's persistent mouth table: freed slots, moved
// or phase/chew-changed mouths, then newly appearing warnings/mouths.
func (a *Arena) writeMouths(w *protocol.Writer, p *Player, enc *snapEncoder) {
	sy := &p.sync
	cnt := p.snapCount
	if sy.mouthIndex == nil {
		sy.mouthIndex = make(map[uint32]int, len(a.mouths))
	}
	enc.mouthGone = enc.mouthGone[:0]
	enc.mouthUpd = enc.mouthUpd[:0]
	enc.mouthNew = enc.mouthNew[:0]
	for wi := range a.mouthWire {
		mw := &a.mouthWire[wi]
		id := mw.mouth.ID
		if si, ok := sy.mouthIndex[id]; ok && si < len(sy.mouths) && sy.mouths[si].used {
			sl := &sy.mouths[si]
			sl.seen = cnt
			// remainTicks alone ticks down every tick: the client reads it only
			// when a mouth appears, moves or changes phase, so a countdown is
			// not a change (re-sending it cost ~2/3 of all snapshot bytes).
			if sl.x != mw.x || sl.y != mw.y || sl.state != mw.state || sl.chew != mw.chew {
				enc.mouthUpd = append(enc.mouthUpd, mouthChange{slot: si, wire: wi})
			}
		} else {
			enc.mouthNew = append(enc.mouthNew, wi)
		}
	}
	for si := range sy.mouths {
		if sy.mouths[si].used && sy.mouths[si].seen != cnt {
			enc.mouthGone = append(enc.mouthGone, si)
		}
	}
	w.Uvarint(uint64(len(enc.mouthGone)))
	for _, si := range enc.mouthGone {
		sl := &sy.mouths[si]
		w.Uvarint(uint64(si))
		delete(sy.mouthIndex, sl.id)
		sl.used = false
	}
	w.Uvarint(uint64(len(enc.mouthUpd)))
	for _, c := range enc.mouthUpd {
		sl := &sy.mouths[c.slot]
		mw := &a.mouthWire[c.wire]
		w.Uvarint(uint64(c.slot))
		w.SignedVarint(int32(mw.x) - int32(sl.x))
		w.SignedVarint(int32(mw.y) - int32(sl.y))
		w.U8(mw.state)
		w.Uvarint(uint64(mw.remain))
		w.U8(mw.chew)
		sl.x, sl.y, sl.state, sl.remain, sl.chew = mw.x, mw.y, mw.state, mw.remain, mw.chew
	}
	w.Uvarint(uint64(len(enc.mouthNew)))
	for _, wi := range enc.mouthNew {
		mw := &a.mouthWire[wi]
		si := -1
		for i := range sy.mouths {
			if !sy.mouths[i].used {
				si = i
				break
			}
		}
		if si < 0 {
			sy.mouths = append(sy.mouths, mouthSlot{})
			si = len(sy.mouths) - 1
		}
		sy.mouths[si] = mouthSlot{
			id: mw.mouth.ID, used: true, seen: cnt,
			x: mw.x, y: mw.y, state: mw.state, remain: mw.remain, chew: mw.chew,
		}
		sy.mouthIndex[mw.mouth.ID] = si
		w.Uvarint(uint64(si))
		w.Uvarint(uint64(mw.mouth.ID))
		w.U16(mw.x)
		w.U16(mw.y)
		w.U8(mw.state)
		w.Uvarint(uint64(mw.remain))
		w.U8(mw.chew)
	}
}

// writeOrbs syncs the viewer's orb table: freed slots, changed known orbs
// as small deltas, then newly visible orbs in full.
func (a *Arena) writeOrbs(w *protocol.Writer, p *Player, enc *snapEncoder) {
	sy := &p.sync
	cnt := p.snapCount
	enc.orbNew = enc.orbNew[:0]
	enc.orbUpd = enc.orbUpd[:0]
	enc.orbGone = enc.orbGone[:0]
	for _, wi := range enc.orbs {
		ow := &a.orbWire[wi]
		found := -1
		for si := range sy.orbs {
			if sy.orbs[si].used && sy.orbs[si].id == ow.orb.ID {
				found = si
				break
			}
		}
		if found < 0 {
			enc.orbNew = append(enc.orbNew, wi)
			continue
		}
		sl := &sy.orbs[found]
		sl.seen = cnt
		if sl.x != ow.x || sl.y != ow.y || sl.dir != ow.dir || sl.speed != ow.speed {
			enc.orbUpd = append(enc.orbUpd, found)
		}
	}
	for si := range sy.orbs {
		if sy.orbs[si].used && sy.orbs[si].seen != cnt {
			sy.orbs[si].used = false
			enc.orbGone = append(enc.orbGone, si)
		}
	}
	w.Uvarint(uint64(len(enc.orbGone)))
	for _, si := range enc.orbGone {
		w.Uvarint(uint64(si))
	}
	w.Uvarint(uint64(len(enc.orbUpd)))
	for _, si := range enc.orbUpd {
		sl := &sy.orbs[si]
		var ow *orbWire
		for _, wi := range enc.orbs {
			if a.orbWire[wi].orb.ID == sl.id {
				ow = &a.orbWire[wi]
				break
			}
		}
		w.Uvarint(uint64(si))
		w.SignedVarint(int32(ow.x) - int32(sl.x))
		w.SignedVarint(int32(ow.y) - int32(sl.y))
		w.SignedVarint(int32(int16(ow.dir - sl.dir)))
		w.SignedVarint(int32(ow.speed) - int32(sl.speed))
		sl.x, sl.y, sl.dir, sl.speed = ow.x, ow.y, ow.dir, ow.speed
	}
	w.Uvarint(uint64(len(enc.orbNew)))
	for _, wi := range enc.orbNew {
		ow := &a.orbWire[wi]
		si := -1
		for i := range sy.orbs {
			if !sy.orbs[i].used {
				si = i
				break
			}
		}
		if si < 0 {
			sy.orbs = append(sy.orbs, orbSlot{})
			si = len(sy.orbs) - 1
		}
		sy.orbs[si] = orbSlot{id: ow.orb.ID, used: true, seen: cnt, typ: ow.orb.Type, x: ow.x, y: ow.y, dir: ow.dir, speed: ow.speed}
		w.Uvarint(uint64(si))
		w.Uvarint(uint64(ow.orb.ID))
		w.U16(ow.x)
		w.U16(ow.y)
		w.U8(ow.orb.Type)
		w.U16(ow.dir)
		w.U8(ow.speed)
	}
}
