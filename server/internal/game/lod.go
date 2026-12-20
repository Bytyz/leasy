package game

import (
	"math"
	"sync"

	"leasy/server/internal/protocol"
)

// Body seeds (the full outline a viewer gets the first time it sees a snake,
// see writeRemote) are simplified once per snake, detail level and tick, then
// shared by every viewer that needs one in that tick.

const lodLevels = 3

type bodyLOD struct {
	mu    sync.Mutex
	stamp uint64  // tick+1 when pts was computed; 0 = never
	pts   []int32 // Q2 x,y pairs from just behind the previous trail point to the oldest kept point
	arc   uint32  // true trail arc length covered by the outline, in 1/2 units
}

type lodScratch struct {
	kept []bool
	idx  []int
	src  []Vec2
}

// lodLevelForDist picks the detail level for a snake whose nearest body point
// is dist2 (squared) away from the viewer.
func lodLevelForDist(dist2 float64) int {
	switch {
	case dist2 < 750*750:
		return 0
	case dist2 < 1400*1400:
		return 1
	default:
		return 2
	}
}

// lodBudget returns the point cap and geometric tolerance per level. Tighter
// tolerances keep bends stable; distant snakes still use fewer points. Only
// seeds use it: afterwards the client extends the trail with exact points.
func lodBudget(level int, radius float64) (maxPoints int, tolerance float64) {
	switch level {
	case 0:
		return 120, math.Max(0.75, radius*0.08)
	case 1:
		return 80, math.Max(1.0, radius*0.14)
	default:
		return 48, math.Max(1.3, radius*0.24)
	}
}

// seedOutline returns the cached seed outline of s at the given level,
// computing it on first use in the current tick. It simplifies the head trail
// from the point before the head back over the body (plus the growth it may
// still need) and records the true arc length it spans, so the client can
// place body samples along it at the right distances. Safe for concurrent use
// by snapshot workers; the result must not be modified and is valid until the
// next tick.
func (a *Arena) seedOutline(s *Snake, level int, sc *lodScratch) *bodyLOD {
	l := &s.lod[level]
	stamp := a.tick + 1
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stamp == stamp {
		return l
	}
	l.stamp = stamp
	l.pts = l.pts[:0]
	l.arc = 0
	t := s.Trail
	n := len(t)
	if n < 3 {
		return l
	}
	// Cover the same trail window trimTrail keeps: a fast-growing body may
	// catch up to the seeded trail within a few snapshots, and a shorter seed
	// would pin the client's tail before the server's and desync the spine.
	limit := math.Max(s.BodyLen, a.bodyLengthForMass(s.Mass))*1.25 + 100
	src := append(sc.src[:0], t[n-2])
	arc := 0.0
	for i := n - 3; i >= 0; i-- {
		arc += t[i+1].Sub(t[i]).Len()
		src = append(src, t[i])
		if arc >= limit {
			break
		}
	}
	sc.src = src
	maxPts, tol := lodBudget(level, s.Radius(a.cfg))
	sc.kept, sc.idx = simplifyBodyIndices(src, maxPts, tol, sc.kept, sc.idx)
	for _, i := range sc.idx {
		l.pts = append(l.pts, protocol.Q2(src[i].X), protocol.Q2(src[i].Y))
	}
	l.arc = uint32(math.Round(arc * 2))
	return l
}

type rdpSpan struct{ a, b int }

// rdpMark marks vertices kept by Ramer-Douglas-Peucker and returns how many
// vertices after the head (index 0) were kept.
func rdpMark(segments []Vec2, tolerance float64, kept []bool) int {
	n := len(segments)
	for i := range kept {
		kept[i] = false
	}
	kept[0] = true
	kept[n-1] = true
	var stackBuf [256]rdpSpan
	stack := stackBuf[:0]
	stack = append(stack, rdpSpan{0, n - 1})
	for len(stack) > 0 {
		sp := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if sp.b <= sp.a+1 {
			continue
		}
		a, b := segments[sp.a], segments[sp.b]
		maxDist := -1.0
		maxIdx := -1
		for i := sp.a + 1; i < sp.b; i++ {
			d := pointSegmentDistance(segments[i].X, segments[i].Y, a.X, a.Y, b.X, b.Y)
			if d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist > tolerance {
			kept[maxIdx] = true
			stack = append(stack, rdpSpan{sp.a, maxIdx}, rdpSpan{maxIdx, sp.b})
		}
	}
	count := 0
	for i := 1; i < n; i++ {
		if kept[i] {
			count++
		}
	}
	return count
}

// simplifyBodyIndices selects spine indices (neck..tail, excluding the head
// which is encoded separately) so the outline stays within tolerance of the
// dense spine used for collisions. If the tolerance needs more than maxPoints
// points, it is relaxed just enough to fit the cap.
func simplifyBodyIndices(segments []Vec2, maxPoints int, tolerance float64, kept []bool, dst []int) ([]bool, []int) {
	n := len(segments)
	if dst == nil {
		dst = make([]int, 0, 32)
	}
	dst = dst[:0]
	if n <= 1 || maxPoints <= 0 {
		return kept, dst
	}
	if len(kept) < n {
		kept = make([]bool, n)
	} else {
		kept = kept[:n]
	}
	if maxPoints > n-1 {
		maxPoints = n - 1
	}
	tol := tolerance
	if tol < 0.5 {
		tol = 0.5
	}
	count := rdpMark(segments, tol, kept)
	if count > maxPoints {
		lo := tol
		hi := math.Max(tol*2, 1)
		for {
			c := rdpMark(segments, hi, kept)
			if c <= maxPoints {
				break
			}
			lo = hi
			hi *= 2
			if hi > 1e9 {
				break
			}
		}
		for iter := 0; iter < 8; iter++ {
			mid := (lo + hi) / 2
			if rdpMark(segments, mid, kept) <= maxPoints {
				hi = mid
			} else {
				lo = mid
			}
		}
		rdpMark(segments, hi, kept)
	}
	for i := 1; i < n; i++ {
		if kept[i] {
			dst = append(dst, i)
		}
	}
	return kept, dst
}
