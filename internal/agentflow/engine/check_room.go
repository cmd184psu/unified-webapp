package engine

import (
	"context"
	"sync"
	"time"
)

// checkRoom is the room for checks on this computer: as many run at once as the owner allows (verify_slots). Checks
// that other nodes run take none of it.
type checkRoom struct {
	e    *Engine
	mu   sync.Mutex
	busy int
}

// roomAsk is how often a waiting check looks whether there is room.
const roomAsk = time.Second

// Enter waits for room. Every Enter without an error needs a Leave.
func (r *checkRoom) Enter(ctx context.Context) error {
	for {
		set, err := r.e.deps.Store.GetSettings(ctx)
		if err != nil {
			return err
		}
		if r.take(set.VerifySlots) {
			return nil
		}
		if err := pauseFor(ctx, roomAsk); err != nil {
			return err
		}
	}
}

func (r *checkRoom) Leave() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy--
}

func (r *checkRoom) take(most int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy >= most {
		return false
	}
	r.busy++
	return true
}

// free says whether a check could start here now.
func (r *checkRoom) free(ctx context.Context) bool {
	set, err := r.e.deps.Store.GetSettings(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	return err != nil || r.busy < set.VerifySlots
}

// pauseFor waits, and stops waiting when ctx ends.
func pauseFor(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
