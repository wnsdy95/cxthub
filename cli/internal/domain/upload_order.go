package domain

import "container/heap"

// UploadOrder is the order the sessions of a report are uploaded in, by their
// places in it. They go up by when they started, as the report lists them,
// but a sub-session goes up after the session that spawned it: the server
// reads the spawn point in the parent's report. A session counts as started
// with the first record it alone holds, so a parent that another session was
// resumed or forked from can come after what it spawned.
//
// A session that holds copies of another's records goes up after that one in
// any case, since a run asks whether those records are on the server. Where
// both rules cannot be kept, only this one is: of sessions that wait for each
// other in a circle, one that waits only for its parent goes before it.
func UploadOrder(sessions []SegmentedSession) []int {
	at := make(map[string]int, len(sessions))
	for index, session := range sessions {
		at[CollectorSessionKey(session.Provider, session.ID)] = index
	}
	// waits counts the sessions each one waits for: the ones it
	// holds copies of, and its parent.
	waits, waiting := make([]int, len(sessions)), make([][]int, len(sessions))
	owners, parent := make([][]int, len(sessions)), make([]int, len(sessions))
	after := func(index int, provider ProviderKind, id string) int {
		other, ok := at[CollectorSessionKey(provider, id)]
		if !ok || other == index {
			return -1
		}
		waits[index]++
		waiting[other] = append(waiting[other], index)
		return other
	}
	for index, session := range sessions {
		for _, owner := range session.CopiedFrom {
			if other := after(index, session.Provider, owner); other >= 0 {
				owners[index] = append(owners[index], other)
			}
		}
		parent[index] = -1
		if session.Parent != "" {
			parent[index] = after(index, session.Provider, session.Parent)
		}
	}
	ready := &placeHeap{}
	for index := range sessions {
		if waits[index] == 0 {
			heap.Push(ready, index)
		}
	}
	order, done := make([]int, 0, len(sessions)), make([]bool, len(sessions))
	// awaited is a session this one waits for, first one whose records it
	// holds; only a session that waits for its parent alone gives its parent.
	awaited := func(index int) (other int, isParent bool) {
		for len(owners[index]) > 0 && done[owners[index][0]] {
			owners[index] = owners[index][1:]
		}
		if len(owners[index]) > 0 {
			return owners[index][0], false
		}
		return parent[index], true
	}
	// inCircle follows from a session the ones each waits for until it comes
	// to one a second time, and gives the first of that circle that waits
	// only for its parent, or else the first of it.
	inCircle := func(from int) int {
		met, path := map[int]int{}, []int{}
		for index := from; ; index, _ = awaited(index) {
			if start, again := met[index]; again {
				path = path[start:]
				break
			}
			met[index] = len(path)
			path = append(path, index)
		}
		first, free := path[0], -1
		for _, index := range path {
			first = min(first, index)
			if _, isParent := awaited(index); isParent && (free < 0 || index < free) {
				free = index
			}
		}
		if free >= 0 {
			return free
		}
		return first
	}
	for first := 0; len(order) < len(sessions); {
		var next int
		if ready.Len() > 0 {
			next = heap.Pop(ready).(int)
		} else {
			// Every session that is left waits for another one that is.
			for done[first] {
				first++
			}
			next = inCircle(first)
		}
		order, done[next] = append(order, next), true
		for _, index := range waiting[next] {
			if waits[index]--; waits[index] == 0 && !done[index] {
				heap.Push(ready, index)
			}
		}
	}
	return order
}

// placeHeap gives the lowest place first.
type placeHeap []int

func (h placeHeap) Len() int           { return len(h) }
func (h placeHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h placeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *placeHeap) Push(place any)    { *h = append(*h, place.(int)) }
func (h *placeHeap) Pop() any {
	last := len(*h) - 1
	place := (*h)[last]
	*h = (*h)[:last]
	return place
}
