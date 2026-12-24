package engine

import (
	"context"
	"log"
	"sync"
	"time"
)

// Looking through every working copy for leftovers asks git about each of them, which takes seconds, and pages
// ask for the attention list all the time. So the list uses the last scan, and scans run in the background.
const leftoverScanEvery = 10 * time.Minute

type leftoverScan struct {
	mu    sync.Mutex
	at    time.Time
	found []OrphanWorktree
	busy  bool
}

// leftoverWorktrees is OrphanWorktrees from the last scan. Nobody waits for one: until the first scan after a
// start is done, there are none to show.
func (e *Engine) leftoverWorktrees(ctx context.Context) []OrphanWorktree {
	scan := &e.leftovers
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if !scan.busy && e.deps.Clock().Sub(scan.at) >= leftoverScanEvery {
		bg, finish, err := e.checkJobs.begin(ctx)
		if err == nil {
			scan.busy = true
			go e.rescanLeftovers(bg, finish)
		}
	}
	return scan.found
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
