package game

import (
	"math"
	"slices"

	"leasy/server/internal/protocol"
)

func writeIdentityAndEmote(w *protocol.Writer, s *Snake, flags uint64) {
	if flags&protocol.FlagIdentity != 0 {
		w.U8(s.Skin)
		w.Str(s.Name)
	}
	if flags&protocol.FlagEmote != 0 {
		w.U8(s.Emote)
	}
}

// writeSelf writes the viewer's own snake: no net ID (the client has it
// from Welcome) and no body (the client predicts it), exact f32 mass and the
// score when they changed, and the quantized authoritative head. Score and
// head are deltas from the previous snapshot unless the record is fresh
// (FlagSeed: first snapshot, or the previous one did not carry the snake).
func (a *Arena) writeSelf(w *protocol.Writer, p *Player, s *Snake) {
	flags := a.snakeFlags(s) | protocol.FlagSelf
	k, had := p.known[s.netID]
	fresh := !had || k.seen != p.snapCount-1
	if fresh {
		flags |= protocol.FlagSeed
	}
	if !had || k.ident != s.ident {
		flags |= protocol.FlagIdentity
	}
	massBits := math.Float32bits(float32(s.Mass))
	if fresh || massBits != k.mass {
		flags |= protocol.FlagSize
	}
	score := s.Score()
	if fresh || score != k.score {
		flags |= protocol.FlagScore
	}
	radius := a.quantRadius()
	hx, hy := protocol.Quantize(s.Head.X, radius), protocol.Quantize(s.Head.Y, radius)
	w.Uvarint(flags)
	writeIdentityAndEmote(w, s, flags)
	if flags&protocol.FlagSize != 0 {
		w.F32(math.Float32frombits(massBits))
	}
	if flags&protocol.FlagScore != 0 {
		if fresh {
			w.Uvarint(uint64(score))
		} else {
			w.SignedVarint(int32(score - k.score))
		}
	}
	w.U16(protocol.QuantizeAngle(s.Angle))
	if fresh {
		w.U16(hx)
		w.U16(hy)
	} else {
		w.SignedVarint(int32(hx) - int32(k.hx))
		w.SignedVarint(int32(hy) - int32(k.hy))
	}
	turnQ := math.Round(clamp(s.TurnVel*protocol.SelfTurnVelScale, -32767, 32767))
	w.U16(uint16(int16(turnQ)))
	w.U16(uint16(math.Round(clamp(s.Speed*protocol.SelfSpeedScale, 0, 65535))))
	p.known[s.netID] = knownSnake{ident: s.ident, seen: p.snapCount, mass: massBits, score: score, hx: hx, hy: hy}
}

// maxTrailDelta caps how many new trail points a body delta may carry; a
// longer gap is cheaper as a seed (it never happens at 10 Hz snapshots).
const maxTrailDelta = 45

// remoteMassQ / remoteLenQ are the wire units of remote mass and body length.
func remoteMassQ(m float64) uint32 { return uint32(math.Round(math.Max(0, m) * 10)) }

func remoteLenQ(l float64) uint32 { return uint32(math.Round(math.Max(0, l) * 2)) }

// planBody decides how s's body is sent to p at the given LOD level and
// returns the estimated record size in bytes.
//
// A delta (the trail points appended since the viewer's previous snapshot)
// is possible when that snapshot carried the snake, the trail was not
// replaced since (bodyEpoch) and the viewer is not now close enough to need a
// finer outline than the one it was seeded with. Otherwise the full outline
// seed is sent.
func (a *Arena) planBody(p *Player, s *Snake, level int, enc *snapEncoder) (cost int, seed *bodyLOD, delta int) {
	if k, ok := p.known[s.netID]; ok && k.seen == p.snapCount-1 && k.epoch == s.bodyEpoch && level >= int(k.level) {
		if s.trailSeq >= k.trailSeq {
			n := s.trailSeq - k.trailSeq
			if n <= maxTrailDelta && int(n)+2 <= len(s.Trail) {
				return 12 + 2*int(n), nil, int(n)
			}
		}
	}
	l := a.seedOutline(s, level, &enc.lod)
	return 24 + 3*len(l.pts)/2, l, 0
}

