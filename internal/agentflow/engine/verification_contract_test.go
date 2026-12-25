package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const financeProofPrompt = "Fix beakers in `commerce.go` and add the regression in `commerce_test.go`. Run `go test` to show the test fails on base and passes on head before reporting done."
const financeProofReply = `{"summary":"fixed beakers and wrote the regression","files_changed":["commerce.go","commerce_test.go"],"learnings":[],"regression":{"file":"commerce_test.go","test":"TestDisorderBeakers","failure":"disorder beakers: got 2, want 1"}}`

const financeTestSource = `package finance
import "testing"
func TestDisorderBeakers(t *testing.T) {
	if got := beakers(); got != 1 {
		t.Fatalf("disorder beakers: got %d, want 1", got)
	}
}
`

func TestVerificationContractPreviouslyApprovedWebTaskSkipsGoProof(t *testing.T) {
	const file = "commerce.test.ts"
	c := newChainRun(t, nil, []model.TaskDef{{
		Key: "T001", Phase: "P1", Title: "Cover the web commerce UI",
		Prompt:     "Write commerce.test.ts. The regression fails on base and passes on head.",
		Acceptance: []string{"R7: red/base and green/head evidence"}, FilesTouched: []string{file},
	}})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(req runner.Request) error {
		return os.WriteFile(filepath.Join(req.Workdir, file), []byte("export const expectedBeakers = 1;\n"), 0o644)
	}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "web task to pass", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("worker")
	if len(calls) != 1 || !strings.Contains(calls[0].Prompt, "## Stage ownership (engine contract)") ||
		strings.Contains(calls[0].Prompt, "This task requires runner-owned Go regression evidence") {
		t.Fatalf("web task should get stage ownership without a Go selector, worker calls = %d", len(calls))
	}
	attempt := c.attempts(0)[0]
	stages, err := c.st.ListAttemptStages(context.Background(), attempt.ID)
	if err != nil || len(stages) < 3 || stages[1].Role != "verify" || stages[1].Outcome != OutcomePass ||
		strings.Contains(string(stages[1].Parsed), goRegressionCheck) {
		t.Fatalf("web task should enter review without Go proof, stages = %+v, err = %v", stages, err)
	}
}

