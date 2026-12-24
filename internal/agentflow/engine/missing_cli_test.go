package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type missingCLIReviewer struct {
	runner.Runner
	first  chan struct{}
	resume chan struct{}
	once   sync.Once
}

func (r *missingCLIReviewer) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	if req.Backend.APIType != opencode.KiloAPIType {
		return r.Runner.Run(ctx, req)
	}
	r.once.Do(func() { close(r.first) })
	select {
	case <-r.resume:
	case <-ctx.Done():
		return runner.Result{}, ctx.Err()
	}
	return (&opencode.Adapter{ParentEnv: []string{"PATH=/usr/bin:/bin"}}).Run(ctx, req)
}

func TestMissingReviewerExecutableWaitsWithoutReworkingTask(t *testing.T) {
	for _, name := range []string{"alternate_frees", "executable_restored"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, chainDefs()[:1])
			start := time.Now().Add(time.Minute)
			var elapsed atomic.Int64
			c.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
			bin := filepath.Join(t.TempDir(), "kilo")
			b := store.Backend{Name: "kilo", APIType: opencode.KiloAPIType, CLIPath: bin, Slots: 1, Models: []store.BackendModel{{Model: "first"}, {Model: "sibling"}}}
			if err := c.eng.AddBackend(ctx, "test", b); err != nil {
				t.Fatal(err)
			}
			c.addBackend("alternate", 1, false, false, "other")
			c.candidates("global", "", "reviewer", "kilo/first", "kilo/sibling", "alternate/other")
			c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
			c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
			r := &missingCLIReviewer{Runner: c.fake, first: make(chan struct{}), resume: make(chan struct{})}
			c.eng.deps.Runner = r
			c.run()
			select {
			case <-r.first:
			case <-time.After(time.Minute): // a loaded machine is slow
				t.Fatal("Kilo was not selected first")
			}
			busy, err := c.st.CreateStage(ctx, store.StageSpec{Effort: c.effort, Role: "planner", Backend: "alternate", Model: "other"})
			close(r.resume)
			if err != nil {
				t.Fatal(err)
			}
			var stages []model.Stage
			waitFor(t, "missing CLI outcome", func() bool {
				a := c.attempts(0)
				if len(a) == 0 {
					return false
				}
				stages, err = c.st.ListAttemptStages(ctx, a[0].ID)
				return err == nil && len(stages) >= 3 && stages[2].Outcome != ""
			})
			if stages[2].Outcome != OutcomeInfraUnreachable {
				t.Fatalf("missing executable recorded as %q", stages[2].Outcome)
			}
			for range 3 {
				if err := c.eng.Advance(ctx); err != nil {
					t.Fatal(err)
				}
			}
			a := c.attempts(0)
			stages, err = c.st.ListAttemptStages(ctx, a[0].ID)
			if err != nil || len(a) != 1 || a[0].Outcome != "" || len(stages) != 3 {
				t.Fatalf("busy alternate: attempts %v, stages %v, err %v", a, stages, err)
			}
			wantBackend, wantModel := "alternate", "other"
			if name == "executable_restored" {
				wantBackend, wantModel = "kilo", "first"
				event, err := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"type": "text", "text": reviewPass}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\ncat <<'REVIEW'\n"+string(event)+"\nREVIEW\n"), 0700); err != nil {
					t.Fatal(err)
				}
				elapsed.Store(int64(24 * time.Hour))
			} else if err := c.st.FinishStage(ctx, busy.ID, OutcomePass, "", nil); err != nil {
				t.Fatal(err)
			}
			if err := c.eng.Advance(ctx); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "independent reviewer completed", func() bool { return c.taskStatus() == model.StatusPassed })
			a = c.attempts(0)
			stages, err = c.st.ListAttemptStages(ctx, a[0].ID)
			if err != nil || len(a) != 1 || a[0].ReviewIndependence != model.IndependenceFamily || len(stages) != 5 ||
				stages[0].Role != "worker" || stages[1].Role != "verify" || stages[2].Model != "first" ||
				stages[3].Backend != wantBackend || stages[3].Model != wantModel || stages[3].Outcome != OutcomePass || stages[4].Role != "merge" {
				t.Fatalf("recovery: attempts %v, stages %v, err %v", a, stages, err)
			}
		})
	}
}
