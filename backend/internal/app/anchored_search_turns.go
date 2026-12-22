package app

import (
	"context"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const (
	// anchoredSearchTurnWait is how long a search waits for the earlier ones
	// of the same person.
	anchoredSearchTurnWait = 3 * time.Second
	// anchoredSearchTurnQueue is how many searches of one person wait at
	// once; the next one is refused.
	anchoredSearchTurnQueue = 4
	// The readers who are not signed in cannot be told apart, and share
	// more turns and more places to wait.
	anchoredSearchOpenTurns = 4
	anchoredSearchOpenQueue = 32
)

// anchoredSearchTurns has the searches of one person run one after another: a
// client that sends many at once (an agent's retries) cannot hold several
// database connections, and one that was typed while the earlier one ends is
// answered after it. The zero value is ready for use.
type anchoredSearchTurns struct {
	mu     sync.Mutex
	people map[string]*anchoredSearchTurn
}

type anchoredSearchTurn struct {
	places  chan struct{}
	present int
}

// enter waits for the person's turn, and answers domain.ErrSearchBusy when it
// does not come in time. The caller ends the turn with the function returned.
func (t *anchoredSearchTurns) enter(ctx context.Context, actor string) (func(), error) {
	places, queue := 1, anchoredSearchTurnQueue
	if actor == "" {
		places, queue = anchoredSearchOpenTurns, anchoredSearchOpenQueue
	}
	t.mu.Lock()
	turn := t.people[actor]
	if turn == nil {
		turn = &anchoredSearchTurn{places: make(chan struct{}, places)}
		if t.people == nil {
			t.people = map[string]*anchoredSearchTurn{}
		}
		t.people[actor] = turn
	}
	if turn.present >= places+queue {
		t.mu.Unlock()
		return nil, domain.ErrSearchBusy
	}
	turn.present++
	t.mu.Unlock()
	depart := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if turn.present--; turn.present == 0 {
			delete(t.people, actor)
		}
	}
	wait := time.NewTimer(anchoredSearchTurnWait)
	defer wait.Stop()
	select {
	case turn.places <- struct{}{}:
		return func() { <-turn.places; depart() }, nil
	case <-ctx.Done():
		depart()
		return nil, ctx.Err()
	case <-wait.C:
		depart()
		return nil, domain.ErrSearchBusy
	}
}