func TestVerificationContractLegacyHandoffProvesBaseAndHead(t *testing.T) {
	for _, tc := range []struct {
		name, reply, expected, evidence string
		noChange                        bool
		executions                      int32
	}{
		{"red and green", financeProofReply, OutcomePass, "disorder beakers: got 2, want 1", false, 2},
		{"missing selector", `{"summary":"wrote regression","files_changed":["commerce.go","commerce_test.go"],"learnings":[]}`,
			OutcomeRepair, "no regression selector", false, 0},
		{"failure text is informational", strings.Replace(financeProofReply, "disorder beakers: got 2, want 1", "unrelated assertion", 1),
			OutcomePass, "unrelated assertion", false, 2},
		{"missing failure text", strings.Replace(financeProofReply, `,"failure":"disorder beakers: got 2, want 1"`, "", 1),
			OutcomePass, "failed on", false, 2},
		{"already correct", `{"summary":"already correct","files_changed":[],"no_changes_reason":"the implementation and named test are already present","regression":{"file":"commerce_test.go","test":"TestDisorderBeakers"}}`,
			OutcomePass, "passed on the unchanged tree (red/base inapplicable)", true, 1},
		{"already correct, no test named", `{"summary":"already correct","files_changed":[],"no_changes_reason":"another task already wrote this change and its test"}`,
			OutcomePass, "nothing was changed, so there is nothing to prove", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, []model.TaskDef{{
				Key: "T001", Phase: "P1", Title: "Fix beakers", Prompt: financeProofPrompt,
				Acceptance: []string{"R7: entering disorder reduces beakers"}, FilesTouched: []string{"commerce.go", "commerce_test.go"},
			}})
			native := os.Getenv("AGENTFLOW_TEST_NATIVE_REGRESSION") == "1"
			var runs atomic.Int32
			c.eng.regressionFeedback = func(ctx context.Context, cfg verify.FeedbackConfig, args []verify.Argv) ([]verify.CommandResult, error) {
				want := verify.Argv{"go", "test", "-json", "-count=1", "-run", "^TestDisorderBeakers$", "./."}
				if len(args) != 1 || !slices.Equal(args[0], want) {
					t.Errorf("regression argv = %v, want %v", args, want)
					return nil, errors.New("unexpected regression argv")
				}
				runs.Add(1)
				if native {
					return verify.RunFeedback(ctx, cfg, args)
				}
				// Run the same uncached Go test on the temporary fixture
				// when the test host denies nested sandbox execution.
				cmd := exec.CommandContext(ctx, args[0][0], args[0][1:]...)
				cmd.Dir = cfg.Spec.Worktree
				cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=-modcacherw")
				output, err := cmd.CombinedOutput()
				result := verify.CommandResult{Argv: args[0], Output: string(output)}
				if err != nil {
					var exit *exec.ExitError
					if !errors.As(err, &exit) {
						return nil, err
					}
					result.ExitCode = exit.ExitCode()
				}
				return []verify.CommandResult{result}, nil
			}
			writeFile(t, filepath.Join(c.repo, "go.mod"), "module example.com/finance\n\ngo 1.26.2\n")
			if tc.noChange {
				writeFile(t, filepath.Join(c.repo, "commerce.go"), "package finance\nfunc beakers() int { return 1 }\n")
				writeFile(t, filepath.Join(c.repo, "commerce_test.go"), financeTestSource)
			} else {
				writeFile(t, filepath.Join(c.repo, "commerce.go"), "package finance\nfunc beakers() int { return 2 }\n")
			}
			gitT(t, c.repo, "add", "-A")
			gitT(t, c.repo, "commit", "-qm", "finance base")
			workerStep := runner.Step{
				Match: func(req runner.Request) bool {
					b, _ := os.ReadFile(req.PromptPath)
					return strings.Contains(string(b), "## Stage ownership (engine contract)")
				},
				Reply: tc.reply,
				Edit: func(req runner.Request) error {
					if !tc.noChange {
						writeFile(t, filepath.Join(req.Workdir, "commerce.go"), "package finance\nfunc beakers() int { return 1 }\n")
						writeFile(t, filepath.Join(req.Workdir, "commerce_test.go"), financeTestSource)
					}
					return nil
				},
			}
			steps := []runner.Step{workerStep}
			if tc.name == "missing selector" {
				// The engine re-asks a worker that left the proof out before it fails verify.
				steps = append(steps, workerStep, workerStep)
			}
			c.fake.Script("worker", append(steps, runner.Step{Reply: `{"summary":"cannot execute the task check","blocked":"runner cannot run go test"}`})...)
			c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
			defer func() {
				if t.Failed() {
					for _, attempt := range c.attempts(0) {
						stages, _ := c.st.ListAttemptStages(ctx, attempt.ID)
						for _, stage := range stages {
							t.Logf("%s %s %s: %s %s", stage.Role, stage.State, stage.Outcome, stage.RawOutput, stage.Parsed)
						}
						t.Logf("attempt outcome %q, run state %s", attempt.Outcome, c.eng.Runs().State(c.slug))
					}
				}
			}()
			if err := c.eng.Start(ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.eng.Runs().RunOne(ctx, "t", c.slug); err != nil {
				t.Fatal(err)
			}
			closed := func() bool {
				attempts := c.attempts(0)
				return len(attempts) == 1 && attempts[0].Outcome != ""
			}
			if native {
				// Each native stage starts with its own Go build cache.
				deadline := time.Now().Add(4 * time.Minute)
				for !closed() && time.Now().Before(deadline) {
					time.Sleep(50 * time.Millisecond)
				}
				if !closed() {
					t.Fatal("timed out waiting for native attempt to close")
				}
			} else {
				waitFor(t, "attempt to close", closed)
			}
			atts := c.attempts(0)
			stages, err := c.st.ListAttemptStages(ctx, atts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			vi := 1
			if tc.name == "missing selector" {
				vi = 1 + maxRegressionReasks // each re-ask is a worker stage before verify
			}
			if len(stages) <= vi || stages[0].Outcome != OutcomePass || stages[vi].Role != "verify" ||
				stages[vi].Outcome != tc.expected || !strings.Contains(string(stages[vi].Parsed), tc.evidence) {
				t.Fatalf("stages = %+v, want worker pass and verify %s with %q", stages, tc.expected, tc.evidence)
			}
			if got := runs.Load(); got != tc.executions {
				t.Fatalf("ran %d proof commands, want %d", got, tc.executions)
			}
			if tc.noChange && strings.Contains(string(stages[1].Parsed), "failed on ") {
				t.Fatalf("unchanged report claimed a base failure: %s", stages[1].Parsed)
			}
			t.Logf("verifier result: %s", stages[1].Parsed)
			reviews := c.fake.CallsFor("reviewer")
			if tc.expected == OutcomePass {
				if len(reviews) != 1 || !strings.Contains(reviews[0].Prompt, tc.evidence) || atts[0].Outcome != model.OutcomePassed {
					t.Fatalf("proof did not reach the reviewer in the same attempt: attempts=%+v reviewer calls=%d", atts, len(reviews))
				}
			} else if len(reviews) != 0 || atts[0].Outcome != model.OutcomeFailed {
				t.Fatalf("incomplete proof passed the verifier gate: attempts=%+v reviewer calls=%d", atts, len(reviews))
			}
		})
	}
}

