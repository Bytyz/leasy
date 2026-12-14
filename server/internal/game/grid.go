package game

import "math"

func gridKey(cx, cy int) int64 {
	return int64(cx)<<32 | int64(uint32(cy))
}

func cellCoord(v, cellSize float64) int {
	return int(math.Floor(v / cellSize))
}

type foodGrid struct {
	cellSize float64
	cells    map[int64][]*Food
}

func newFoodGrid(cellSize float64) *foodGrid {
	return &foodGrid{cellSize: cellSize, cells: make(map[int64][]*Food, 4096)}
}

func (g *foodGrid) insert(f *Food) {
	k := gridKey(cellCoord(f.Pos.X, g.cellSize), cellCoord(f.Pos.Y, g.cellSize))
	g.cells[k] = append(g.cells[k], f)
}

func (g *foodGrid) rebuild(foods []*Food) {
	g.cells = make(map[int64][]*Food, len(foods)/2+16)
	for _, f := range foods {
		if f.Alive {
			g.insert(f)
		}
	}
}

func (g *foodGrid) query(x, y, radius float64, dst []*Food) []*Food {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	x0 := cellCoord(x-radius, g.cellSize)
	x1 := cellCoord(x+radius, g.cellSize)
	y0 := cellCoord(y-radius, g.cellSize)
	y1 := cellCoord(y+radius, g.cellSize)
	r2 := radius * radius
	for cx := x0; cx <= x1; cx++ {
		for cy := y0; cy <= y1; cy++ {
			for _, f := range g.cells[gridKey(cx, cy)] {
				if !f.Alive {
					continue
				}
				if dist2(Vec2{x, y}, f.Pos) <= r2 {
					dst = append(dst, f)
				}
			}
		}
	}
	return dst
}

type segEntry struct {
	SnakeID uint32
	X1, Y1  float64
	X2, Y2  float64
	Head    bool
	Dist    float64
}

type segGrid struct {
	cellSize float64
	cells    map[int64][]segEntry
}

func newSegGrid(cellSize float64) *segGrid {
	return &segGrid{cellSize: cellSize, cells: make(map[int64][]segEntry, 8192)}
}

func (g *segGrid) reset() {
	for k := range g.cells {
		g.cells[k] = g.cells[k][:0]
	}
}

func (g *segGrid) insertSegment(id uint32, a, b Vec2, head bool) {
	mx := (a.X + b.X) * 0.5
	my := (a.Y + b.Y) * 0.5
	k := gridKey(cellCoord(mx, g.cellSize), cellCoord(my, g.cellSize))
	g.cells[k] = append(g.cells[k], segEntry{
		SnakeID: id,
		X1:      a.X,
		Y1:      a.Y,
		X2:      b.X,
		Y2:      b.Y,
		Head:    head,
	})
}

// queryBroad is the cheap variant for area-of-interest snapshots. It filters
// by segment midpoint with a margin, which is enough to decide whether a
// snake is visible; collision queries use the exact capsule distance below.
func (g *segGrid) queryBroad(x, y, radius float64, dst []segEntry) []segEntry {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	x0 := cellCoord(x-radius, g.cellSize) - 1
	x1 := cellCoord(x+radius, g.cellSize) + 1
	y0 := cellCoord(y-radius, g.cellSize) - 1
	y1 := cellCoord(y+radius, g.cellSize) + 1
	r := radius + 64
	r2 := r * r
	for cx := x0; cx <= x1; cx++ {
		for cy := y0; cy <= y1; cy++ {
			for _, e := range g.cells[gridKey(cx, cy)] {
				mx := (e.X1 + e.X2) * 0.5
				my := (e.Y1 + e.Y2) * 0.5
				dx := mx - x
				dy := my - y
				if dx*dx+dy*dy <= r2 {
					e.Dist = math.Hypot(dx, dy)
					dst = append(dst, e)
				}
			}
		}
	}
	return dst
}

func (g *segGrid) query(x, y, radius float64, dst []segEntry) []segEntry {
	dst = dst[:0]
	if radius <= 0 {
		return dst
	}
	// One extra ring of cells covers segments whose midpoint is just outside
	// the query circle even though an endpoint is inside it.
	x0 := cellCoord(x-radius, g.cellSize) - 1
	x1 := cellCoord(x+radius, g.cellSize) + 1
	y0 := cellCoord(y-radius, g.cellSize) - 1
	y1 := cellCoord(y+radius, g.cellSize) + 1
	for cx := x0; cx <= x1; cx++ {
		for cy := y0; cy <= y1; cy++ {
			for _, e := range g.cells[gridKey(cx, cy)] {
				d := pointSegmentDistance(x, y, e.X1, e.Y1, e.X2, e.Y2)
				if d <= radius {
					e.Dist = d
					dst = append(dst, e)
				}
			}
		}
	}
	return dst
}
