package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestRequiredVerifierInputsGateWorker(t *testing.T) {
	for _, tc := range []struct {
		name     string
		path     string
		required bool
		cached   bool
		wantHalt bool
		retry    bool
		remove   bool
	}{
		{name: "missing before baseline", path: "absent.txt", required: true, wantHalt: true, retry: true},
		{name: "missing with cached baseline", path: "absent.txt", required: true, cached: true, wantHalt: true, retry: true},
		{name: "sandbox-hidden", required: true, wantHalt: true},
		{name: "usable copy", path: "README", required: true},
		{name: "lost after worker", required: true, wantHalt: true, remove: true, retry: true},
		{name: "undeclared value", path: "absent.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, chainDefs()[:1])
			effort, err := c.st.GetEffort(ctx, c.effort)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := c.st.UpdateEffortStatusIf(ctx, "test", c.effort, effort.Status, model.EffortRunning); err != nil || !ok {
				t.Fatalf("set effort running: %v, %v", ok, err)
			}
			p, err := c.st.GetProject(ctx, c.slug)
			if err != nil {
				t.Fatal(err)
			}
			path := tc.path
			if path == "" {
				hidden := t.TempDir()
				path = filepath.Join(hidden, "synthetic-fixture")
				writeFile(t, path, "synthetic input\n")
				if _, err := os.ReadFile(path); err != nil {
					t.Fatalf("read synthetic input on host: %v", err)
				}
				// Seatbelt denies reads here. Bwrap does not mount this host directory.
				if !tc.remove {
					c.eng.deps.Sandbox.HideDirs = []string{hidden}
				}
			}
			p.FeedbackEnv = map[string]string{"FIXTURE": path, "FIXTURE_DIR": ".", "UNDECLARED": "/unused/other-path"}
			p.VerifyInCopy = true
			if tc.required {
				p.RequiredFeedbackEnv = []string{"FIXTURE", "FIXTURE_DIR"}
			}
			if err := c.st.UpdateProject(ctx, "test", p); err != nil {
				t.Fatal(err)
			}
			if tc.cached {
				if err := c.eng.saveBaseline(ctx, c.effort, verify.Baseline{Commit: gitT(t, c.repo, "rev-parse", "HEAD")}); err != nil {
					t.Fatal(err)
				}
			}
			// Isolate lifecycle assertions from the host launcher. The native
			// verifier test covers this policy with the real sandbox command.
			var probes atomic.Int32
			c.eng.feedbackInputCheck = func(_ context.Context, cfg verify.FeedbackConfig, names []string) error {
				probes.Add(1)
				if !cfg.WritableWorktree || filepath.Base(cfg.Spec.Worktree) != "verify-copy" {
					t.Error("preflight did not use the verifier's writable copy")
				}
				for _, name := range names {
					input := cfg.Spec.Env[name]
					if !filepath.IsAbs(input) {
						input = filepath.Join(cfg.Spec.Worktree, input)
					}
					f, err := os.Open(input)
					if err == nil {
						_ = f.Close()
					}
					if err != nil || slices.Contains(cfg.Spec.HideDirs, filepath.Dir(input)) {
						return fmt.Errorf("%w: required feedback variable %s is unavailable", verify.ErrFeedbackEnvironment, name)
					}
				}
				return nil
			}
			c.script(1, reviewPass, func(_ *testing.T, _ runner.Request) error {
				if tc.remove {
					return os.Remove(path)
				}
				return nil
			})
			if tc.remove {
				c.script(1, reviewPass, nil)
			}
			c.run()
			if !tc.wantHalt {
				waitFor(t, "task passed", func() bool {
					attempts := c.attempts(0)
					return len(attempts) == 1 && attempts[0].Outcome == model.OutcomePassed
				})
				return
			}
			waitFor(t, "attempt closed", func() bool {
				attempts := c.attempts(0)
				return len(attempts) > 0 && attempts[0].Outcome != ""
			})
			wantStages := 1
			if tc.remove {
				wantStages = 2
			}
			if n := len(c.fake.CallsFor("worker")); n != wantStages-1 {
				t.Fatalf("worker ran %d time(s), want %d", n, wantStages-1)
			}
			attempt := c.attempts(0)[0]
			stages, err := c.st.ListAttemptStages(ctx, attempt.ID)
			if err != nil {
				t.Fatal(err)
			}
			if attempt.Outcome != model.OutcomeAbandoned || len(stages) != wantStages || stages[wantStages-1].Outcome != model.StageVerifyEnvironment {
				t.Fatalf("attempt = %s, stages = %+v", attempt.Outcome, stages)
			}
			last := stages[wantStages-1]
			if !strings.Contains(last.RawOutput, "FIXTURE") || strings.Contains(last.RawOutput, path) {
				t.Fatalf("unsafe or unclear environment failure: %s", last.RawOutput)
			}
			set, err := c.st.EffectiveSettings(ctx, c.slug)
			if err != nil {
				t.Fatal(err)
			}
			status, err := c.st.TaskStatuses(ctx, c.effort, c.eng.limitsFor(set))
			if err != nil || status[c.tasks[0].Key] != model.StatusNeedsAttention {
				t.Fatalf("statuses = %v, err = %v", status, err)
			}
			attention, err := c.eng.Attention(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var actionable bool
			for _, item := range attention {
				if item.Task == c.tasks[0].Key && strings.Contains(item.Message, "FIXTURE") {
					actionable = true
				}
			}
			if !actionable {
				t.Fatalf("missing actionable Attention item: %+v", attention)
			}
			if !tc.cached && !tc.remove {
				if _, _, err := c.st.LatestBaseline(ctx, c.effort); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("bad environment recorded a baseline: %v", err)
				}
			}
			if tc.retry {
				if err := c.st.RecordInfraRetry(ctx, c.tasks[0].ID, 0, "earlier infrastructure failure"); err != nil {
					t.Fatal(err)
				}
				update := func() {
					t.Helper()
					if err := c.st.UpdateProject(ctx, "test", p); err != nil {
						t.Fatal(err)
					}
				}
				advance := func() {
					t.Helper()
					if err := c.eng.Advance(ctx); err != nil {
						t.Fatal(err)
					}
				}
				p.FeedbackEnv["FIXTURE"] = "still-missing"
				update()
				advance()
				afterMissing := probes.Load()
				p.FeedbackEnv["UNDECLARED"] = "unrelated-change"
				update()
				advance()
				advance()
				if probes.Load() != afterMissing || len(c.attempts(0)) != 1 || len(c.fake.CallsFor("worker")) != wantStages-1 {
					t.Fatal("unchanged unavailable fixture triggered another probe or attempt")
				}
				p.FeedbackEnv["FIXTURE"] = "README"
				if !tc.cached && !tc.remove {
					if err := c.eng.Runs().Pause(ctx, "test", c.slug); err != nil {
						t.Fatal(err)
					}
					update()
					advance()
					if probes.Load() != afterMissing || c.eng.Runs().State(c.slug) != model.RunPaused {
						t.Fatal("paused project resumed or probed")
					}
					if err := c.eng.Runs().Stop(ctx, "test", c.slug); err != nil {
						t.Fatal(err)
					}
					advance()
					if probes.Load() != afterMissing || c.eng.Runs().State(c.slug) != model.RunStopped {
						t.Fatal("stopped project resumed or probed")
					}
					if err := c.eng.Runs().Start(ctx, "test", c.slug); err != nil {
						t.Fatal(err)
					}
				} else {
					update()
				}
				advance()
				waitFor(t, "task passed after input was fixed", func() bool {
					attempts := c.attempts(0)
					return len(attempts) == 2 && attempts[1].Outcome == model.OutcomePassed
				})
				inputs, err := c.st.TaskInputs(ctx, c.effort)
				if err != nil || len(inputs) != 1 || len(inputs[0].Resets) != 0 || len(inputs[0].InfraIDs) != 1 {
					t.Fatalf("recovery changed prior failure accounting: %+v %v", inputs, err)
				}

			}
		})
	}
}
