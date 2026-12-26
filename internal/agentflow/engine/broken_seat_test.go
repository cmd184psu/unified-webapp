package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// brokenSeats fails every job at once, as a seat does whose terminal is broken.
type brokenSeats struct{ *fakeSeats }

func (b *brokenSeats) Run(_ context.Context, req runner.Request) (runner.Result, error) {
	b.mu.Lock()
	b.calls = append(b.calls, req)
	b.mu.Unlock()
	return runner.Result{}, &runner.Error{Class: runner.ErrCrash, Msg: "seat: mux: no such session"}
}

// A broken seat once took 41 jobs in an hour, and two tasks stopped because their failures were used up.
func TestASeatThatFailsAJobRests(t *testing.T) {
	ctx := context.Background()
	c := newSeatChainOn(t, &brokenSeats{newFakeSeats()}, nil)
	c.run()
	waitFor(t, "the task waits for the seat", func() bool {
		ts, err := c.st.ListTasks(ctx, c.effort)
		return err == nil && strings.Contains(ts[0].WaitingReason, "resting until")
	})
	rests, err := c.st.ModelRests(ctx)
	if err != nil || len(rests) != 1 {
		t.Fatalf("resting: %+v, %v; want the seat", rests, err)
	}
	if r := rests[0]; r.Backend != "fb" || r.Reason != "its terminal failed a job" {
		t.Errorf("%s rests because %q", r.Backend, r.Reason)
	}
}

func TestOnlyASeatRestsAfterAnOrdinaryCrash(t *testing.T) {
	c := newSeatChain(t, newFakeSeats(), nil)
	for backend, want := range map[string]string{"fb": "its terminal failed a job", "gpu": ""} {
		st := model.Stage{Backend: backend, RawOutput: "runner: crash: exit status 2"}
		if got := c.eng.crashRest(context.Background(), st); got != want {
			t.Errorf("%s rests because %q, want %q", backend, got, want)
		}
	}
}

// The rest doubles while the seat keeps failing, and an answer ends it.
func TestABrokenSeatRestsLongerEachTimeUntilItAnswers(t *testing.T) {
	ctx := context.Background()
	c := newSeatChain(t, newFakeSeats(), nil)
	now := time.Now()
	for _, want := range []time.Duration{stallRestBase, 2 * stallRestBase} {
		r, err := c.st.RestModel(ctx, "fb", "freebuff", "its terminal failed a job", stallRestBase, stallRestMax, now)
		if err != nil || time.UnixMilli(r.Until).Sub(now).Round(time.Second) != want {
			t.Fatalf("rest until %v (%v), want %v from now", time.UnixMilli(r.Until), err, want)
		}
	}
	if err := c.eng.answered(ctx, model.Stage{Backend: "fb", Model: "freebuff"}); err != nil {
		t.Fatal(err)
	}
	if rests, _ := c.st.ModelRests(ctx); len(rests) != 0 {
		t.Errorf("still resting after an answer: %+v", rests)
	}
}
