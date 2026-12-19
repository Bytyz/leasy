package game

import (
	"slices"

	"leasy/server/internal/protocol"
)

// writeFood writes pellet adds, whole cells that left the view and single
// removed pellets.
func (a *Arena) writeFood(w *protocol.Writer, enc *snapEncoder) {
	radius := a.quantRadius()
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
	w.Uvarint(uint64(len(enc.adds)))
	prev := uint32(0)
	for _, f := range enc.adds {
		w.Uvarint(uint64(f.ID - prev))
		prev = f.ID
		w.U16(protocol.Quantize(f.Pos.X, radius))
		w.U16(protocol.Quantize(f.Pos.Y, radius))
		// color (6 bits, max 39) + kind (2 bits) packed into one byte.
		w.U8(((uint8(f.Kind) & 0x03) << 6) | (f.Color & 0x3f))
		w.Uvarint(uint64(foodWireValue(f.Value)))
	}
	slices.Sort(enc.dropCells)
	w.Uvarint(uint64(len(enc.dropCells)))
	prevCell := int32(0)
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
			// Pellet values never change after spawn, so a known pellet needs
			// nothing (v14 had an always-empty "updates" list for this).
			refs = append(refs, old[i])
			i++
			j++
		}
	}
	sub.foods = append(sub.foods[:0], refs...)
	enc.refs = refs[:0]
	clear(cur)
	enc.pellets = cur[:0]
}
