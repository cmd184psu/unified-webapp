package engine

import (
	"sync"
	"time"
)

// pulse remembers when each running stage last produced anything, so that a page can tell a slow worker
// from a stuck one (U11). It is kept in memory only: after a restart the next output sets it again.
type pulse struct {
	mu   sync.Mutex
	last map[int64]time.Time
}

func (p *pulse) beat(stage int64, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		p.last = map[int64]time.Time{}
	}
	p.last[stage] = at
}

func (p *pulse) forget(stage int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.last, stage)
}

// since is when the stage last produced anything, or its start when it has produced nothing yet (Unix ms).
func (p *pulse) since(stage, started int64) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.last[stage]
	if !ok || at.UnixMilli() < started {
		return started
	}
	return at.UnixMilli()
}
