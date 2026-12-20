package game

import "math"

// Snake-vs-snake hit testing.
//
// The drawn snake is a chain of capsules with radius radiusForMass. Collisions
// use a smaller radius so a hit is only registered after the snakes have
// visibly entered each other. The dangerous part of a snake is not the whole
// head circle: it is a 120° sector pointing toward the eyes (heading ±60°).
const (
	// snakeCollisionScale scales the drawn body radius down for collision.
	snakeCollisionScale = 0.8
	// maxVisibleOverlap caps how far the drawn shapes may enter each other
	// before a hit is registered. The scaled hitbox normally requires less
	// overlap; for large or grazing contacts the visual-overlap guard fires
	// earlier so the visible penetration never exceeds this many world units.
	maxVisibleOverlap = 10.0
	// headSectorHalfAngle is half of the 120° eye-facing head sector.
	headSectorHalfAngle = math.Pi / 3
	// noseArcSteps approximates the sector's circular arc for nose-vs-nose
	// overlap tests. The resulting sagitta error is < 0.9% of the radius.
	noseArcSteps  = 12
	nosePolyVerts = 2 + noseArcSteps
)

var noseArcLocal [noseArcSteps + 1]Vec2

func init() {
	for i := 0; i <= noseArcSteps; i++ {
		ang := -headSectorHalfAngle + 2*headSectorHalfAngle*float64(i)/noseArcSteps
		noseArcLocal[i] = Vec2{X: math.Cos(ang), Y: math.Sin(ang)}
	}
}

const (
	cos60 = 0.5
	sin60 = 0.86602540378443864676372317075293618347140262690519
)

// sectorSidePoints returns the two arc endpoints of a head sector.
func sectorSidePoints(hx, hy, dx, dy, r float64) (e1x, e1y, e2x, e2y float64) {
	// Rotate the heading by +60° and -60°.
	sx := dx*cos60 - dy*sin60
	sy := dx*sin60 + dy*cos60
	tx := dx*cos60 + dy*sin60
	ty := -dx*sin60 + dy*cos60
	return hx + sx*r, hy + sy*r, hx + tx*r, hy + ty*r
}

// pointSectorDistance returns the distance from point p to the head sector
// (apex h, forward direction d, radius r, half-angle 60°). Points inside the
// sector return 0.
func pointSectorDistance(px, py, hx, hy, dx, dy, r float64) float64 {
	if d, inside := pointSectorArcDistance(px, py, hx, hy, dx, dy, r); inside {
		return d
	}
	e1x, e1y, e2x, e2y := sectorSidePoints(hx, hy, dx, dy, r)
	return pointSectorSideDistance(px, py, hx, hy, e1x, e1y, e2x, e2y)
}

// pointSectorArcDistance handles points within the sector's angle (ok true):
// 0 inside the sector, else the gap to the arc.
func pointSectorArcDistance(px, py, hx, hy, dx, dy, r float64) (float64, bool) {
	vx, vy := px-hx, py-hy
	d2 := vx*vx + vy*vy
	if d2 == 0 {
		return 0, true
	}
	d := math.Sqrt(d2)
	if vx*dx+vy*dy >= cos60*d {
		if d <= r {
			return 0, true
		}
		return d - r, true
	}
	return 0, false
}

// pointSectorSideDistance is the distance to the nearer straight side, for
// points outside the sector's angle; e1/e2 come from sectorSidePoints.
func pointSectorSideDistance(px, py, hx, hy, e1x, e1y, e2x, e2y float64) float64 {
	d1 := pointSegmentDistance(px, py, hx, hy, e1x, e1y)
	d2s := pointSegmentDistance(px, py, hx, hy, e2x, e2y)
	if d2s < d1 {
		return d2s
	}
	return d1
}

