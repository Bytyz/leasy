package game

import (
	"math"
	"slices"
)

// Both spatial indexes are dense arrays of cells covering the full configured
// arena (plus a margin). The arena is bounded, so a flat array beats a hash
// map: no hashing, no map growth, and cells are cache friendly. Positions
// outside the covered square are clamped into the border cells, which keeps
// queries correct (only slower) for anything that drifts past the edge.

type gridGeom struct {
	cellSize float64
	origin   float64 // world coordinate of the low edge of cell 0
	n        int     // cells per axis
}

func newGridGeom(cellSize, halfExtent float64) gridGeom {
	n := int(math.Ceil(2*halfExtent/cellSize)) + 2
	if n < 1 {
		n = 1
	}
	return gridGeom{cellSize: cellSize, origin: -halfExtent - cellSize, n: n}
}

func (g gridGeom) coord(v float64) int {
	c := int(math.Floor((v - g.origin) / g.cellSize))
	if c < 0 {
		return 0
	}
	if c >= g.n {
		return g.n - 1
	}
	return c
}

func (g gridGeom) index(x, y float64) int {
	return g.coord(y)*g.n + g.coord(x)
}

// span returns the inclusive cell range covering [x-r, x+r] x [y-r, y+r],
// widened by pad cells on every side.
func (g gridGeom) span(x, y, r float64, pad int) (x0, x1, y0, y1 int) {
	x0 = clampInt(g.coord(x-r)-pad, 0, g.n-1)
	x1 = clampInt(g.coord(x+r)+pad, 0, g.n-1)
	y0 = clampInt(g.coord(y-r)-pad, 0, g.n-1)
	y1 = clampInt(g.coord(y+r)+pad, 0, g.n-1)
	return
}

