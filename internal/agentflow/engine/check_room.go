package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// checkRoom is the room for checks on this computer: as many run at once as the owner allows (verify_slots). Checks
// that other nodes run take none of it, and those this computer runs for other nodes have a limit of their own.
type checkRoom struct {
	e         *Engine
	mu        sync.Mutex
	running   map[*checkPlace]RunningCheck
	tracked   map[int]TrackedCommand
	notices   []MemoryLimitNotice
	limitHits map[string]int
}

// RunningCheck is a check that this computer runs now.
type RunningCheck struct {
	Project string `json:"project"`
	Name    string `json:"name"`          // what is checked
	For     string `json:"for,omitempty"` // the node whose build it is, when it is not this one's
	Since   int64  `json:"since"`
}

// checkPlace is one check's place in the room.
type checkPlace struct {
	room   *checkRoom
	what   RunningCheck
	stop   context.CancelCauseFunc
	turned int // how often the check had to leave
}

// checkMemory is what must be free, on top of what stays free, before a check starts: it needs some itself.
const checkMemory = gib

// turnsOut is how often a check may have to leave for want of memory before AF gives up on running it here.
const turnsOut = 3

// roomAsk is how often a waiting check looks whether there is room.
const roomAsk = time.Second

// place is the place for a check of this node's own builds.
func (r *checkRoom) place(project, name string) *checkPlace {
	return &checkPlace{room: r, what: RunningCheck{Project: project, Name: name}}
}

// Enter waits for room. The context it returns ends when the check has to leave, because memory gets short. Every
// Enter without an error needs a Leave.
func (p *checkPlace) Enter(ctx context.Context) (context.Context, error) {
	if p.turned >= turnsOut {
		return nil, fmt.Errorf("this check was stopped %d times because the computer ran short of memory", p.turned)
	}
	inRoom, stop := context.WithCancelCause(ctx)
	p.room.setStop(p, stop)
	for {
		set, err := p.room.e.deps.Store.GetSettings(ctx)
		if err == nil && p.room.take(p, set) {
			return inRoom, nil
		}
		if err == nil {
			err = pauseFor(ctx, roomAsk)
		}
		if err != nil {
			stop(nil)
			return nil, err
		}
	}
}

func (p *checkPlace) Leave() {
	p.stop(nil)
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	delete(p.room.running, p)
}

// setStop keeps the place's room context cancel func where the memory watch can find it.
func (r *checkRoom) setStop(p *checkPlace, stop context.CancelCauseFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p.stop = stop
}

// stopCheck ends the place's room context with cause, so the check fails with that cause and does not run again.
func (p *checkPlace) stopCheck(cause error) {
	p.room.mu.Lock()
	stop := p.stop
	p.room.mu.Unlock()
	if stop != nil {
		stop(cause)
	}
}

// clearOne makes the newest check leave, and says which one that was.
func (r *checkRoom) clearOne() (RunningCheck, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var newest *checkPlace
	for p, what := range r.running {
		if newest == nil || olderCheck(r.running[newest], what) < 0 {
			newest = p
		}
	}
	if newest == nil {
		return RunningCheck{}, false
	}
	what := r.running[newest]
	newest.turned++
	newest.stop(nil)
	delete(r.running, newest)
	return what, true
}

func (r *checkRoom) take(p *checkPlace, set store.Settings) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.what.For == "" && r.own() >= set.VerifySlots || shortOfMemory(set, r.e.InUse(), checkMemory) {
		return false
	}
	if r.running == nil {
		r.running = map[*checkPlace]RunningCheck{}
	}
	what := p.what
	what.Since = r.e.deps.Clock().UnixMilli()
	r.running[p] = what
	return true
}

// own counts the running checks of this node's builds. The caller holds mu.
func (r *checkRoom) own() int {
	n := 0
	for _, what := range r.running {
		if what.For == "" {
			n++
		}
	}
	return n
}

// free says whether a check could start here now.
func (r *checkRoom) free(ctx context.Context) bool {
	set, err := r.e.deps.Store.GetSettings(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	return err != nil || r.own() < set.VerifySlots && !shortOfMemory(set, r.e.InUse(), checkMemory)
}

// RunningChecks are the checks this computer runs now, the oldest first.
func (e *Engine) RunningChecks() []RunningCheck {
	e.room.mu.Lock()
	defer e.room.mu.Unlock()
	return slices.SortedFunc(maps.Values(e.room.running), olderCheck)
}

func olderCheck(a, b RunningCheck) int {
	return cmp.Or(cmp.Compare(a.Since, b.Since), cmp.Compare(a.Name, b.Name))
}

// checkName is how a check of a task is called on the pages.
func checkName(t model.Task) string { return cmp.Or(t.Title, t.Key) }

// pauseFor waits, and stops waiting when ctx ends.
func pauseFor(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