func orient2d(ax, ay, bx, by, cx, cy float64) float64 {
	return (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
}

func onSegment(ax, ay, bx, by, px, py float64) bool {
	const eps = 1e-9
	return px >= math.Min(ax, bx)-eps && px <= math.Max(ax, bx)+eps &&
		py >= math.Min(ay, by)-eps && py <= math.Max(ay, by)+eps
}

func segmentsIntersect(ax, ay, bx, by, cx, cy, dx, dy float64) bool {
	o1 := orient2d(ax, ay, bx, by, cx, cy)
	o2 := orient2d(ax, ay, bx, by, dx, dy)
	o3 := orient2d(cx, cy, dx, dy, ax, ay)
	o4 := orient2d(cx, cy, dx, dy, bx, by)
	const eps = 1e-9
	if ((o1 > eps && o2 < -eps) || (o1 < -eps && o2 > eps)) &&
		((o3 > eps && o4 < -eps) || (o3 < -eps && o4 > eps)) {
		return true
	}
	if math.Abs(o1) <= eps && onSegment(ax, ay, bx, by, cx, cy) {
		return true
	}
	if math.Abs(o2) <= eps && onSegment(ax, ay, bx, by, dx, dy) {
		return true
	}
	if math.Abs(o3) <= eps && onSegment(cx, cy, dx, dy, ax, ay) {
		return true
	}
	if math.Abs(o4) <= eps && onSegment(cx, cy, dx, dy, bx, by) {
		return true
	}
	return false
}

func segmentSegmentDistance(ax, ay, bx, by, cx, cy, dx, dy float64) float64 {
	if segmentsIntersect(ax, ay, bx, by, cx, cy, dx, dy) {
		return 0
	}
	d := pointSegmentDistance(ax, ay, cx, cy, dx, dy)
	if v := pointSegmentDistance(bx, by, cx, cy, dx, dy); v < d {
		d = v
	}
	if v := pointSegmentDistance(cx, cy, ax, ay, bx, by); v < d {
		d = v
	}
	if v := pointSegmentDistance(dx, dy, ax, ay, bx, by); v < d {
		d = v
	}
	return d
}

// sectorSegmentDistance returns the distance from segment a-b to the head
// sector (apex h, forward direction d, radius r, half-angle 60°).
func sectorSegmentDistance(hx, hy, dx, dy, r, ax, ay, bx, by float64) float64 {
	// The side points are needed at least once below: compute them once
	// instead of up to three times.
	e1x, e1y, e2x, e2y := sectorSidePoints(hx, hy, dx, dy, r)
	dmin, inside := pointSectorArcDistance(ax, ay, hx, hy, dx, dy, r)
	if !inside {
		dmin = pointSectorSideDistance(ax, ay, hx, hy, e1x, e1y, e2x, e2y)
	}
	if dmin == 0 {
		return 0
	}
	v, inside := pointSectorArcDistance(bx, by, hx, hy, dx, dy, r)
	if !inside {
		v = pointSectorSideDistance(bx, by, hx, hy, e1x, e1y, e2x, e2y)
	}
	if v < dmin {
		dmin = v
	}
	if v := segmentSegmentDistance(ax, ay, bx, by, hx, hy, e1x, e1y); v < dmin {
		dmin = v
	}
	if v := segmentSegmentDistance(ax, ay, bx, by, hx, hy, e2x, e2y); v < dmin {
		dmin = v
	}
	// The circular arc part of the boundary is nearest along the ray from the
	// apex through the foot of the perpendicular on the segment.
	fx, fy := closestPointOnSegment(hx, hy, ax, ay, bx, by)
	vx, vy := fx-hx, fy-hy
	fd2 := vx*vx + vy*vy
	if fd2 > 1e-18 {
		fd := math.Sqrt(fd2)
		if vx*dx+vy*dy >= cos60*fd {
			gap := fd - r
			if gap <= 0 {
				return 0
			}
			if gap < dmin {
				dmin = gap
			}
		}
	}
	return dmin
}

func fillNosePolygon(p *[nosePolyVerts]Vec2, hx, hy, dx, dy, r float64) {
	p[0] = Vec2{X: hx, Y: hy}
	for i := 0; i <= noseArcSteps; i++ {
		lx, ly := noseArcLocal[i].X, noseArcLocal[i].Y
		p[1+i] = Vec2{
			X: hx + (dx*lx-dy*ly)*r,
			Y: hy + (dx*ly+dy*lx)*r,
		}
	}
}

func satAxesOverlap(a, b *[nosePolyVerts]Vec2) bool {
	const n = nosePolyVerts
	for i := 0; i < n; i++ {
		j := i + 1
		if j == n {
			j = 0
		}
		ex, ey := a[j].X-a[i].X, a[j].Y-a[i].Y
		if ex == 0 && ey == 0 {
			continue
		}
		// Edge normal.
		nx, ny := -ey, ex
		minA, maxA := a[0].X*nx+a[0].Y*ny, a[0].X*nx+a[0].Y*ny
		for k := 1; k < n; k++ {
			pr := a[k].X*nx + a[k].Y*ny
			if pr < minA {
				minA = pr
			} else if pr > maxA {
				maxA = pr
			}
		}
		minB, maxB := b[0].X*nx+b[0].Y*ny, b[0].X*nx+b[0].Y*ny
		for k := 1; k < n; k++ {
			pr := b[k].X*nx + b[k].Y*ny
			if pr < minB {
				minB = pr
			} else if pr > maxB {
				maxB = pr
			}
		}
		if maxA < minB || maxB < minA {
			return false
		}
	}
	return true
}

// coverSectorRadius returns the 120° sector radius used by the visual-overlap
// guard. It only fires once the drawn shapes overlap by maxVisibleOverlap; the
// radius is chosen so a 120° sector still reaches the contact at that depth
// even for the widest grazing geometry, including the largest snakes.
func coverSectorRadius(r float64) float64 {
	cover := (r - maxVisibleOverlap/2) / sin60
	if cover < r {
		return r
	}
	return cover
}

// noseSectorsOverlap reports whether two 120° eye-facing head sectors
// intersect. Each sector is centered at its head, points along its heading and
// has radius r (the scaled collision radius of that snake).
func noseSectorsOverlap(ax, ay, adx, ady, ar, bx, by, bdx, bdy, br float64) bool {
	reach := ar + br
	dx, dy := ax-bx, ay-by
	if dx*dx+dy*dy > reach*reach {
		return false
	}
	var pa, pb [nosePolyVerts]Vec2
	fillNosePolygon(&pa, ax, ay, adx, ady, ar)
	fillNosePolygon(&pb, bx, by, bdx, bdy, br)
	return satAxesOverlap(&pa, &pb) && satAxesOverlap(&pb, &pa)
}
