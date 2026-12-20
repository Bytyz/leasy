package game

import (
	"slices"

	"leasy/server/internal/protocol"
)

// foodGroup is a run of enc.adds (sorted by cell, then ID) in one cell.
type foodGroup struct {
	cell       int32
	start, end int
}

// foodPosBits picks how many low bits of each quantized coordinate a grouped
// pellet carries: enough that every pellet of a cell lies within half the
// window around the cell centre, with slack for the client's own rounding
// of that centre. Sent in Welcome.
func foodPosBits(cellSize, quantRadius float64) uint8 {
	steps := cellSize / (2 * quantRadius / 65535)
	if steps/2+foodCenterSlack+2 < 512 {
		return 10
	}
	return 11 // wider cells (small arenas) fall back to escapes as needed
}

// foodCenterSlack is the q-step margin kept between a grouped pellet and the
// edge of its reconstruction window.
const foodCenterSlack = 16

// writeFood writes pellet adds, whole cells that left the view and single
// removed pellets. Adds of a cell with at least FoodGroupMin new pellets are
// sent as a group (cell index once, low coordinate bits per pellet: N17);
// the rest go to a loose list with absolute positions.
func (a *Arena) writeFood(w *protocol.Writer, enc *snapEncoder) {
	radius := a.quantRadius()
	g := a.foodGrid
	slices.SortFunc(enc.adds, func(x, y *Food) int {
		switch {
		case x.cell != y.cell:
			return int(x.cell) - int(y.cell)
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	enc.groups = enc.groups[:0]
	loose := enc.loose[:0]
	for i := 0; i < len(enc.adds); {
		j := i + 1
		for j < len(enc.adds) && enc.adds[j].cell == enc.adds[i].cell {
			j++
		}
		if j-i >= protocol.FoodGroupMin {
			enc.groups = append(enc.groups, foodGroup{cell: enc.adds[i].cell, start: i, end: j})
		} else {
			loose = append(loose, enc.adds[i:j]...)
		}
		i = j
	}

	bits := a.foodPosBits
	mask := uint32(1)<<bits - 1
	half := 1 << (bits - 1)
	w.Uvarint(uint64(len(enc.groups)))
	prevCell := int32(0)
	prevID := uint32(0)
	for _, gr := range enc.groups {
		w.Uvarint(uint64(gr.cell - prevCell))
		prevCell = gr.cell
		w.Uvarint(uint64(gr.end - gr.start))
		cx, cy := int(gr.cell)%g.n, int(gr.cell)/g.n
		qcx := int(protocol.Quantize(g.origin+(float64(cx)+0.5)*g.cellSize, radius))
		qcy := int(protocol.Quantize(g.origin+(float64(cy)+0.5)*g.cellSize, radius))
		for _, f := range enc.adds[gr.start:gr.end] {
			w.SignedVarint(int32(f.ID - prevID))
			prevID = f.ID
			qx, qy := protocol.Quantize(f.Pos.X, radius), protocol.Quantize(f.Pos.Y, radius)
			packed := uint32(foodColorKind(f))
			dx, dy := int(qx)-qcx, int(qy)-qcy
			lim := half - foodCenterSlack
			if dx < -lim || dx >= lim || dy < -lim || dy >= lim {
				// Clamped into a border cell from outside the grid.
				w.U32(packed | protocol.FoodPackEscape)
				w.U16(qx)
				w.U16(qy)
			} else {
				packed |= (uint32(qx)&mask)<<protocol.FoodPackShift | (uint32(qy)&mask)<<(protocol.FoodPackShift+bits)
				w.U32(packed)
			}
			w.Uvarint(uint64(foodWireValue(f.Value)))
		}
	}

	// Loose adds: sorted by food ID so they can use small delta-varint IDs.
	slices.SortFunc(loose, func(x, y *Food) int {
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
	w.Uvarint(uint64(len(loose)))
	prev := uint32(0)
	for _, f := range loose {
		w.Uvarint(uint64(f.ID - prev))
		prev = f.ID
		w.U16(protocol.Quantize(f.Pos.X, radius))
		w.U16(protocol.Quantize(f.Pos.Y, radius))
		w.U8(foodColorKind(f))
		w.Uvarint(uint64(foodWireValue(f.Value)))
	}
	clear(loose)
	enc.loose = loose[:0]

	slices.Sort(enc.dropCells)
	w.Uvarint(uint64(len(enc.dropCells)))
	prevCell = 0
	for _, c := range enc.dropCells {
		w.Uvarint(uint64(c - prevCell))
		prevCell = c
	}
	slices.Sort(enc.removes)
	w.Uvarint(uint64(len(enc.removes)))
	prev = 0
	for _, id := range enc.removes {
		w.Uvarint(uint64(id - prev))
		prev = id
	}
}

// foodColorKind packs color (6 bits, max 39) and kind (2 bits) in a byte.
func foodColorKind(f *Food) uint8 {
	return ((uint8(f.Kind) & 0x03) << 6) | (f.Color & 0x3f)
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
				if n := len(enc.subPool); n > 0 {
					sub = enc.subPool[n-1]
					enc.subPool[n-1] = nil
					enc.subPool = enc.subPool[:n-1]
					sub.version = cell.version
				} else {
					sub = &foodSub{version: cell.version}
				}
				p.foodSubs[idx] = sub
				// cell.sorted is ID-ordered, so sub.foods comes out sorted.
				sub.foods = slices.Grow(sub.foods[:0], len(cell.sorted))
				for _, f := range cell.sorted {
					enc.adds = append(enc.adds, f)
					sub.foods = append(sub.foods, foodRef{id: f.ID, value: foodWireValue(f.Value)})
				}
			} else if sub.version != cell.version {
				a.diffCell(enc, sub, cell)
				sub.version = cell.version
			}
			sub.seen = cnt
		}
	}
	for idx, sub := range p.foodSubs {
		if sub.seen != cnt {
			// The client drops every pellet it holds in this cell (it derives
			// each pellet's cell from its snapped position), so one cell index
			// replaces the whole list of IDs.
			if len(sub.foods) > 0 {
				enc.dropCells = append(enc.dropCells, idx)
			}
			sub.foods = sub.foods[:0]
			enc.subPool = append(enc.subPool, sub)
			delete(p.foodSubs, idx)
		}
	}
}

func (a *Arena) diffCell(enc *snapEncoder, sub *foodSub, cell *foodCell) {
	cur := cell.sorted // sorted once per phase by foodGrid.sortDirty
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
			// Pellet values never change after spawn, so a known pellet needs
			// nothing (v14 had an always-empty "updates" list for this).
			refs = append(refs, old[i])
			i++
			j++
		}
	}
	sub.foods = append(sub.foods[:0], refs...)
	enc.refs = refs[:0]
}
