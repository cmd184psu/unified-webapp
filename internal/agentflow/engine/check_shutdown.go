package engine

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const backendCheckShutdownTimeout = 5 * time.Second

// backendCheckJobs owns the lifetime shared by model checks and reviewer
// evaluations. The same lock admits work and closes admission before draining.
type backendCheckJobs struct {
	mu      sync.Mutex
	running map[context.Context]context.CancelFunc
	drained chan struct{}
}

func (j *backendCheckJobs) begin(request context.Context) (context.Context, func(), error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.drained != nil {
		return nil, nil, fmt.Errorf("%w: backend checks are shutting down", store.ErrConflict)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	if j.running == nil {
		j.running = make(map[context.Context]context.CancelFunc)
	}
	j.running[ctx] = cancel
	return ctx, func() {
		cancel()
		j.mu.Lock()
		defer j.mu.Unlock()
		delete(j.running, ctx)
		if j.drained != nil && len(j.running) == 0 {
			close(j.drained)
		}
	}, nil
}

func (j *backendCheckJobs) stop() <-chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.drained == nil {
		j.drained = make(chan struct{})
		if len(j.running) == 0 {
			close(j.drained)
		}
		for _, cancel := range j.running {
			cancel()
		}
	}
	return j.drained
}

func waitForBackendChecks(drained <-chan struct{}, deadline time.Time) {
	select {
	case <-drained:
		return
	default:
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-drained:
	case <-timer.C:
		log.Printf("agentflow: backend checks did not stop within %s of shutdown", backendCheckShutdownTimeout)
	}
}