// goTestHere runs a regression test without the sandbox.
func goTestHere(ctx context.Context, cfg verify.FeedbackConfig, args []verify.Argv) ([]verify.CommandResult, error) {
	cmd := exec.CommandContext(ctx, args[0][0], args[0][1:]...)
	cmd.Dir = cfg.Spec.Worktree
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=-modcacherw")
	output, err := cmd.CombinedOutput()
	result := verify.CommandResult{Argv: args[0], Output: string(output)}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, err
		}
		result.ExitCode = exit.ExitCode()
	}
	return []verify.CommandResult{result}, nil
}

// A test that passes without the fix proves nothing. The worker is told what does, and may add a new test file for it.
func TestAFixMayProveItselfInANewTestFile(t *testing.T) {
	// Its own check is trivial: the usual one compiles the standard library anew in every sandbox.
	c := newChainRun(t, []string{"true"}, []model.TaskDef{{
		Key: "T001", Phase: "P1", Title: "Fix beakers", Prompt: "Fix beakers in `commerce.go`. Change nothing else.",
		Acceptance: []string{"R7 [regression:go] entering disorder reduces beakers"}, FilesTouched: []string{"commerce.go", "commerce_test.go"},
	}})
	c.eng.regressionFeedback = goTestHere
	writeFile(t, filepath.Join(c.repo, "go.mod"), "module example.com/finance\n\ngo 1.26.2\n")
	writeFile(t, filepath.Join(c.repo, "commerce.go"), "package finance\nfunc beakers() int { return 2 }\n")
	writeFile(t, filepath.Join(c.repo, "commerce_test.go"), "package finance\nimport \"testing\"\nfunc TestOld(t *testing.T) { _ = beakers() }\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-qm", "finance base")
	fix := func(req runner.Request) error {
		return os.WriteFile(filepath.Join(req.Workdir, "commerce.go"), []byte("package finance\nfunc beakers() int { return 1 }\n"), 0o644)
	}
	prove := func(req runner.Request) error {
		return os.WriteFile(filepath.Join(req.Workdir, "commerce_disorder_test.go"), []byte(financeTestSource), 0o644)
	}
	c.fake.Script("worker",
		runner.Step{Reply: `{"summary":"fixed","files_changed":["commerce.go"],"learnings":[],"regression":{"file":"commerce_test.go","test":"TestOld"}}`, Edit: fix},
		runner.Step{Reply: `{"summary":"proved","files_changed":["commerce_disorder_test.go"],"learnings":[],"regression":{"file":"commerce_disorder_test.go","test":"TestDisorderBeakers"}}`, Edit: prove})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task to pass", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "TestOld passes without the change too") || !strings.Contains(calls[1].Prompt, "a new test file") {
		t.Errorf("the worker was not told what proves its fix (%d calls)", len(calls))
	}
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || !slices.Contains(tasks[0].FilesTouched, "commerce_disorder_test.go") {
		t.Errorf("the new test does not belong to the task: %v, %v", tasks, err)
	}
}

// A worker that leaves the regression proof out is asked to resend it on the
// same attempt; the proof then passes without a failed attempt.
func TestVerificationContractMissingProofIsReaskedNotFailed(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{
		Key: "T001", Phase: "P1", Title: "Fix beakers", Prompt: financeProofPrompt,
		Acceptance: []string{"R7: entering disorder reduces beakers"}, FilesTouched: []string{"commerce.go", "commerce_test.go"},
	}})
	c.eng.regressionFeedback = goTestHere
	writeFile(t, filepath.Join(c.repo, "go.mod"), "module example.com/finance\n\ngo 1.26.2\n")
	writeFile(t, filepath.Join(c.repo, "commerce.go"), "package finance\nfunc beakers() int { return 2 }\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-qm", "finance base")
	edit := func(req runner.Request) error {
		writeFile(t, filepath.Join(req.Workdir, "commerce.go"), "package finance\nfunc beakers() int { return 1 }\n")
		writeFile(t, filepath.Join(req.Workdir, "commerce_test.go"), financeTestSource)
		return nil
	}
	c.fake.Script("worker",
		runner.Step{Reply: `{"summary":"wrote regression","files_changed":["commerce.go","commerce_test.go"],"learnings":[]}`, Edit: edit},
		runner.Step{Reply: financeProofReply, Edit: edit})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task to pass", func() bool { return c.taskStatus() == model.StatusPassed })
	atts := c.attempts(0)
	if len(atts) != 1 {
		t.Fatalf("attempts = %d, want 1 (the re-ask is not a failed attempt)", len(atts))
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 {
		t.Fatalf("worker calls = %d, want 2", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "left out the regression proof") {
		t.Fatalf("second worker prompt lacks the correction")
	}
}
