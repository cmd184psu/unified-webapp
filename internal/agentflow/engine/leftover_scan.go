package engine

import (
	"context"
	"log"
	"sync"
	"time"
)

// Looking through every working copy for leftovers asks git about each of them, which takes seconds in a
// large project, and pages ask for the attention list all the time. So the list uses the last scan, and a
// scan that is getting old is repeated in the background.
const leftoverScanEvery = 10 * time.Minute

type leftoverScan struct {
	mu    sync.Mutex
	at    time.Time
	found []OrphanWorktree
	busy  bool
}

// leftoverWorktrees is OrphanWorktrees from the last scan. Only the first call waits for one.
func (e *Engine) leftoverWorktrees(ctx context.Context) ([]OrphanWorktree, error) {
	scan := &e.leftovers
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if scan.at.IsZero() {
		found, err := e.OrphanWorktrees(ctx)
		if err != nil {
			return nil, err
		}
		scan.at, scan.found = e.deps.Clock(), found
		return found, nil
	}
	if !scan.busy && e.deps.Clock().Sub(scan.at) >= leftoverScanEvery {
		bg, finish, err := e.checkJobs.begin(ctx)
		if err == nil {
			scan.busy = true
			go e.rescanLeftovers(bg, finish)
		}
	}
	return scan.found, nil
}

func (e *Engine) rescanLeftovers(ctx context.Context, finish func()) {
	defer finish()
	found, err := e.OrphanWorktrees(ctx)
	scan := &e.leftovers
	scan.mu.Lock()
	defer scan.mu.Unlock()
	scan.busy, scan.at = false, e.deps.Clock()
	if err != nil {
		log.Printf("agentflow: look for leftover working copies: %v", err)
		return
	}
	scan.found = found
}
