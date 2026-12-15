package game

import (
	"math"
	"sync"

	"leasy/server/internal/protocol"
)

// Body outlines are simplified once per snake, detail level and tick, then
// shared by every viewer. Previously the RDP simplification (with a binary
// search on tolerance) ran for every viewer x visible-snake pair.

const lodLevels = 3

type bodyLOD struct {
	mu    sync.Mutex
	stamp uint64   // tick+1 when pts was computed; 0 = never
	pts   []uint16 // quantized x,y pairs, neck..tail
}

type lodScratch struct {
	kept []bool
	idx  []int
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

// lodBudget returns the point cap and geometric tolerance per level. Close
// snakes get a tight tolerance (10% of body radius) so bends match the
// authoritative collision capsules; distant snakes need fewer points because
// their pixels are smaller.
func lodBudget(level int, radius float64) (maxPoints int, tolerance float64) {
	switch level {
	case 0:
		return 112, math.Max(0.8, radius*0.10)
	case 1:
		return 64, math.Max(1.2, radius*0.22)
	default:
		return 28, math.Max(1.6, radius*0.42)
	}
}

// snapshotBodyBudget is kept for callers that think in distances.
func snapshotBodyBudget(dist2, radius float64) (maxPoints int, tolerance float64) {
	return lodBudget(lodLevelForDist(dist2), radius)
}

// bodyPoints returns the cached quantized outline of s at the given level,
// computing it on first use in the current tick. Safe for concurrent use by
// snapshot workers; the returned slice must not be modified and is valid until
// the next tick.
func (a *Arena) bodyPoints(s *Snake, level int, sc *lodScratch) []uint16 {
	l := &s.lod[level]
	stamp := a.tick + 1
	l.mu.Lock()
	if l.stamp != stamp {
		maxPts, tol := lodBudget(level, s.Radius(a.cfg))
		sc.kept, sc.idx = simplifyBodyIndices(s.Segments, maxPts, tol, sc.kept, sc.idx)
		radius := a.cfg.ArenaRadius
		pts := l.pts[:0]
		for _, i := range sc.idx {
			seg := s.Segments[i]
			pts = append(pts, protocol.Quantize(seg.X, radius), protocol.Quantize(seg.Y, radius))
		}
		l.pts = pts
		l.stamp = stamp
	}
	pts := l.pts
	l.mu.Unlock()
	return pts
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
