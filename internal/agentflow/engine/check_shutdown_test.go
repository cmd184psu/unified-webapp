package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type heldCheck struct {
	runner.Runner
	started  chan runner.Request
	ctx      context.Context
	canceled chan struct{}
	release  chan struct{}
	exited   chan error
	calls    atomic.Int32
	write    bool
}

func (h *heldCheck) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	if h.calls.Add(1) != 1 {
		return runner.Result{Final: "ok"}, nil
	}
	h.ctx = ctx
	h.started <- req
	select {
	case <-ctx.Done():
		close(h.canceled)
		<-h.release
	case <-h.release:
	}
	var err error
	if h.write {
		// Model an adapter's final file write before its synchronous return.
		if err = os.MkdirAll(req.StageDir, 0o700); err == nil {
			err = os.WriteFile(filepath.Join(req.StageDir, "final-output"), []byte("done"), 0o600)
		}
	}
	h.exited <- err
	return runner.Result{Final: "ok"}, err
}

func TestBackendCheckShutdownQuiescesScratch(t *testing.T) {
	for _, kind := range []string{"manual", "startup", "reviewer"} {
		t.Run(kind, func(t *testing.T) {
			f := newPlanFix(t, false)
			f.addBackend("gpu", 1, false, false, "m1", "m2")
			f.addBackend("spare", 1, false, false, "other")
			h := &heldCheck{Runner: f.fake, started: make(chan runner.Request, 1), canceled: make(chan struct{}),
				release: make(chan struct{}), exited: make(chan error, 1), write: true}
			f.eng.deps.Runner = h
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(h.release) }) }
			defer release()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "manual":
				if err := f.eng.CheckModels(ctx, "alice", "gpu"); err != nil {
					t.Fatal(err)
				}
			case "startup":
				if err := f.st.SaveModelCheck(ctx, store.ModelCheck{Backend: "gpu", Model: "m1", Class: "failing", Checked: 1}); err != nil {
					t.Fatal(err)
				}
				f.startEngine()
			case "reviewer":
				if err := f.eng.CheckReviewers(ctx, "alice", "gpu", EvalOptions{Cases: []string{evalCases[0].ID}}); err != nil {
					t.Fatal(err)
				}
			}
			var req runner.Request
			select {
			case req = <-h.started:
			case <-time.After(5 * time.Second):
				t.Fatal("check never reached the fake runner")
			}
			cancel()
			if err := h.ctx.Err(); err != nil {
				t.Fatalf("request cancellation stopped a background check: %v", err)
			}
			closed := make(chan struct{})
			go func() { f.eng.Close(); close(closed) }()
			select {
			case <-h.canceled:
				select {
				case <-closed:
					t.Fatal("Close returned before the runner finished")
				default:
				}
				if err := f.eng.CheckModels(context.Background(), "alice", "spare"); !errors.Is(err, store.ErrConflict) {
					t.Errorf("model check admitted during shutdown: %v", err)
				}
				if err := f.eng.CheckReviewers(context.Background(), "alice", "spare", EvalOptions{}); !errors.Is(err, store.ErrConflict) {
					t.Errorf("reviewer check admitted during shutdown: %v", err)
				}
				release()
				select {
				case <-closed:
				case <-time.After(8 * time.Second):
					t.Fatal("Close did not finish after the check returned")
				}
			case <-closed:
				// On the old lifecycle, reclaim the directory as the module
				// owner would, then let the detached runner finish writing.
				if err := os.RemoveAll(filepath.Dir(req.StageDir)); err != nil {
					t.Fatal(err)
				}
				release()
				if err := <-h.exited; err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(req.StageDir, "final-output")); err != nil {
					t.Fatalf("stat late output: %v", err)
				}
				if kind == "reviewer" {
					waitFor(t, "old reviewer check to exit", func() bool {
						v, _ := f.eng.EvalStatus(context.Background(), "gpu")
						return v.State == "idle"
					})
				} else {
					waitFor(t, "old model check to exit", func() bool {
						v, _ := f.eng.CheckStatus(context.Background(), "gpu")
						return v.State == "idle"
					})
				}
				t.Fatal("runner recreated the removed check directory after Close")
			case <-time.After(8 * time.Second):
				t.Fatal("shutdown neither canceled the check nor returned")
			}
			if err := <-h.exited; err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Dir(req.StageDir)); err != nil {
				t.Fatal(err)
			}
			if h.calls.Load() != 1 {
				t.Fatalf("shutdown started more check work: %d runner calls", h.calls.Load())
			}
			wantChecks := 0
			if kind == "startup" {
				wantChecks = 1
			}
			models, err := f.eng.CheckStatus(context.Background(), "gpu")
			if err != nil || models.State != "idle" || len(models.Results) != wantChecks ||
				(len(models.Results) == 1 && models.Results[0].Checked != 1) {
				t.Fatalf("shutdown persisted a result or left the model check running: %+v (%v)", models, err)
			}
			reviewers, err := f.eng.EvalStatus(context.Background(), "gpu")
			if err != nil || reviewers.State != "idle" || len(reviewers.Rows) != 0 {
				t.Fatalf("shutdown persisted a result or left the reviewer check running: %+v (%v)", reviewers, err)
			}
		})
	}
}

func TestBackendCheckShutdownIsBounded(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 1, false, false, "m1", "m2")
	h := &heldCheck{Runner: f.fake, started: make(chan runner.Request, 1), canceled: make(chan struct{}),
		release: make(chan struct{}), exited: make(chan error, 1)}
	f.eng.deps.Runner = h
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(h.release) }) }
	defer release()
	ctx := context.Background()
	if err := f.eng.CheckModels(ctx, "alice", "gpu"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.started:
	case <-time.After(5 * time.Second):
		t.Fatal("check never reached the fake runner")
	}
	closed := make(chan struct{})
	go func() { f.eng.Close(); close(closed) }()
	select {
	case <-h.canceled:
	case <-closed:
		t.Fatal("Close returned without canceling the runner")
	case <-time.After(3 * time.Second):
		t.Fatal("Close never canceled the runner")
	}
	// Deliberately withhold the runner's return past the shutdown deadline.
	select {
	case <-closed:
	case <-time.After(8 * time.Second):
		t.Fatal("a stuck runner made Close unbounded")
	}
	if err := f.eng.CheckModels(ctx, "alice", "gpu"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("check admission reopened after the deadline: %v", err)
	}
	release()
	waitFor(t, "check to drain", func() bool {
		v, _ := f.eng.CheckStatus(ctx, "gpu")
		return v.State == "idle"
	})
	v, err := f.eng.CheckStatus(ctx, "gpu")
	if err != nil || len(v.Results) != 0 || h.calls.Load() != 1 {
		t.Fatalf("late runner completion resumed the batch: %+v, %d calls, err %v", v, h.calls.Load(), err)
	}
}
