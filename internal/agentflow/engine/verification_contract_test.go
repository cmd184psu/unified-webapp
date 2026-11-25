package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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

func TestVerificationContractCompilerCorrectsWorkerOwnedProof(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	f.approvedPlan()
	f.fake.Script("compiler",
		runner.Step{Reply: `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go. Run go test to show the test fails on base and passes on head.","acceptance":["R1: disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`},
		runner.Step{Reply: `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go and write a regression in commerce_test.go.","acceptance":["R1: [regression:go] disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`})
	f.startEngine()
	if err := f.eng.Compile(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortQueueDraft)
	calls := f.fake.CallsFor("compiler")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "runner-owned") {
		t.Fatalf("compiler calls = %d, want correction naming runner-owned evidence", len(calls))
	}
	q, err := f.st.GetQueue(ctx, f.effort)
	if err != nil || len(q.Tasks) != 1 || !strings.Contains(q.Tasks[0].Acceptance[0], "[regression:go]") {
		t.Fatalf("queue did not preserve proof requirement: %+v, %v", q, err)
	}
}

func TestVerificationContractCompilerPreservesApprovedProof(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	f.approvedPlan()
	plan := strings.Replace(planReply, `"tasks_description":"t"`, `"tasks_description":"Write the beaker regression. It fails on base and passes on head."`, 1)
	doc, err := f.st.SaveDoc(ctx, "t", f.effort, model.DocPlan, []byte(plan))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ApproveDoc(ctx, "alice", f.effort, model.DocPlan, doc.Revision); err != nil {
		t.Fatal(err)
	}
	const ordinary = `{"tasks":[{"id":"T001","phase":"P1","title":"Fix beakers","prompt":"Fix commerce.go and write a regression in commerce_test.go.","acceptance":["R1: disorder reduces beakers"],"files_touched":["commerce.go","commerce_test.go"]}]}`
	f.fake.Script("compiler", runner.Step{Reply: ordinary}, runner.Step{Reply: strings.Replace(ordinary, "R1: ", "R1: [regression:go] ", 1)})
	f.startEngine()
	if err := f.eng.Compile(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortQueueDraft)
	calls := f.fake.CallsFor("compiler")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "phase P1 requires runner-owned") {
		t.Fatalf("compiler calls = %d, want a correction preserving approved proof", len(calls))
	}
}

func TestVerificationContractLegacyHandoffProvesBaseAndHead(t *testing.T) {
	for _, tc := range []struct {
		name, reply, expected, evidence string
		noChange                        bool
	}{
		{"red and green", financeProofReply, OutcomePass, "disorder beakers: got 2, want 1", false},
		{"missing selector", `{"summary":"wrote regression","files_changed":["commerce.go","commerce_test.go"],"learnings":[]}`,
			OutcomeRepair, "no regression selector", false},
		{"wrong base failure", strings.Replace(financeProofReply, "disorder beakers: got 2, want 1", "unrelated assertion", 1),
			OutcomeRepair, "expected assertion", false},
		{"already correct", strings.Replace(financeProofReply, `"files_changed":["commerce.go","commerce_test.go"]`,
			`"files_changed":[],"no_changes_reason":"the implementation and named test are already present"`, 1),
			OutcomePass, "passed on the unchanged tree", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, []model.TaskDef{{
				Key: "T001", Phase: "P1", Title: "Fix beakers", Prompt: financeProofPrompt,
				Acceptance: []string{"R7: entering disorder reduces beakers"}, FilesTouched: []string{"commerce.go", "commerce_test.go"},
			}})
			// Run the exact fixed argv on this synthetic, local fixture. A
			// managed test host can deny nested Seatbelt or bwrap even
			// though an ordinary Go test is available.
			c.eng.regressionFeedback = func(ctx context.Context, cfg verify.FeedbackConfig, args []verify.Argv) ([]verify.CommandResult, error) {
				cmd := exec.CommandContext(ctx, args[0][0], args[0][1:]...)
				cmd.Dir = cfg.Spec.Worktree
				cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=")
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
			c.fake.Script("worker", runner.Step{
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
			}, runner.Step{Reply: `{"summary":"cannot execute the task check","blocked":"runner cannot run go test"}`})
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
			waitFor(t, "attempt to close", func() bool {
				attempts := c.attempts(0)
				return len(attempts) == 1 && attempts[0].Outcome != ""
			})
			atts := c.attempts(0)
			stages, err := c.st.ListAttemptStages(ctx, atts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(stages) < 2 || stages[0].Outcome != OutcomePass || stages[1].Role != "verify" ||
				stages[1].Outcome != tc.expected || !strings.Contains(string(stages[1].Parsed), tc.evidence) {
				t.Fatalf("stages = %+v, want worker pass and verify %s with %q", stages, tc.expected, tc.evidence)
			}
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