// writeRemote writes another snake under its one-byte viewer slot (N15). The body travels as its head trail: a
// seed (Q8 head and previous trail point, then the outline back to the end of
// the kept trail on the Q2 grid with the true arc length it spans) or a
// delta (new Q8 trail points as second-order residuals). The client rebuilds
// the spine from the trail exactly like the server samples it.
func (a *Arena) writeRemote(w *protocol.Writer, p *Player, c *renderSnake) {
	s := c.snake
	flags := a.snakeFlags(s)
	k, had := p.known[s.netID]
	if !had || k.ident != s.ident {
		flags |= protocol.FlagIdentity
	}
	mq, lq := remoteMassQ(s.Mass), remoteLenQ(s.BodyLen)
	seed := c.seed != nil
	if seed {
		flags |= protocol.FlagSeed
	}
	if seed || mq != k.mass || lq != k.bodyLen {
		flags |= protocol.FlagSize
	}
	if s.TrailLen < s.BodyLen-1e-6 {
		flags |= protocol.FlagPinned
	}
	slot, bind := p.sync.slots.slotFor(s.netID, p.snapCount)
	if bind {
		flags |= protocol.FlagBind
	}
	w.Uvarint(flags)
	w.U8(slot)
	if bind {
		w.U16(s.netID)
	}
	writeIdentityAndEmote(w, s, flags)
	if flags&protocol.FlagSize != 0 {
		// A delta record always follows a snapshot that carried the snake
		// (planBody), so the client has the previous values.
		if seed {
			w.Uvarint(uint64(mq))
			w.Uvarint(uint64(lq))
		} else {
			w.SignedVarint(int32(mq) - int32(k.mass))
			w.SignedVarint(int32(lq) - int32(k.bodyLen))
		}
	}
	w.U16(protocol.QuantizeAngle(s.Angle))

	level := k.level
	t := s.Trail
	n := len(t)
	if seed {
		level = int8(c.level)
		head := s.Head
		prev := head
		if n >= 1 {
			head = t[n-1]
			prev = head
		}
		if n >= 2 {
			prev = t[n-2]
		}
		hx, hy := protocol.Q8(head.X), protocol.Q8(head.Y)
		px, py := protocol.Q8(prev.X), protocol.Q8(prev.Y)
		w.SignedVarint(hx)
		w.SignedVarint(hy)
		w.SignedVarint(px - hx)
		w.SignedVarint(py - hy)
		w.Uvarint(uint64(c.seed.arc))
		pts := c.seed.pts
		w.Uvarint(uint64(len(pts) / 2))
		cx, cy := protocol.FloorDiv4(px), protocol.FloorDiv4(py)
		for i := 0; i+1 < len(pts); i += 2 {
			w.SignedVarint(pts[i] - cx)
			w.SignedVarint(pts[i+1] - cy)
			cx, cy = pts[i], pts[i+1]
		}
	} else {
		w.Uvarint(uint64(c.delta))
		for j := n - c.delta; j < n; j++ {
			q, q1, q2 := t[j], t[j-1], t[j-2]
			px := 2*protocol.Q8(q1.X) - protocol.Q8(q2.X)
			py := 2*protocol.Q8(q1.Y) - protocol.Q8(q2.Y)
			w.SignedVarint(protocol.Q8(q.X) - px)
			w.SignedVarint(protocol.Q8(q.Y) - py)
		}
	}
	if flags&protocol.FlagPinned != 0 {
		w.Uvarint(uint64(math.Round(s.TrailLen * 2)))
	}
	p.known[s.netID] = knownSnake{
		ident:    s.ident,
		seen:     p.snapCount,
		epoch:    s.bodyEpoch,
		trailSeq: s.trailSeq,
		level:    level,
		mass:     mq,
		bodyLen:  lq,
	}
}

