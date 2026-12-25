package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Work that one node does for another: a check (M34) or the writing of a task (M39). The asking node looks for the
// answer every few seconds. Work nobody asks about any more is stopped, so nothing is left behind when a node goes
// away.

const (
	guestAsk       = 2 * time.Second // how often the asking node looks for the answer
	guestForgotten = 2 * time.Minute // how long either node waits for a silent one
)

// guestJob is one piece of work this node does for another one.
type guestJob struct {
	peer    string
	started time.Time
	asked   time.Time
	stop    context.CancelFunc
	answer  guestAnswer
}

// guestJobs are the pieces of work of one kind that this node does for others, by their ids.
type guestJobs struct {
	mu   sync.Mutex
	jobs map[string]*guestJob
}

// guestAnswer is what a node says about work it was asked for.
type guestAnswer struct {
	ID      string                 `json:"id"`
	Why     string                 `json:"why,omitempty"` // why there is no result
	Done    bool                   `json:"done"`
	Results []verify.CommandResult `json:"results,omitempty"` // of a check
	Work    *engine.AwayWork       `json:"work,omitempty"`    // of a step
	Class   runner.ErrClass        `json:"class,omitempty"`   // what kind of fault Why is, for a step
}

// silentError says that a node stopped answering while it worked for this one.
type silentError struct{ err error }

func (e silentError) Error() string { return "it went silent: " + e.err.Error() }

// untilDone asks a node for the answer until there is one. It calls heard whenever the node says it is still at it.
func (a *API) untilDone(ctx context.Context, peer, path string, answer guestAnswer, heard func()) (guestAnswer, error) {
	id, last := answer.ID, time.Now()
	for !answer.Done && answer.Why == "" {
		select {
		case <-ctx.Done():
			return answer, ctx.Err()
		case <-time.After(guestAsk):
		}
		next := guestAnswer{}
		err := a.moveCall(ctx, peer, path, guestAnswer{ID: id}, &next)
		if err != nil && time.Since(last) > guestForgotten {
			return answer, silentError{err}
		}
		if err != nil {
			continue
		}
		answer, last = next, time.Now()
		if heard != nil {
			heard()
		}
	}
	return answer, nil
}

// begin notes a piece of work, unless as many run as this node takes. One that has a name already keeps it.
func (c *guestJobs) begin(job *guestJob, most int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	running := 0
	for _, j := range c.jobs {
		if !j.answer.Done && j.answer.Why == "" {
			running++
		}
	}
	if running >= most {
		return "", false
	}
	if c.jobs == nil {
		c.jobs = map[string]*guestJob{}
	}
	id := cmp.Or(job.answer.ID, rand.Text())
	job.answer.ID, job.started, job.asked = id, time.Now(), time.Now()
	c.jobs[id] = job
	return id, true
}

// ask gives the answer so far to the node that ordered the work.
func (c *guestJobs) ask(id, peer string) guestAnswer {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil || job.peer != peer {
		return guestAnswer{ID: id, Why: "it does not know this work any more"}
	}
	job.asked = time.Now()
	return job.answer
}

func (c *guestJobs) finish(id string, answer guestAnswer, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil {
		return
	}
	answer.ID, answer.Done = id, err == nil
	if err != nil {
		answer.Why = "it could not do the work: " + err.Error()
		var fault *runner.Error
		if errors.As(err, &fault) {
			answer.Class = fault.Class
		}
	}
	job.answer = answer
}

// drop ends a piece of work that its node has, or no longer wants.
func (c *guestJobs) drop(id, peer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if job := c.jobs[id]; job != nil && job.peer == peer {
		job.stop()
		delete(c.jobs, id)
	}
}

// forget drops a piece of work, and stops it when it still runs, once nobody has asked about it for a while.
func (c *guestJobs) forget(ctx context.Context, id string) {
	tick := time.NewTicker(guestAsk)
	defer tick.Stop()
	for !c.dropForgotten(id, time.Now()) {
		<-tick.C
	}
}

func (c *guestJobs) dropForgotten(id string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	job := c.jobs[id]
	if job == nil {
		return true
	}
	if now.Sub(job.asked) <= guestForgotten {
		return false
	}
	job.stop()
	delete(c.jobs, id)
	return true
}
