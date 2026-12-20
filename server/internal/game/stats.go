package game

import (
	"sort"
	"time"
)

// PhaseStats are average milliseconds per tick phase over the last second.
type PhaseStats struct {
	Events    float64 `json:"events"`
	Bots      float64 `json:"bots"`
	Move      float64 `json:"move"`
	Index     float64 `json:"index"`
	Food      float64 `json:"food"`
	Collide   float64 `json:"collide"`
	Snapshots float64 `json:"snapshots"`
}

type Stats struct {
	Players          int        `json:"players"`
	Connected        int        `json:"connected"`
	Snakes           int        `json:"snakes"`
	Mouths           int        `json:"mouths"`
	Orbs             int        `json:"orbs"`
	Food             int        `json:"food"`
	FoodTarget       int        `json:"foodTarget"`
	Tick             uint64     `json:"tick"`
	TickMS           float64    `json:"tickMs"`
	TickAvgMS        float64    `json:"tickAvgMs"`
	TickP95MS        float64    `json:"tickP95Ms"`
	TickP99MS        float64    `json:"tickP99Ms"`
	TickOverBudget   uint64     `json:"tickOverBudget"`
	Phases           PhaseStats `json:"phases"`
	UptimeSeconds    int64      `json:"uptimeSeconds"`
	ArenaRadius      float64    `json:"arenaRadius"`
	Joins            uint64     `json:"joins"`
	Resumes          uint64     `json:"resumes"`
	Deaths           uint64     `json:"deaths"`
	SnapshotsSent    uint64     `json:"snapshotsSent"`
	SnapshotBytes    uint64     `json:"snapshotBytes"`
	SnapshotsDropped uint64     `json:"snapshotsDropped"`
	FoodResyncs      uint64     `json:"foodResyncs"`
	EatRequests      uint64     `json:"eatRequests"`
	EatAccepted      uint64     `json:"eatAccepted"`
	EatRejected      uint64     `json:"eatRejected"`
	EventsDropped    uint64     `json:"eventsDropped"`
	IdleKicks        uint64     `json:"idleKicks"`
	SpawnQueue       int        `json:"spawnQueue"` // joins/respawns waiting for a spawn slot
}

func (a *Arena) Stats() Stats {
	a.statsMu.Lock()
	s := a.stats
	a.statsMu.Unlock()
	s.UptimeSeconds = int64(time.Since(a.startedAt).Seconds())
	s.EventsDropped = a.eventsDropped.Load()
	return s
}

func (a *Arena) updateStats(tickMS float64) {
	a.tickRing[a.tickRingPos] = tickMS
	a.tickRingPos = (a.tickRingPos + 1) % len(a.tickRing)
	if a.tickRingLen < len(a.tickRing) {
		a.tickRingLen++
	}

	avg, p95, p99 := a.stats.TickAvgMS, a.stats.TickP95MS, a.stats.TickP99MS
	if a.tick%uint64(a.cfg.TickRate) == 0 && a.tickRingLen > 0 {
		var buf [240]float64
		n := copy(buf[:], a.tickRing[:a.tickRingLen])
		sum := 0.0
		for i := 0; i < n; i++ {
			sum += buf[i]
		}
		sort.Float64s(buf[:n])
		avg = sum / float64(n)
		p95 = buf[(n-1)*95/100]
		p99 = buf[(n-1)*99/100]
		if a.phaseN > 0 {
			k := float64(a.phaseN)
			acc := a.phaseAcc
			a.phaseAvg = PhaseStats{
				Events: acc.Events / k, Bots: acc.Bots / k, Move: acc.Move / k, Index: acc.Index / k,
				Food: acc.Food / k, Collide: acc.Collide / k, Snapshots: acc.Snapshots / k,
			}
			a.phaseAcc, a.phaseN = PhaseStats{}, 0
		}
	}
	connected := 0
	for _, p := range a.players {
		if p.Conn != nil {
			connected++
		}
	}

	a.statsMu.Lock()
	a.stats = Stats{
		Players:          len(a.players),
		Connected:        connected,
		Snakes:           len(a.snakes),
		Mouths:           len(a.mouths),
		Orbs:             a.aliveOrbCount(),
		Food:             a.foodAlive,
		FoodTarget:       a.foodTarget,
		Tick:             a.tick,
		TickMS:           tickMS,
		TickAvgMS:        avg,
		TickP95MS:        p95,
		TickP99MS:        p99,
		TickOverBudget:   a.tickOverBudget,
		Phases:           a.phaseAvg,
		ArenaRadius:      a.arenaRadius,
		Joins:            a.joins,
		Resumes:          a.resumes,
		Deaths:           a.deathsTotal,
		SnapshotsSent:    a.snapshotsSent,
		SnapshotBytes:    a.snapshotBytes,
		SnapshotsDropped: a.snapshotsDropped,
		FoodResyncs:      a.foodResyncs,
		EatRequests:      a.eatRequests,
		EatAccepted:      a.eatAccepted,
		EatRejected:      a.eatRejected,
		IdleKicks:        a.idleKicks,
		SpawnQueue:       len(a.spawnQueue),
	}
	a.statsMu.Unlock()
}
