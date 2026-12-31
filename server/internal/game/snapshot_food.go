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

// foodWindow holds a viewer's food subscriptions: a dense w*h rectangle of
// grid cells around its view. A view moves by at most a cell or so between
// snapshots, so nearly every snapshot finds the same rectangle, and a cell
// that did not change costs two array reads instead of a map lookup.
type foodWindow struct {
	x0, y0, w, h int
	slots        []foodSlot
	spare        []foodSlot // previous slots, reused when the window moves
}

type foodSlot struct {
	sub     *foodSub // nil: the viewer does not hold this cell
	version uint32   // foodGrid version the viewer last saw
}

// has reports whether the viewer holds cell idx of a grid n cells wide.
func (fw *foodWindow) has(idx, n int) bool {
	if idx < 0 {
		return false
	}
	x, y := idx%n-fw.x0, idx/n-fw.y0
	return x >= 0 && x < fw.w && y >= 0 && y < fw.h && fw.slots[y*fw.w+x].sub != nil
}

// release returns every subscription to the encoder's pool.
func (fw *foodWindow) release(enc *snapEncoder) {
	for i := range fw.slots {
		if sub := fw.slots[i].sub; sub != nil {
			enc.recycleSub(sub)
			fw.slots[i].sub = nil
		}
	}
}

// move shifts the window to the given cell range, keeping the subscriptions
// of cells inside both and dropping the others.
func (fw *foodWindow) move(enc *snapEncoder, n, x0, x1, y0, y1 int) {
	w, h := x1-x0+1, y1-y0+1
	if fw.x0 == x0 && fw.y0 == y0 && fw.w == w && fw.h == h {
		return
	}
	next := slices.Grow(fw.spare[:0], w*h)[:w*h]
	clear(next)
	for i := range fw.slots {
		slot := fw.slots[i]
		if slot.sub == nil {
			continue
		}
		fw.slots[i].sub = nil
		cx, cy := fw.x0+i%fw.w, fw.y0+i/fw.w
		if cx >= x0 && cx <= x1 && cy >= y0 && cy <= y1 {
			next[(cy-y0)*w+cx-x0] = slot
		} else {
			enc.dropFoodCell(int32(cy*n+cx), slot.sub)
		}
	}
	fw.spare = fw.slots
	fw.slots = next
	fw.x0, fw.y0, fw.w, fw.h = x0, y0, w, h
}

func (enc *snapEncoder) recycleSub(sub *foodSub) {
	sub.foods = sub.foods[:0]
	enc.subPool = append(enc.subPool, sub)
}

// dropFoodCell makes the client drop every pellet it holds in the cell (it
// derives each pellet's cell from its snapped position), so one cell index
// replaces the whole list of IDs.
func (enc *snapEncoder) dropFoodCell(idx int32, sub *foodSub) {
	if len(sub.foods) > 0 {
		enc.dropCells = append(enc.dropCells, idx)
	}
	enc.recycleSub(sub)
}

// diffFood brings the viewer's pellet set up to date cell by cell. Cells whose
// version did not change since the viewer last saw them cost two array reads;
// only changed or newly visible cells are diffed.
func (a *Arena) diffFood(p *Player, enc *snapEncoder, head Vec2, viewR float64) {
	g := a.foodGrid
	x0, x1, y0, y1 := g.span(head.X, head.Y, viewR, 0)
	fw := &p.foodSubs
	fw.move(enc, g.n, x0, x1, y0, y1)
	i := 0
	for cy := y0; cy <= y1; cy++ {
		for cx := x0; cx <= x1; cx++ {
			slot := &fw.slots[i]
			i++
			idx := int32(cy*g.n + cx)
			if !g.cellTouchesCircle(cx, cy, head.X, head.Y, viewR) {
				if slot.sub != nil {
					enc.dropFoodCell(idx, slot.sub)
					slot.sub = nil
				}
				continue
			}
			version := g.versions[idx]
			if slot.sub == nil {
				var sub *foodSub
				if n := len(enc.subPool); n > 0 {
					sub = enc.subPool[n-1]
					enc.subPool[n-1] = nil
					enc.subPool = enc.subPool[:n-1]
				} else {
					sub = &foodSub{}
				}
				slot.sub = sub
				// cell.sorted is ID-ordered, so sub.foods comes out sorted.
				sorted := g.cells[idx].sorted
				sub.foods = slices.Grow(sub.foods[:0], len(sorted))
				for _, f := range sorted {
					enc.adds = append(enc.adds, f)
					sub.foods = append(sub.foods, foodRef{id: f.ID, value: foodWireValue(f.Value)})
				}
			} else if slot.version != version {
				a.diffCell(enc, slot.sub, &g.cells[idx])
			}
			slot.version = version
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