// invisRevealRadius is how close (to the nearest body point, plus the
// snake's radius) an invisible snake must be to be sent at all. Clients
// draw it at 2% opacity anyway; beyond this it is simply not sent, so a
// modified client cannot reveal it (S4).
const invisRevealRadius = 200.0

// visGrid is a coarse grid of snake bounding boxes, built once per snapshot
// phase so each viewer only tests snakes near its view instead of all of
// them. Cells list indices into Arena.order.
type visGrid struct {
	gridGeom
	cells [][]int32
}

const visCellSize = 2048.0

func newVisGrid(halfExtent float64) visGrid {
	geom := newGridGeom(visCellSize, halfExtent)
	return visGrid{gridGeom: geom, cells: make([][]int32, geom.n*geom.n)}
}

// prepareVisGrid indexes every snake's bounding box. The grid is only a
// prefilter: selectVisible still runs its exact tests, so the result does not
// depend on it.
func (a *Arena) prepareVisGrid() {
	g := &a.visGrid
	for i := range g.cells {
		g.cells[i] = g.cells[i][:0]
	}
	for i, s := range a.order {
		if s.removed {
			continue
		}
		x0, x1 := g.coord(s.bbMin.X), g.coord(s.bbMax.X)
		y0, y1 := g.coord(s.bbMin.Y), g.coord(s.bbMax.Y)
		for cy := y0; cy <= y1; cy++ {
			for cx := x0; cx <= x1; cx++ {
				k := cy*g.n + cx
				g.cells[k] = append(g.cells[k], int32(i))
			}
		}
	}
}

// testVisible runs the exact visibility tests for one snake and appends it
// to enc.cand: bounding box first, then the nearest body point.
func (a *Arena) testVisible(enc *snapEncoder, s *Snake, hx, hy, r2 float64) {
	nx := clamp(hx, s.bbMin.X, s.bbMax.X) - hx
	ny := clamp(hy, s.bbMin.Y, s.bbMax.Y) - hy
	if nx*nx+ny*ny > r2 {
		return
	}
	best := math.MaxFloat64
	for _, q := range s.Segments {
		dx, dy := q.X-hx, q.Y-hy
		if d := dx*dx + dy*dy; d < best {
			best = d
		}
	}
	if best > r2 {
		return
	}
	if a.tick < s.InvisUntil {
		reveal := invisRevealRadius + s.Radius(a.cfg)
		if best > reveal*reveal {
			return
		}
	}
	enc.cand = append(enc.cand, renderSnake{snake: s, dist: best})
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
	if len(enc.visStamp) < len(a.order) {
		enc.visStamp = make([]uint32, len(a.order)+len(a.order)/4)
		enc.visGen = 0
	}
	enc.visGen++
	if enc.visGen == 0 {
		clear(enc.visStamp)
		enc.visGen = 1
	}
	g := &a.visGrid
	x0, x1, y0, y1 := g.span(hx, hy, r, 0)
	for cy := y0; cy <= y1; cy++ {
		for cx := x0; cx <= x1; cx++ {
			for _, slot := range g.cells[cy*g.n+cx] {
				if enc.visStamp[slot] == enc.visGen {
					continue // already tested from another cell
				}
				enc.visStamp[slot] = enc.visGen
				s := a.order[slot]
				if s == self || s.removed {
					continue
				}
				a.testVisible(enc, s, hx, hy, r2)
			}
		}
	}
	// Candidate order does not matter: the sort below is total (distance,
	// then ID), so the grid's visiting order cannot change the result.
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
		cost, seed, delta := a.planBody(p, c.snake, level, enc)
		if budget-cost < 0 && c.dist >= danger2 {
			// Over budget: farther snakes are dropped, but try the coarsest
			// outline before giving up on this one.
			if seed != nil && level < lodLevels-1 {
				level = lodLevels - 1
				cost, seed, delta = a.planBody(p, c.snake, level, enc)
			}
			if budget-cost < 0 {
				break
			}
		}
		budget -= cost
		c.level = level
		c.seed = seed
		c.delta = delta
		kept = append(kept, c)
	}
	enc.cand = kept
}
