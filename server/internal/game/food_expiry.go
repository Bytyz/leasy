package game

// foodExpiryEntry is a scheduled lifetime event for one high-value pellet.
type foodExpiryEntry struct {
	at   uint64
	food *Food
}

// foodExpiryHeap is a min-heap ordered by expire tick.
type foodExpiryHeap []foodExpiryEntry

func (h *foodExpiryHeap) push(e foodExpiryEntry) {
	*h = append(*h, e)
	i := len(*h) - 1
	for i > 0 {
		parent := (i - 1) / 2
		if (*h)[parent].at <= (*h)[i].at {
			break
		}
		(*h)[parent], (*h)[i] = (*h)[i], (*h)[parent]
		i = parent
	}
}

func (h *foodExpiryHeap) pop() foodExpiryEntry {
	old := *h
	n := len(old)
	top := old[0]
	last := old[n-1]
	old[n-1] = foodExpiryEntry{}
	*h = old[:n-1]
	if n == 1 {
		return top
	}
	(*h)[0] = last
	i, n := 0, len(*h)
	for {
		left := 2*i + 1
		if left >= n {
			break
		}
		smallest := left
		if right := left + 1; right < n && (*h)[right].at < (*h)[left].at {
			smallest = right
		}
		if (*h)[i].at <= (*h)[smallest].at {
			break
		}
		(*h)[i], (*h)[smallest] = (*h)[smallest], (*h)[i]
		i = smallest
	}
	return top
}

// expireFoods removes high-value pellets whose lifetime has elapsed. Pellets
// removed earlier (eaten/trimmed) are simply skipped when their stale heap
// entry reaches the top.
func (a *Arena) expireFoods() {
	for len(a.foodExpiry) > 0 && a.foodExpiry[0].at <= a.tick {
		e := a.foodExpiry.pop()
		if e.food != nil && e.food.Alive && e.food.expireTick == e.at {
			a.removeFood(e.food)
		}
	}
}
