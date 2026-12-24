package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

var errBackgroundDrain = errors.New("timed out waiting for OpenCode background jobs after a final answer")

// backgroundDrain bounds an explicit post-answer background wait, never an
// ordinary silent foreground step. A duplicate wait does not renew its budget.
type backgroundDrain struct {
	mu            sync.Mutex
	grace         time.Duration
	cancel        context.CancelCauseFunc
	timer         *time.Timer
	text, stopped bool
	pending       int
}

func newBackgroundDrain(grace time.Duration, cancel context.CancelCauseFunc) *backgroundDrain {
	if grace == 0 {
		grace = 30 * time.Second
	}
	return &backgroundDrain{grace: grace, cancel: cancel}
}

func (d *backgroundDrain) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.disarm()
}

func (d *backgroundDrain) disarm() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

func (d *backgroundDrain) observe(ev runner.Event) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch ev.Type {
	case "step_start", "tool_use", "reasoning", "retry", "text":
		d.disarm()
		d.stopped = false
		d.text = ev.Type == "text" && ev.Text != ""
	case "step_finish":
		var end rawEvent
		if json.Unmarshal(ev.Raw, &end) == nil {
			d.stopped = d.text && end.Part.Reason == "stop"
			if !d.stopped {
				d.disarm()
			}
		}
	case "background_wait":
		if !d.stopped {
			return
		}
		var wait struct {
			Jobs []struct {
				ID string `json:"id"`
			} `json:"jobs"`
		}
		if json.Unmarshal(ev.Raw, &wait) != nil || len(wait.Jobs) == 0 {
			return
		}
		ids := make(map[string]bool, len(wait.Jobs))
		for _, job := range wait.Jobs {
			if job.ID != "" {
				ids[job.ID] = true
			}
		}
		if len(ids) == 0 {
			return
		}
		d.pending = len(ids)
		if d.timer != nil {
			return
		}
		// IDs in this message are opaque provider data. Signal only the
		// process or container created and owned by this invocation.
		var timer *time.Timer
		timer = time.AfterFunc(d.grace, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.timer == timer {
				d.cancel(fmt.Errorf("%w (%d reported)", errBackgroundDrain, d.pending))
			}
		})
		d.timer = timer
	}
}