// cellTouchesCircle reports whether cell (cx, cy) intersects the circle.
func (g gridGeom) cellTouchesCircle(cx, cy int, x, y, r float64) bool {
	minX := g.origin + float64(cx)*g.cellSize
	minY := g.origin + float64(cy)*g.cellSize
	nx := clamp(x, minX, minX+g.cellSize)
	ny := clamp(y, minY, minY+g.cellSize)
	dx, dy := x-nx, y-ny
	return dx*dx+dy*dy <= r*r
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---- food ----

type foodCell struct {
	foods []*Food
	// sorted is foods ordered by ID, refreshed by sortDirty before each
	// snapshot phase so viewers diff against it without sorting per viewer.
	sorted []*Food
	dirty  bool
}

type foodGrid struct {
	gridGeom
	cells []foodCell
	// versions[i] changes whenever a pellet is added to or removed from cell
	// i. Snapshot food sync compares it with the version a viewer last saw.
	// Kept apart from cells: every viewer reads all versions in its view, and
	// a dense array serves 16 cells per cache line.
	versions []uint32
	dirty    []int32 // cells changed since the last sortDirty
}

func (g *foodGrid) markDirty(idx int32, c *foodCell) {
	g.versions[idx]++
	if !c.dirty {
		c.dirty = true
		g.dirty = append(g.dirty, idx)
	}
}

// sortDirty refreshes the ID-sorted copy of every cell changed since the
// last call. It runs on the arena goroutine; snapshot workers only read.
func (g *foodGrid) sortDirty() {
	for _, idx := range g.dirty {
		c := &g.cells[idx]
		c.dirty = false
		clear(c.sorted)
		c.sorted = append(c.sorted[:0], c.foods...)
		slices.SortFunc(c.sorted, func(x, y *Food) int {
			switch {
			case x.ID < y.ID:
				return -1
			case x.ID > y.ID:
				return 1
			}
			return 0
		})
	}
	g.dirty = g.dirty[:0]
}

func newFoodGrid(cellSize, halfExtent float64) *foodGrid {
	geom := newGridGeom(cellSize, halfExtent)
	return &foodGrid{
		gridGeom: geom,
		cells:    make([]foodCell, geom.n*geom.n),
		versions: make([]uint32, geom.n*geom.n),
	}
}

func (g *foodGrid) insert(f *Food) {
	idx := g.index(f.Pos.X, f.Pos.Y)
	c := &g.cells[idx]
	f.cell = int32(idx)
	f.cidx = int32(len(c.foods))
	c.foods = append(c.foods, f)
	g.markDirty(int32(idx), c)
}

// remove deletes f from its cell in O(1) (swap with the last entry).
func (g *foodGrid) remove(f *Food) {
	if f.cell < 0 {
		return
	}
	c := &g.cells[f.cell]
	last := len(c.foods) - 1
	if i := int(f.cidx); i >= 0 && i <= last && c.foods[i] == f {
		moved := c.foods[last]
		c.foods[i] = moved
		moved.cidx = int32(i)
		c.foods[last] = nil
		c.foods = c.foods[:last]
		g.markDirty(f.cell, c)
	}
	f.cell = -1
	f.cidx = -1
}

func (g *foodGrid) countWithin(x, y, radius float64) int {
	if radius <= 0 {
		return 0
	}
	x0, x1, y0, y1 := g.span(x, y, radius, 0)
	r2 := radius * radius
	p := Vec2{x, y}
	count := 0
	for cy := y0; cy <= y1; cy++ {
		row := cy * g.n
		for cx := x0; cx <= x1; cx++ {
			for _, f := range g.cells[row+cx].foods {
				if dist2(p, f.Pos) <= r2 {
					count++
				}
			}
		}
	}
	return count
}

func (g *foodGrid) query(x, y, radius float64, dst []*Food) []*Food {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	x0, x1, y0, y1 := g.span(x, y, radius, 0)
	r2 := radius * radius
	p := Vec2{x, y}
	for cy := y0; cy <= y1; cy++ {
		row := cy * g.n
		for cx := x0; cx <= x1; cx++ {
			for _, f := range g.cells[row+cx].foods {
				if dist2(p, f.Pos) <= r2 {
					dst = append(dst, f)
				}
			}
		}
	}
	return dst
}

// ---- snake segments ----

// segSpine is a stored segment. It is rewritten for every spine segment each
// tick, so it holds only what queries need: 40 bytes instead of segEntry's 56.
type segSpine struct {
	id     uint32
	slot   int32 // index of the snake in Arena.order, ^index for the head point
	x1, y1 float64
	x2, y2 float64
}

func (e *segSpine) entry(dist float64) segEntry {
	slot, head := e.slot, false
	if slot < 0 {
		slot, head = ^slot, true
	}
	return segEntry{SnakeID: e.id, Slot: slot, X1: e.x1, Y1: e.y1, X2: e.x2, Y2: e.y2, Head: head, Dist: dist}
}

// segEntry is a query result.
type segEntry struct {
	SnakeID uint32
	Slot    int32 // index of the snake in Arena.order when it was indexed
	X1, Y1  float64
	X2, Y2  float64
	Head    bool
	Dist    float64
}

type segGrid struct {
	gridGeom
	cells [][]segSpine
}

func newSegGrid(cellSize, halfExtent float64) *segGrid {
	geom := newGridGeom(cellSize, halfExtent)
	return &segGrid{gridGeom: geom, cells: make([][]segSpine, geom.n*geom.n)}
}

func (g *segGrid) reset() {
	for i := range g.cells {
		g.cells[i] = g.cells[i][:0]
	}
}

func (g *segGrid) insertSegment(id uint32, slot int32, a, b Vec2, head bool) {
	if head {
		slot = ^slot
	}
	k := g.index((a.X+b.X)*0.5, (a.Y+b.Y)*0.5)
	g.cells[k] = append(g.cells[k], segSpine{id: id, slot: slot, x1: a.X, y1: a.Y, x2: b.X, y2: b.Y})
}

// query returns every segment whose capsule spine is within radius of (x, y).
// One extra ring of cells covers segments whose midpoint is just outside the
// query square even though an endpoint is inside it.
func (g *segGrid) query(x, y, radius float64, dst []segEntry) []segEntry {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	x0, x1, y0, y1 := g.span(x, y, radius, 1)
	for cy := y0; cy <= y1; cy++ {
		row := cy * g.n
		for cx := x0; cx <= x1; cx++ {
			cell := g.cells[row+cx]
			for i := range cell {
				e := &cell[i]
				d := pointSegmentDistance(x, y, e.x1, e.y1, e.x2, e.y2)
				if d <= radius {
					dst = append(dst, e.entry(d))
				}
			}
		}
	}
	return dst
}

// minDistance returns the smallest spine distance from (x, y) to a segment
// within radius whose snake passes alive, or +Inf. It equals the minimum of
// query's Dist values (same pointSegmentDistance) but builds no list and
// skips segments whose bounding box is already farther than the best hit.
// Once a distance <= floor is found it returns early with that distance:
// callers that only care whether the minimum beats floor need no more.
func (g *segGrid) minDistance(x, y, radius, floor float64, alive func(uint32) bool) float64 {
	best := math.Inf(1)
	if radius <= 0 {
		return best
	}
	bound := radius
	// The bounding box distance is a lower bound of the spine distance; the
	// small slack keeps float rounding from pruning an exact tie.
	limit := bound*bound*(1+1e-9) + 1e-9
	x0, x1, y0, y1 := g.span(x, y, radius, 1)
	for cy := y0; cy <= y1; cy++ {
		row := cy * g.n
		for cx := x0; cx <= x1; cx++ {
			cell := g.cells[row+cx]
			for i := range cell {
				e := &cell[i]
				lo, hi := e.x1, e.x2
				if lo > hi {
					lo, hi = hi, lo
				}
				bx := 0.0
				if x < lo {
					bx = lo - x
				} else if x > hi {
					bx = x - hi
				}
				lo, hi = e.y1, e.y2
				if lo > hi {
					lo, hi = hi, lo
				}
				by := 0.0
				if y < lo {
					by = lo - y
				} else if y > hi {
					by = y - hi
				}
				if bx*bx+by*by > limit {
					continue
				}
				d := pointSegmentDistance(x, y, e.x1, e.y1, e.x2, e.y2)
				if d <= bound && d < best && alive(e.id) {
					if d <= floor {
						return d
					}
					best = d
					bound = d
					limit = bound*bound*(1+1e-9) + 1e-9
				}
			}
		}
	}
	return best
}

// queryHeads is query restricted to head entries: body segments are skipped
// before any distance is computed. Orb pickup only ever reacts to heads.
func (g *segGrid) queryHeads(x, y, radius float64, dst []segEntry) []segEntry {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	x0, x1, y0, y1 := g.span(x, y, radius, 1)
	for cy := y0; cy <= y1; cy++ {
		row := cy * g.n
		for cx := x0; cx <= x1; cx++ {
			cell := g.cells[row+cx]
			for i := range cell {
				e := &cell[i]
				if e.slot >= 0 {
					continue // not a head entry
				}
				d := pointSegmentDistance(x, y, e.x1, e.y1, e.x2, e.y2)
				if d <= radius {
					dst = append(dst, e.entry(d))
				}
			}
		}
	}
	return dst
}
