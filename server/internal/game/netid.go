package game

import "math/rand"

// Network IDs: every snake owner (player or bot) gets a 16-bit ID that is
// used on the wire instead of the internal 32-bit ID. It saves two bytes per
// reference and, being random for humans and bots alike, no longer tells
// clients which snakes are bots (bot IDs used to sit at 0x80000000+i).
//
// A freed ID is quarantined for netIDQuarantineTicks before it can be handed
// out again, so a client never confuses a fresh snake with a recently dead
// one (RemoteDeath, leaderboard and snapshot records all use the net ID).

const netIDQuarantineSeconds = 30

type netIDFree struct {
	id    uint16
	until uint64
}

type netIDAlloc struct {
	used       [1 << 16]bool // index 0 is never used (0 = "no snake")
	owner      map[uint32]uint16
	quarantine []netIDFree
	rng        *rand.Rand
}

func newNetIDAlloc(seed int64) *netIDAlloc {
	n := &netIDAlloc{
		owner: make(map[uint32]uint16, 1024),
		rng:   rand.New(rand.NewSource(seed ^ 0x5a17_e1d5)),
	}
	n.used[0] = true
	return n
}

// netIDPreferOwner makes owners with a small internal ID keep it as their
// net ID when free. Only tests enable it (readable expectations); in
// production every net ID is drawn at random, since player IDs are
// sequential and would otherwise stand out from the bots' random ones.
var netIDPreferOwner = false

// get returns owner's net ID, allocating one on first use.
func (n *netIDAlloc) get(owner uint32, tick uint64) uint16 {
	if id, ok := n.owner[owner]; ok {
		return id
	}
	n.release(tick)
	id := uint16(0)
	if netIDPreferOwner && owner > 0 && owner < 1<<16 && !n.used[owner] {
		id = uint16(owner)
	} else {
		for try := 0; try < 64; try++ {
			c := uint16(1 + n.rng.Intn(1<<16-1))
			if !n.used[c] {
				id = c
				break
			}
		}
		if id == 0 {
			start := 1 + n.rng.Intn(1<<16-1)
			for k := 0; k < 1<<16-1; k++ {
				c := uint16(1 + (start-1+k)%(1<<16-1))
				if !n.used[c] {
					id = c
					break
				}
			}
		}
	}
	if id == 0 {
		// Unreachable with MaxPlayers + Bots far below 65535; fall back to a
		// shared ID rather than failing the join.
		id = uint16(1 + n.rng.Intn(1<<16-1))
	}
	n.used[id] = true
	n.owner[owner] = id
	return id
}

// free puts owner's net ID into quarantine.
func (n *netIDAlloc) free(owner uint32, tick, quarantineTicks uint64) {
	id, ok := n.owner[owner]
	if !ok {
		return
	}
	delete(n.owner, owner)
	n.quarantine = append(n.quarantine, netIDFree{id: id, until: tick + quarantineTicks})
}

func (n *netIDAlloc) release(tick uint64) {
	k := 0
	for k < len(n.quarantine) && n.quarantine[k].until <= tick {
		n.used[n.quarantine[k].id] = false
		k++
	}
	if k > 0 {
		n.quarantine = append(n.quarantine[:0], n.quarantine[k:]...)
	}
}

// netID returns the wire ID of the owner of internal ID id (0 if none).
func (a *Arena) netID(id uint32) uint16 {
	if id == 0 {
		return 0
	}
	return a.netIDs.get(id, a.tick)
}

func (a *Arena) freeNetID(id uint32) {
	a.netIDs.free(id, a.tick, uint64(a.cfg.TickRate*netIDQuarantineSeconds))
}

// snakeNetID returns s's wire ID, assigning it if s was registered without
// addSnake (tests and tools build snakes directly).
func (a *Arena) snakeNetID(s *Snake) uint16 {
	if s.netID == 0 {
		s.netID = a.netID(s.ID)
	}
	return s.netID
}
