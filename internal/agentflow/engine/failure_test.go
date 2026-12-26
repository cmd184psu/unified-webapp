package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// taskStatus derives the first task's status the way the dispatcher does.
func (c *chainRun) taskStatus() model.Status {
	c.t.Helper()
	ctx := context.Background()
	set, err := c.st.EffectiveSettings(ctx, c.slug)
	if err != nil {
		c.t.Fatal(err)
	}
	st, err := c.st.TaskStatuses(ctx, c.effort, c.eng.limitsFor(set))
	if err != nil {
		c.t.Fatal(err)
	}
	return st[c.tasks[0].Key]
}

// runAttempts lets the dispatcher start exactly n more attempts of the first
// task, one at a time, waiting for the project to drain between them. It
// returns the task's status after each.
func (c *chainRun) runAttempts(n int) []model.Status {
	c.t.Helper()
	ctx := context.Background()
	if err := c.eng.Start(ctx); err != nil {
		c.t.Fatal(err)
	}
	var out []model.Status
	for i := 0; i < n; i++ {
		want := len(c.attempts(0)) + 1
		if err := c.eng.Runs().RunOne(ctx, "t", c.slug); err != nil {
			c.t.Fatal(err)
		}
		waitFor(c.t, "attempt closed and project drained", func() bool {
			as := c.attempts(0)
			return len(as) == want && as[want-1].Outcome != "" && c.eng.Runs().State(c.slug) == model.RunPaused
		})
		out = append(out, c.taskStatus())
	}
	return out
}

func (c *chainRun) setLimits(kv map[string]string) {
	c.t.Helper()
	if err := c.st.UpdateSettings(context.Background(), "t", kv); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chainRun) task0() model.Task {
	c.t.Helper()
	tk, err := c.st.GetTask(context.Background(), c.tasks[0].ID)
	if err != nil {
		c.t.Fatal(err)
	}
	return tk
}

func writeWork(r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, filepath.Base(r.Workdir)+".txt"), []byte("work of "+filepath.Base(r.Workdir)+"\n"), 0o644)
}

// AC-AT1 (AT4): the same verify failure three times halts the task as stuck
// after attempt 3. After attempts 1 and 2 the derived status is repair, never
// a failed state, and each repair attempt reuses the first attempt's worktree.
func TestC7_ACAT1_SameVerifyFailureThriceIsStuck(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stuck_threshold": "3"}) // the AT4 rule at its old default; AF-13 defaults to 2
	for i := 0; i < 3; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK}) // changes nothing: verify no_changes
	}
	got := c.runAttempts(3)
	want := []model.Status{model.StatusRepair, model.StatusRepair, model.StatusStuck}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("status after attempt %d = %s, want %s (all: %v)", i+1, got[i], want[i], got)
		}
	}
	as := c.attempts(0)
	if as[0].Kind != model.AttemptNormal || as[1].Kind != model.AttemptRepair || as[2].Kind != model.AttemptRepair {
		t.Fatalf("attempt kinds = %s %s %s", as[0].Kind, as[1].Kind, as[2].Kind)
	}
	if as[0].Fingerprint == "" || as[0].Fingerprint != as[1].Fingerprint || as[1].Fingerprint != as[2].Fingerprint {
		t.Fatalf("fingerprints = %q %q %q", as[0].Fingerprint, as[1].Fingerprint, as[2].Fingerprint)
	}
	if as[0].Worktree != as[2].Worktree {
		t.Fatalf("repair attempts left the worktree: %s vs %s", as[0].Worktree, as[2].Worktree)
	}
	if n := len(c.fake.CallsFor("reviewer")); n != 0 {
		t.Fatalf("reviewer calls = %d, want 0 (V6)", n)
	}
	if r := c.waitHeld(t); !strings.HasPrefix(r, "Held after 3 tries") || !strings.Contains(r, "changed no files") {
		t.Fatalf("waiting reason = %q", r)
	}
	if err := c.eng.DispatchOnce(context.Background()); err != nil || len(c.attempts(0)) != 3 {
		t.Fatalf("a stuck task was dispatched again: %v, %d attempts", err, len(c.attempts(0)))
	}
}

// AT5: max_attempts different failures halt the task as exhausted.
func TestC7_AT5_MaxAttemptsExhausts(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
	got := c.runAttempts(2)
	if got[0] != model.StatusRepair || got[1] != model.StatusExhausted {
		t.Fatalf("statuses = %v", got)
	}
	as := c.attempts(0)
	if as[0].Fingerprint == as[1].Fingerprint || as[0].Fingerprint[:2] != "v:" || as[1].Fingerprint[:2] != "r:" {
		t.Fatalf("fingerprints = %q %q", as[0].Fingerprint, as[1].Fingerprint)
	}
}

// AT6 (H12, T1): the first claim of being blocked goes to another model. The second goes to the planner,
// never to the owner; with no planner to ask, the task is held and its reason says what the worker said.
func TestC7_AT6_BlockedTwiceIsHeldWithoutAPlanner(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	blocked := runner.Step{Reply: `{"summary":"stopped","files_changed":[],"learnings":[],"blocked":"need the staging API key"}`}
	c.fake.Script("worker", blocked, blocked)
	got := c.runAttempts(2)
	if got[0] != model.StatusRepair || got[1] != model.StatusStuck {
		t.Fatalf("statuses = %v, want repair then stuck", got)
	}
	waitFor(t, "the task to be held with the worker's words", func() bool {
		r := c.task0().WaitingReason
		return strings.HasPrefix(r, "Held after 2 tries") && strings.Contains(r, "need the staging API key")
	})
	as := c.attempts(0)
	if as[0].Outcome != model.OutcomeFailed || as[0].Fingerprint != "blocked" || as[1].Fingerprint != "blocked" {
		t.Fatalf("attempts = %+v", as)
	}
}

// H12: the first claim of being blocked is checked by another model, which is
// told the claim may be a mistake; if it does the work the owner is never asked.
func TestH12_FirstBlockGoesToAnotherModel(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{Reply: `{"summary":"stopped","files_changed":[],"learnings":[],"blocked":"The file internal/api/main.go does not exist."}`},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	as := c.attempts(0)
	if len(as) != 2 || as[0].WorkerModel != "m1" || as[1].WorkerModel != "m2" {
		t.Fatalf("attempts = %+v: the second should have gone to m2", as)
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "said it was blocked") || !strings.Contains(calls[1].Prompt, "internal/api/main.go") {
		t.Fatalf("the second prompt does not carry the doubtful claim: %d calls", len(calls))
	}
}

// AC-AT3 (AT2, AT10) and AC-OC1 (engine half): the repair attempt's prompt
// carries the reviewer's issue, the verify check name, the attempt-1 progress
// entry and the previous diff; with a 500 KB repair prompt it still reaches
// the runner intact, by path.
func TestC7_ACAT3_RepairPromptCarriesEvidence_ACOC1_500KB(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	big := strings.Repeat("Release the handle before returning. ", (500<<10)/37+1)
	review, _ := json.Marshal(schema.ReviewOut{
		Verdict: "repair", Summary: "leaks", RepairPrompt: big,
		Issues: []schema.Issue{{Description: "the frobnicator leaks its handle", Severity: "major", File: "T1.txt", Line: 3}},
	})
	c.fake.Script("worker",
		runner.Step{Reply: `{"summary":"added T1","files_changed":["T1.txt"],"learnings":["the cache key needs the tenant id"]}`, Edit: writeWork},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: string(review)}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 {
		t.Fatalf("worker calls = %d", len(calls))
	}
	p1, p2 := calls[0].Prompt, calls[1].Prompt
	if strings.Contains(p1, "Progress log") || strings.Contains(p1, "Repair attempt") {
		t.Fatal("the first attempt's prompt carries repair context")
	}
	for _, want := range []string{
		"the frobnicator leaks its handle",  // reviewer issue
		verify.CheckNoChanges,               // verify check name from the report
		"the cache key needs the tenant id", // attempt-1 progress entry
		"+work of T1",                       // previous diff, new file included
		"Release the handle before returning.",
	} {
		if !strings.Contains(p2, want) {
			t.Fatalf("attempt 2 prompt lacks %q", want)
		}
	}
	if len(p2) < 500<<10 {
		t.Fatalf("prompt = %d bytes, want at least 500 KB", len(p2))
	}
	req := calls[1].Request
	if st, err := os.Stat(req.PromptPath); err != nil || st.Size() != int64(len(p2)) {
		t.Fatalf("prompt.md = %v, %v", st, err)
	}
	if len(req.Message) > 200 || calls[1].PromptErr != nil {
		t.Fatalf("the prompt must travel by path, message %d bytes, err %v", len(req.Message), calls[1].PromptErr)
	}
	as := c.attempts(0)
	if len(as) != 2 || as[0].Outcome != model.OutcomeFailed || as[1].Kind != model.AttemptRepair || as[1].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	}
	entries, err := c.st.ListProgress(context.Background(), c.tasks[0].ID, 10)
	if err != nil || len(entries) != 2 || !strings.Contains(entries[0], "failed") || !strings.Contains(entries[1], "passed") {
		t.Fatalf("progress = %q (%v)", entries, err)
	}
}

// AC-AT2 (AT7, H8): the runner reports the backend unreachable mid-stage. The
// attempt count is unchanged and the stage is retried at once on the other
// backend; an unreachable host is nobody's fault, so no infra retry is counted.
func TestC7_ACAT2_UnreachableRetriesOnAnotherBackend(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4") // gpu is suspended by then (H8)
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrUnreachable, Err: os.ErrDeadlineExceeded},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss[0].Backend != "gpu" || ss[0].Outcome != OutcomeInfraUnreachable || ss[1].Role != "worker" || ss[1].Backend != "gpu2" || ss[1].Model != "m3" {
		t.Fatalf("stages = %+v", ss)
	}
	if as := c.attempts(0); len(as) != 1 || as[0].N != 1 || as[0].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	} else if as[0].WorkerModel != "m3" {
		t.Fatalf("the attempt names worker %q, but m3 did the work", as[0].WorkerModel)
	}
	ins, err := c.st.TaskInputs(ctx, c.effort)
	if err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("an unreachable host was counted as %v infra retries (%v)", ins[0].InfraIDs, err)
	}
}

// AT7: infrastructure failures stop at max_infra_retries with needs_attention,
// the attempts they interrupted never count, and the reason is shown.
func TestC7_AT7_InfraRetriesExhaustNeedsAttention(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"max_infra_retries": "2"})
	c.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	crash := runner.Step{ErrClass: runner.ErrCrash, Err: os.ErrInvalid}
	c.fake.Script("worker", crash, crash, crash)
	c.run()
	waitFor(t, "needs_attention", func() bool { return c.taskStatus() == model.StatusNeedsAttention })
	// The status flips when the last strike is recorded; the attempt is
	// abandoned a moment later.
	waitFor(t, "attempt abandoned", func() bool { as := c.attempts(0); return len(as) == 1 && as[0].Outcome != "" })
	if n := len(c.fake.CallsFor("worker")); n != 2 {
		t.Fatalf("worker calls = %d, want 2", n)
	}
	as := c.attempts(0)
	if len(as) != 1 || as[0].Outcome != model.OutcomeAbandoned {
		t.Fatalf("attempts = %+v", as)
	}
	if r := c.task0().WaitingReason; !strings.Contains(r, "2 infrastructure failures") {
		t.Fatalf("waiting reason = %q", r)
	}
}

// AT7: a stop is not the backend's fault; it counts no infra retry.
func TestC7_AT7_StopDoesNotCountAsInfraRetry(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Block: true})
	c.run()
	waitFor(t, "worker running", func() bool { return len(c.fake.CallsFor("worker")) == 1 })
	ctx := context.Background()
	if err := c.eng.Runs().Stop(ctx, "t", c.slug); err != nil {
		t.Fatal(err)
	}
	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil || len(ss) != 1 || ss[0].Outcome != OutcomeInfraCancel {
		t.Fatalf("stages = %+v (%v)", ss, err)
	}
	if err := c.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	ins, err := c.st.TaskInputs(ctx, c.effort)
	if err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("infra retries = %v (%v)", ins[0].InfraIDs, err)
	}
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomeAbandoned {
		t.Fatalf("attempts = %+v", as)
	}
}

func gitErr(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-c", "user.name=u", "-c", "user.email=u@example.com", "-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		return &exec.ExitError{Stderr: out}
	}
	return nil
}

// AC-GIT1 (GIT5): a worker that runs `git commit -am x` in its worktree (what
// a model with a shell would do) is a policy violation: the commit is
// reverted, audited and flagged on the stage, the attempt closes as
// policy_violation, and the task branch holds only engine commits. Two
// violations (the limit set here) halt the task as needs_attention.
func TestC7_ACGIT1_WorkerCommitIsAViolation(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.eng.deps.MaxPolicyViolations = 2
	commit := runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		if err := writeWork(r); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(r.Workdir, "README"), []byte("changed by the model\n"), 0o644); err != nil {
			return err
		}
		return gitErr(r.Workdir, "commit", "-q", "-am", "x")
	}}
	c.fake.Script("worker", commit, commit, commit)
	c.run()
	waitFor(t, "needs_attention", func() bool { return c.taskStatus() == model.StatusNeedsAttention })
	if err := c.eng.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	as := c.attempts(0)
	if len(as) != 2 || as[0].Outcome != model.OutcomePolicyViolation || as[1].Outcome != model.OutcomePolicyViolation {
		t.Fatalf("attempts = %+v", as)
	}
	ctx := context.Background()
	ss, err := c.st.ListAttemptStages(ctx, as[0].ID)
	if err != nil || len(ss) != 1 || ss[0].Outcome != OutcomePolicyViolation || !strings.Contains(ss[0].RawOutput, "policy violation (reverted)") {
		t.Fatalf("stages = %+v (%v)", ss, err)
	}
	evs, err := c.st.ListEvents(ctx, "stage", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Action == "policy.violation" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("policy.violation events = %d, want 2", n)
	}
	branch := gitsvc.TaskBranch(effortName(c.effort), "T1")
	if log := gitT(t, c.repo, "log", "--format=%s", branch); log != "initial" {
		t.Fatalf("task branch history = %q, want only the base commit", log)
	}
	if n := len(c.fake.CallsFor("reviewer")); n != 0 {
		t.Fatalf("reviewer calls = %d", n)
	}
	if r := c.task0().WaitingReason; !strings.HasPrefix(r, "needs attention") {
		t.Fatalf("waiting reason = %q", r)
	}
}

// AT4, AT7: fingerprints ignore digits, paths and hex ids; backoff doubles
// from 10 s up to 5 min.
func TestC7_FingerprintsAndBackoff(t *testing.T) {
	rep := func(detail string) verify.VerifyReport {
		return verify.VerifyReport{Checks: []verify.Check{{Name: "go test", Details: []string{detail}}}}
	}
	a := verifyFingerprint(rep("pkg/a_test.go:42:7: expected 3, got 4 in /tmp/wt-12345/x at 0xdeadbeef"))
	b := verifyFingerprint(rep("pkg/a_test.go:99:1: expected 5, got 6 in /var/other/9/x at 0xcafef00d"))
	if a != b {
		t.Fatalf("same failure fingerprints differently: %s vs %s", a, b)
	}
	if c := verifyFingerprint(rep("pkg/a_test.go:42:7: undefined: foo")); c == a {
		t.Fatal("different failure fingerprints the same")
	}
	r1 := schema.ReviewOut{Issues: []schema.Issue{{Description: "leak at line 12", File: "a.go"}, {Description: "no test", File: "b.go"}}}
	r2 := schema.ReviewOut{Issues: []schema.Issue{{Description: "No  test", File: "b.go"}, {Description: "leak at line 99", File: "a.go"}}}
	if reviewFingerprint(r1) != reviewFingerprint(r2) {
		t.Fatal("issue order or numbers changed the review fingerprint")
	}
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 300 * time.Second, 300 * time.Second}
	for i, w := range want {
		if got := infraBackoff(i); got != w {
			t.Fatalf("infraBackoff(%d) = %s, want %s", i, got, w)
		}
	}
}

// H11: after an unreadable reply the stage is retried on another model, not on
// the one that just produced it, even when that model is listed first.
func TestH11_RetryAfterGibberishUsesAnotherModel(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{Reply: "Sorry, I can't do that."},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	// H14: the unreadable reply fails the attempt (a strike on the model, no
	// infrastructure retry) and the next attempt goes to another model.
	as := c.attempts(0)
	if len(as) < 2 || as[0].Outcome != model.OutcomeFailed || as[0].Fingerprint != string(FailUnparseable) || as[0].WorkerModel != "m1" {
		t.Fatalf("attempts = %+v: the first should have failed as unparseable on m1", as)
	}
	if as[1].WorkerModel != "m2" {
		t.Fatalf("the second attempt names worker %q, want m2", as[1].WorkerModel)
	}
	ss, err := c.st.ListAttemptStages(context.Background(), as[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Outcome != OutcomeInfraUnparseable || ss[0].Model != "m1" {
		t.Fatalf("stages = %+v", ss)
	}
}

// A reviewer that stalls is not asked again: the retry goes to another reviewer
// model, even on the same backend.
func TestStalledReviewerGoesToAnotherModel(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu2/m3", "gpu2/m4")
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer",
		runner.Step{ErrClass: runner.ErrTimeout, Err: os.ErrDeadlineExceeded},
		runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	ss, err := c.st.ListAttemptStages(context.Background(), c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var revs []string
	for _, st := range ss {
		if st.Role == "reviewer" {
			revs = append(revs, st.Model+":"+st.Outcome)
		}
	}
	if len(revs) != 2 || revs[0] != "m3:"+OutcomeInfraTimeout || revs[1] == "m3:"+OutcomePass {
		t.Fatalf("reviewer stages = %v, want the retry on a model other than m3", revs)
	}
}

// A worker cut off by a full context window is not at fault: the same attempt
// goes to another model, no infra retry is counted and no strike is recorded.
func TestContextFullGoesToAnotherModelWithoutAStrike(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrContext, Err: os.ErrDeadlineExceeded},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss[0].Model != "m1" || ss[0].Outcome != OutcomeInfraContext || ss[1].Role != "worker" || ss[1].Model == "m1" {
		t.Fatalf("stages = %+v: the retry should leave m1", ss)
	}
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	}
	ins, err := c.st.TaskInputs(ctx, c.effort)
	if err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("a full context window spent %v infra retries (%v)", ins[0].InfraIDs, err)
	}
}

// H21, AF-13 3b: a worker that ran out of time is not given the task again while
// another model can take it, and the timeout no longer costs an attempt: it is an
// infrastructure failure, so the same attempt goes on with another model.
func TestH21_AfterAWorkerTimeoutTheNextAttemptUsesAnotherModel(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{Edit: writeWork, ErrClass: runner.ErrTimeout, Err: context.DeadlineExceeded},
		runner.Step{Reply: workerOK})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	as := c.attempts(0)
	if len(as) != 1 || as[0].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v: a timeout must not cost an attempt", as)
	}
	ss, err := c.st.ListAttemptStages(context.Background(), as[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss[0].Model != "m1" || ss[0].Outcome != OutcomeInfraTimeout || ss[1].Role != "worker" || ss[1].Model != "m2" {
		t.Fatalf("stages = %+v: want an infra timeout on m1 and then m2", ss)
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || calls[0].Request.Workdir == "" || calls[0].Request.Workdir != calls[1].Request.Workdir {
		t.Fatal("expected fallback in the original task worktree")
	}
	hint := "## Interrupted worker in this attempt"
	if strings.Contains(calls[0].Prompt, hint) || !strings.Contains(calls[1].Prompt, hint) ||
		!strings.Contains(calls[1].Prompt, "git status --short") {
		t.Fatal("only the replacement worker should be told to inspect its preserved work")
	}

}

// H30: a stage whose model says nothing for the stall time ends as an infrastructure
// timeout, not a failed attempt: a throttled hosted model looks the same. The model
// rests and the same attempt goes on with another model; the stall time is set in minutes.
func TestH30_ASilentStageEndsAsAnInfraTimeoutAndMovesToAnotherModel(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "2"})
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{Block: true},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	as := c.attempts(0)
	if len(as) != 1 || as[0].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v: the stall should not have cost an attempt", as)
	}
	ss, err := c.st.ListAttemptStages(context.Background(), as[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss[0].Role != "worker" || ss[0].Model != "m1" || ss[0].Outcome != OutcomeInfraTimeout || ss[1].Role != "worker" || ss[1].Model != "m2" {
		t.Fatalf("stages = %+v: want an infra timeout on m1 and then m2", ss)
	}
}

// H30: a running effort with nothing in flight and nothing happening for the
// stall time is listed as stalled with what its tasks wait for, and recorded
// once.
func TestH30_AnIdleEffortIsListedAsStalled(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "3"})
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m1") // the worker's own model: nobody can review
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.run()
	ctx := context.Background()
	var item AttentionItem
	stalledCount := 0
	waitFor(t, "stalled listed", func() bool {
		items, _ := c.eng.Attention(ctx)
		stalledCount = 0
		for _, it := range items {
			if it.Kind == "stalled" {
				item = it
				stalledCount++
			}
		}
		return stalledCount == 1
	})
	if stalledCount != 1 {
		t.Fatalf("stalled items = %d, want 1", stalledCount)
	}
	if !strings.Contains(item.Message, "Nothing has moved for") {
		t.Fatalf("message = %q", item.Message)
	}
	c.eng.watchStalls(ctx)
	c.eng.watchStalls(ctx)
	evs, err := c.eng.effortEvents(ctx, c.effort, eventStallDetected)
	if err != nil || len(evs) != 1 {
		t.Fatalf("stall events = %d (%v), want 1", len(evs), err)
	}
}

// H30: a finished (complete/abandoned) effort never reports an idle stall,
// even with stale activity and a running run state.
func TestH30_FinishedEffortDoesNotIdleStall(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "3"})
	ctx := context.Background()
	if err := c.eng.noteEffort(ctx, "tester", "test.activity", c.effort, nil); err != nil {
		t.Fatal(err)
	}
	rs := model.RunRunning
	if _, err := c.st.UpdateEffort(ctx, "tester", c.effort, store.EffortPatch{Status: obsoletePtrStatus(model.EffortComplete), RunState: &rs}); err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	c.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	set, err := c.st.EffectiveSettings(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ss := stallSettings{minutes: set.StallMinutes, limits: c.eng.limitsFor(set)}
	at, _, err := c.eng.IdleStall(ctx, c.slug, ef, ss)
	if err != nil {
		t.Fatal(err)
	}
	if !at.IsZero() {
		t.Fatalf("IdleStall returned non-zero for a finished effort")
	}
}

// H30: stall_minutes 0 never raises a stalled attention item.
func TestH30_NoStallWhenStallMinutesZero(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "0"})
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m1") // the worker's own model: nobody can review
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.run()
	ctx := context.Background()
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == "stalled" {
			t.Fatalf("stalled item raised with stall_minutes 0: %+v", it)
		}
	}
}

// H30: a stalled attention item clears when a stage starts.
func TestH30_StalledClearsWhenStageStarts(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "3"})
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m1") // initially unassignable
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	// Make the effort look idle long enough to stall.
	c.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	var item AttentionItem
	waitFor(t, "stalled listed", func() bool {
		items, _ := c.eng.Attention(ctx)
		for _, it := range items {
			if it.Kind == "stalled" {
				item = it
				return true
			}
		}
		return false
	})
	if item.Kind != "stalled" {
		t.Fatal("expected stalled item")
	}
	// Make a reviewer available so a stage can start.
	c.candidates("global", "", "reviewer", "gpu/m2")
	if err := c.eng.DispatchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Starting a stage clears the stalled item.
	waitFor(t, "stalled cleared", func() bool {
		items, _ := c.eng.Attention(ctx)
		for _, it := range items {
			if it.Kind == "stalled" {
				return false
			}
		}
		return true
	})
}

// Two tasks with no dependency path between them are worked at the same time and
// both reach the integration branch; the chain in a queue, not the engine, decides
// how much runs side by side.
func TestIndependentTasksRunTogether(t *testing.T) {
	defs := []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "a", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}},
		{Key: "T2", Phase: "P", Title: "b", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T2.txt"}},
	}
	c := newChainRun(t, nil, defs)
	var active, peak atomic.Int32
	for i := 0; i < 2; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
			n := active.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(1500 * time.Millisecond)
			active.Add(-1)
			return writeWork(r)
		}})
		c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	}
	c.run()
	waitFor(t, "both tasks passed", func() bool {
		ins, err := c.st.TaskInputs(context.Background(), c.effort)
		return err == nil && len(ins) == 2 && len(c.attempts(0)) == 1 && len(c.attempts(1)) == 1 &&
			c.attempts(0)[0].Outcome == model.OutcomePassed && c.attempts(1)[0].Outcome == model.OutcomePassed
	})
	if peak.Load() != 2 {
		t.Fatalf("at most %d worker(s) ran at once, want 2 independent tasks to overlap", peak.Load())
	}
}

func (c *chainRun) reviewerStages() []string {
	c.t.Helper()
	ss, err := c.st.ListAttemptStages(context.Background(), c.attempts(0)[0].ID)
	if err != nil {
		c.t.Fatal(err)
	}
	var out []string
	for _, st := range ss {
		if st.Role == "reviewer" {
			out = append(out, st.Model+":"+st.Outcome)
		}
	}
	return out
}

// review_panel 2: two different reviewer models must each pass the work before it merges.
func TestReviewPanelAsksTwoModels(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "m2:pass,m4:pass" {
		t.Fatalf("reviewer stages = %s, want m2 then m4, both passing", got)
	}
}

// A panel is best effort: with one reviewer model in the pool, its pass stands.
func TestReviewPanelSettlesForAThinPool(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "m2:pass" {
		t.Fatalf("reviewer stages = %s, want the single pass", got)
	}
}

// One dissenting panel member stops the merge, as a single reviewer's repair does.
func TestReviewPanelDissentSendsTheTaskBack(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"x","severity":"blocker","file":"f","line":1}],"repair_prompt":"fix it","blocked":null}`})
	c.run()
	waitFor(t, "second attempt opened", func() bool { return len(c.attempts(0)) >= 2 })
	as := c.attempts(0)
	if as[0].Outcome == model.OutcomePassed {
		t.Fatalf("attempt 1 = %+v: the dissent should have stopped it", as[0])
	}
	if got := strings.Join(c.reviewerStages(), ","); got != "m2:pass,m4:repair" {
		t.Fatalf("reviewer stages = %s", got)
	}
}

// A rate-limited worker goes to the next model at once: the model rests, no infra
// retry is spent, and the task passes on the other model.
func TestRateLimitedModelRestsAndWorkMovesOn(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrRateLimit, Err: os.ErrDeadlineExceeded},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss[0].Model != "m1" || ss[0].Outcome != OutcomeInfraRateLimit || ss[1].Role != "worker" || ss[1].Model != "m3" {
		t.Fatalf("stages = %+v: the retry should leave m1 for m3", ss)
	}
	rs, err := c.st.ModelRests(ctx)
	if err != nil || len(rs) != 1 || rs[0].Model != "m1" || rs[0].Reason != "rate limited" {
		t.Fatalf("rests = %+v, %v: want m1 resting for a rate limit", rs, err)
	}
	if ins, err := c.st.TaskInputs(ctx, c.effort); err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("a rate limit spent infra retries %v (%v)", ins[0].InfraIDs, err)
	}
	for _, call := range c.fake.CallsFor("worker") {
		if strings.Contains(call.Prompt, "## Interrupted worker in this attempt") {
			t.Fatal("rate limiting alone must not imply partially completed work")
		}
	}

}

// When every worker candidate is resting the task waits and says until when; waking
// the model resumes it with no other action.
func TestAllModelsRestingWaitsThenResumes(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	ctx := context.Background()
	if _, err := c.st.RestModel(ctx, "gpu", "m1", "rate limited", time.Hour, time.Hour, c.eng.deps.Clock()); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task waits with the reason", func() bool {
		ts, err := c.st.ListTasks(ctx, c.effort)
		return err == nil && len(ts) == 1 && strings.Contains(ts[0].WaitingReason, "resting until")
	})
	if c.taskStatus() == model.StatusPassed || len(c.attempts(0)) != 0 && c.attempts(0)[0].Outcome != "" {
		t.Fatal("the task ran while its only model was resting")
	}
	if err := c.eng.WakeModel(ctx, "gpu", "m1"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.WakeModel(ctx, "gpu", "m1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("waking a model that is not resting = %v, want ErrNotFound", err)
	}
	waitFor(t, "task passed after the model woke", func() bool { return c.taskStatus() == model.StatusPassed })
}

// A held model that is resting keeps its work: the task waits for it instead of
// moving to the next candidate. Releasing the hold lets the work move on.
func TestHeldRestingModelKeepsItsWork(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	ctx := context.Background()
	if _, err := c.st.RestModel(ctx, "gpu", "m1", "rate limited", time.Hour, time.Hour, c.eng.deps.Clock()); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.SetModelHold(ctx, "gpu", "m1", true); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task waits for the held model", func() bool {
		ts, err := c.st.ListTasks(ctx, c.effort)
		return err == nil && len(ts) == 1 && strings.Contains(ts[0].WaitingReason, "model m1 on gpu is resting until")
	})
	if c.taskStatus() == model.StatusPassed {
		t.Fatal("the task moved to another model while the held one rested")
	}
	if err := c.eng.SetModelHold(ctx, "gpu", "m1", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "task passed on the next candidate once the hold ended", func() bool { return c.taskStatus() == model.StatusPassed })
}

// Editing a task of a running effort with EditTaskAndResume keeps the queue approved
// under the new hash and the run going; plain EditTask sends it back to draft.
func TestEditTaskAndResumeKeepsApprovalAndRun(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	ctx := context.Background()
	appr := model.EffortQueueAppr
	if _, err := c.st.UpdateEffort(ctx, "tester", c.effort, store.EffortPatch{Status: &appr}); err != nil {
		t.Fatal(err)
	}
	q, err := c.st.GetQueue(ctx, c.effort)
	if err != nil || len(q.Tasks) == 0 {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	def := q.Tasks[0]
	def.Title += " (edited)"
	nq, err := c.eng.EditTaskAndResume(ctx, "tester", c.effort, def)
	if err != nil {
		t.Fatal(err)
	}
	if nq.Hash == q.Hash || nq.Status != "approved" {
		t.Fatalf("queue after edit: hash %s (was %s), status %s: want a new hash, approved", nq.Hash, q.Hash, nq.Status)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil || ef.Status == model.EffortQueueDraft {
		t.Fatalf("effort = %+v, %v: an approved queue's edit must not leave it in draft", ef.Status, err)
	}
}

// Changing a task while it is written ends that step at once, and leaves the steps of other tasks alone.
func TestAnEditEndsTheStepOfTheOldText(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}},
	})
	ctx := context.Background()
	q, err := c.st.GetQueue(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	approved := model.EffortQueueAppr
	if _, err := c.st.UpdateEffort(ctx, "t", c.effort, store.EffortPatch{Status: &approved}); err != nil {
		t.Fatal(err)
	}
	stages := make([]model.Stage, 2)
	for i := range stages {
		att, err := c.st.StartAttempt(ctx, c.tasks[i].ID, model.AttemptNormal, "", "m2")
		if err != nil {
			t.Fatal(err)
		}
		if stages[i], err = c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "m2", QueueHash: q.Hash}); err != nil {
			t.Fatal(err)
		}
		hash, err := c.eng.stageInputHash(ctx, c.slug, stages[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := c.st.SetStageInputHash(ctx, stages[i].ID, hash); err != nil {
			t.Fatal(err)
		}
	}
	def := c.tasks[0].TaskDef
	def.Prompt = "do something else"
	if _, err := c.eng.EditTaskAndResume(ctx, "t", c.effort, def); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{OutcomeInfraCancel, ""} {
		if got, err := c.st.GetStage(ctx, stages[i].ID); err != nil || got.Outcome != want {
			t.Errorf("step of task %d ended %q, want %q (%v)", i+1, got.Outcome, want, err)
		}
	}
}

// Risky tasks need a reviewer from a different family, and both are asked.
func TestRiskyReviewPanelAsksTwoFamilies(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "m2:pass,m4:pass" {
		t.Fatalf("reviewer stages = %s, want m2 then m4, both passing", got)
	}
}

// A risky task with only one reviewer family waits instead of passing.
func TestRiskyReviewPanelWaitsWithOneFamily(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task waiting", func() bool { return c.task0().WaitingReason != "" })
	if c.taskStatus() == model.StatusPassed {
		t.Fatalf("risky task passed on a single family")
	}
	if !strings.Contains(c.task0().WaitingReason, "risky task: a reviewer from a second model family is required") {
		t.Fatalf("waiting reason = %q, want the risky-panel explanation", c.task0().WaitingReason)
	}
}

// A risky task may take its second reviewer from the worker's own family: only
// the worker's own model is excluded, not the whole family. Real family names
// (claude/openai) are used so family counting is distinguishable from model
// counting; the second seat comes from the worker's family (claude-opus).
func TestRiskyReviewPanelAsksWorkerFamilySecondSeat(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	c.addBackend("gpu2", 3, false, false, "claude-sonnet", "gpt-6", "claude-opus")
	c.candidates("global", "", "worker", "gpu2/claude-sonnet")
	c.candidates("global", "", "reviewer", "gpu2/gpt-6", "gpu2/claude-opus")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "gpt-6:pass,claude-opus:pass" {
		t.Fatalf("reviewer stages = %s, want gpt-6 then claude-opus (worker's family), both passing", got)
	}
}

// Two reviewers in one family count as one family, so a risky task with only
// that family available waits instead of passing. Real family names (openai)
// are used so this fails if family counting regresses to model counting.
func TestRiskyReviewPanelWaitsOnSameFamilyPair(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	c.addBackend("gpu2", 3, false, false, "gpt-4", "gpt-4o", "o3")
	c.candidates("global", "", "worker", "gpu2/gpt-4")
	c.candidates("global", "", "reviewer", "gpu2/gpt-4o", "gpu2/o3")
	if err := c.st.AddFamily(context.Background(), "t", "openai"); err != nil {
		t.Fatal(err)
	}
	if err := c.st.UpdateBackend(context.Background(), "t", store.Backend{
		Name:    "gpu2",
		Host:    "http://127.0.0.1:11434",
		APIType: "ollama",
		Slots:   3,
		Models: []store.BackendModel{
			{Model: "gpt-4", Family: "openai"},
			{Model: "gpt-4o", Family: "openai"},
			{Model: "o3", Family: "openai"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task waiting", func() bool { return c.task0().WaitingReason != "" })
	if c.taskStatus() == model.StatusPassed {
		t.Fatalf("risky task passed on a single family (gpt-4o and o3 are both openai)")
	}
}

const (
	unavailableReviewerBackend = "opencode-go"
	unavailableReviewerModel   = "muse-spark-1.3-contributor"
	alternateReviewerModel     = "kimi-test"
)

// unavailableReviewerCrash uses the CLI error text inside runner.Error.Msg.
// The fake wraps it in the same "runner: crash: ..." error as the real adapter.
func unavailableReviewerCrash(model string) runner.Step {
	return runner.Step{
		Match:    func(req runner.Request) bool { return req.Model == model },
		ErrClass: runner.ErrCrash,
		Err:      errors.New("Model unavailable: " + unavailableReviewerBackend + "/" + model),
	}
}

func newUnavailableReviewerRun(t *testing.T, clock func() time.Time) *chainRun {
	t.Helper()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.eng.deps.Clock = clock
	c.addBackend(unavailableReviewerBackend, 2, false, false, unavailableReviewerModel, alternateReviewerModel)
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	return c
}

func TestUnavailableReviewerRetriesOnIndependentModel(t *testing.T) {
	ctx := context.Background()
	_ = ctx
	now := time.Now().Add(time.Minute)
	c := newUnavailableReviewerRun(t, func() time.Time { return now })
	// The unavailable model is first in the list, so the first review goes to it and crashes.
	c.candidates("global", "", "reviewer", unavailableReviewerBackend+"/"+unavailableReviewerModel,
		unavailableReviewerBackend+"/"+alternateReviewerModel)
	crash := unavailableReviewerCrash(unavailableReviewerModel)
	// The second crash is available only to demonstrate the bad base pick.
	c.fake.Script("reviewer", crash, crash, runner.Step{
		Match: func(req runner.Request) bool { return req.Model == alternateReviewerModel },
		Reply: reviewPass,
	})
	c.run()
	waitFor(t, "second reviewer dispatched", func() bool { return len(c.fake.CallsFor("reviewer")) >= 2 })
	calls := c.fake.CallsFor("reviewer")
	if calls[0].Request.Model != unavailableReviewerModel || calls[1].Request.Model != alternateReviewerModel {
		t.Fatalf("reviewer calls = %q, %q, want the first-listed model then the independent same-backend alternate",
			calls[0].Request.Model, calls[1].Request.Model)
	}
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	atts := c.attempts(0)
	if len(atts) != 1 || atts[0].N != 1 || atts[0].Outcome != model.OutcomePassed ||
		atts[0].ReviewerModel != alternateReviewerModel || atts[0].ReviewIndependence != model.IndependenceFamily {
		t.Fatalf("attempts = %+v, want one passing attempt with an independent reviewer", atts)
	}
	stages, err := c.st.ListAttemptStages(ctx, atts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 5 || stages[0].Role != "worker" || stages[0].Outcome != OutcomePass ||
		stages[1].Role != "verify" || !verifyPassed(stages[1]) ||
		stages[2].Outcome != OutcomeInfraCrash ||
		stages[2].RawOutput != "runner: crash: Model unavailable: opencode-go/muse-spark-1.3-contributor" ||
		stages[3].Role != "reviewer" || stages[3].Outcome != OutcomePass {
		t.Fatalf("stages = %+v, want one worker and verifier pass before the two reviews", stages)
	}
	if len(c.fake.CallsFor("reviewer")) != 2 {
		t.Fatal("unexpected additional reviewer call")
	}
}

func TestUnavailableReviewerPoolWaitsAndRespectsRetryLimit(t *testing.T) {
	ctx := context.Background()
	start := time.Now().Add(time.Minute)
	var elapsed atomic.Int64
	c := newUnavailableReviewerRun(t, func() time.Time { return start.Add(time.Duration(elapsed.Load())) })
	c.setLimits(map[string]string{"max_infra_retries": "3"})
	c.candidates("global", "", "reviewer", unavailableReviewerBackend+"/"+unavailableReviewerModel,
		unavailableReviewerBackend+"/"+alternateReviewerModel)
	crash := unavailableReviewerCrash(unavailableReviewerModel)
	c.fake.Script("reviewer", crash, crash, unavailableReviewerCrash(alternateReviewerModel))
	c.run()
	waitFor(t, "pool waiting or retry limit reached", func() bool {
		return strings.Contains(c.task0().WaitingReason, "is resting until") || c.taskStatus() == model.StatusNeedsAttention
	})
	for range 5 {
		if err := c.eng.Advance(ctx); err != nil {
			t.Fatal(err)
		}
	}
	calls := c.fake.CallsFor("reviewer")
	if len(calls) != 2 || calls[0].Request.Model != unavailableReviewerModel || calls[1].Request.Model != alternateReviewerModel {
		t.Fatalf("reviewer calls while pool is unavailable = %d, want each model tried once", len(calls))
	}
	atts := c.attempts(0)
	if len(atts) != 1 || atts[0].Outcome != "" {
		t.Fatalf("attempts while both reviewers are resting = %+v, want one open attempt", atts)
	}
	inputs, err := c.st.TaskInputs(ctx, c.effort)
	if err != nil || len(inputs) != 1 || len(inputs[0].InfraIDs) != 1 {
		t.Fatalf("infra counts while waiting = %+v, err = %v, want one retry charged", inputs, err)
	}

	// Advance the test clock rather than waiting for the model rest to expire.
	rests, err := c.st.ModelRests(ctx)
	if err != nil || len(rests) != 2 {
		t.Fatalf("model rests = %+v, err = %v, want both reviewers resting", rests, err)
	}
	elapsed.Store(int64(time.UnixMilli(rests[0].Until).Sub(start)))
	if err := c.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "attempt abandoned at retry limit", func() bool {
		return c.attempts(0)[0].Outcome == model.OutcomeAbandoned
	})
	calls = c.fake.CallsFor("reviewer")
	if len(calls) != 3 || calls[2].Request.Model != unavailableReviewerModel || c.taskStatus() != model.StatusNeedsAttention {
		t.Fatalf("after expiry: reviewer calls = %+v, status = %s", calls, c.taskStatus())
	}
	ins, err := c.st.TaskInputs(ctx, c.effort)
	if err != nil || len(ins) != 1 || len(ins[0].InfraIDs) != 3 {
		t.Fatalf("infra retries = %+v, err = %v, want one count per crash", ins, err)
	}
	if len(c.attempts(0)) != 1 || len(c.fake.CallsFor("worker")) != 1 {
		t.Fatal("reviewer failures reran the worker or opened a new attempt")
	}
}

func TestOrdinaryReviewerCrashStillRetriesSameModel(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Add(time.Minute)
	c := newUnavailableReviewerRun(t, func() time.Time { return now })
	c.candidates("global", "", "reviewer", unavailableReviewerBackend+"/"+unavailableReviewerModel)
	c.fake.Script("reviewer", runner.Step{ErrClass: runner.ErrCrash, Err: errors.New("exit 2")},
		runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed after normal retry", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("reviewer")
	if len(calls) != 2 || calls[0].Request.Model != unavailableReviewerModel || calls[1].Request.Model != unavailableReviewerModel {
		t.Fatalf("reviewer calls = %+v, want retry on the sole reviewer", calls)
	}
	rests, err := c.st.ModelRests(ctx)
	if err != nil || len(rests) != 0 {
		t.Fatalf("model rests after generic crash = %+v, err = %v", rests, err)
	}
}

func TestCredentialRejectionAcrossRoles(t *testing.T) {
	for _, role := range []string{"worker", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, chainDefs()[:1])
			start := time.Now()
			var elapsed atomic.Int64
			c.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
			c.addBackend("rejected", 2, false, false, "first", "sibling")
			c.addBackend("alternate", 2, false, false, "reserve")
			for _, r := range []string{role, "planner", "coordinator"} {
				c.candidates("global", "", r, "rejected/first", "rejected/sibling", "alternate/reserve")
			}
			c.fake.Script(role, runner.Step{ErrClass: runner.ErrCredentialRejected, Err: errors.New("synthetic-secret"), Reply: "partial synthetic-secret"})
			c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
			c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
			c.run()
			waitFor(t, "credential retry passed", func() bool { return c.taskStatus() == model.StatusPassed })
			calls := c.fake.CallsFor(role)
			if len(calls) != 2 || calls[0].Request.Backend.Name != "rejected" || calls[1].Request.Backend.Name != "alternate" {
				t.Fatal("did not switch backends")
			}
			atts := c.attempts(0)
			if len(atts) != 1 {
				t.Fatal("opened another attempt")
			}
			stages, err := c.st.ListAttemptStages(ctx, atts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, s := range stages {
				if s.Backend == "rejected" {
					found = true
					if s.Outcome != "infra:credential_rejected" || strings.Contains(s.RawOutput, "synthetic-secret") {
						t.Error("unsafe or incorrect durable stage")
					}
				}
			}
			if !found {
				t.Fatal("missing rejected stage")
			}
			if role == "reviewer" && len(c.fake.CallsFor("worker")) != 1 {
				t.Fatal("reran completed worker")
			}
			p, err := c.st.GetProject(ctx, c.slug)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"alternate", "rejected"} {
				pk, why, err := c.eng.pickCoordinator(ctx, p)
				if err != nil || why != "" || pk.Backend != want {
					t.Fatalf("coordinator pick=%v reason=%s err=%v want=%s", pk, why, err, want)
				}
				pk, _, why, err = c.eng.pickEffortStage(ctx, p, "planner", nil, "")
				if err != nil || why != "" || pk.Backend != want {
					t.Fatalf("planner pick=%v reason=%s err=%v want=%s", pk, why, err, want)
				}
				elapsed.Store(int64(time.Hour))
			}
		})
	}
}

func TestUnavailableWorkerFailsOverWithinBackend(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	now := time.Now().Add(time.Minute)
	c.eng.deps.Clock = func() time.Time { return now }
	c.addBackend(unavailableReviewerBackend, 2, false, false, unavailableReviewerModel, alternateReviewerModel)
	c.candidates("global", "", "worker", unavailableReviewerBackend+"/"+unavailableReviewerModel,
		unavailableReviewerBackend+"/"+alternateReviewerModel)
	crash := unavailableReviewerCrash(unavailableReviewerModel)
	c.fake.Script("worker", crash, crash, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "worker rerouted", func() bool { return len(c.fake.CallsFor("worker")) >= 2 })
	calls := c.fake.CallsFor("worker")
	if got := calls[1].Request.Model; got != alternateReviewerModel {
		t.Fatalf("second worker = %s, want eligible sibling %s", got, alternateReviewerModel)
	}
	waitFor(t, "verified work accepted", func() bool { return c.taskStatus() == model.StatusPassed })
	if attempts := c.attempts(0); len(attempts) != 1 || attempts[0].WorkerModel != alternateReviewerModel {
		t.Fatalf("expected failover within one attempt, got %+v", attempts)
	}
}

func TestUnavailableCoordinatorModelIsAlsoSkippedByPlanner(t *testing.T) {
	ctx := context.Background()
	c := newCoordinatorBlocked(t)
	c.addBackend(unavailableReviewerBackend, 2, false, false, unavailableReviewerModel, alternateReviewerModel)
	for _, role := range []string{"coordinator", "planner"} {
		c.candidates("global", "", role, unavailableReviewerBackend+"/"+unavailableReviewerModel,
			unavailableReviewerBackend+"/"+alternateReviewerModel)
	}
	c.fake.Script("coordinator", unavailableReviewerCrash(unavailableReviewerModel))
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "unavailable coordinator", func() bool { return len(doneCoordinator(c)) == 1 })
	project, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	picked, _, reason, err := c.eng.pickEffortStage(ctx, project, "planner", nil, "")
	if err != nil || reason != "" || picked.Model != alternateReviewerModel {
		t.Fatalf("planner picked %+v after coordinator crash, reason %q, error %v", picked, reason, err)
	}
}

// A replacement repair worker and its reviewer must both receive the current
// task after historical findings, including when the task was edited between attempts.
func TestRepairHonorsCurrentCoordinatorGuidance(t *testing.T) {
	const old = "Restore revision old-111 for the panel."
	const other = "Keep the independent decode regression covered."
	const current = "COORDINATOR NOTE (for worker AND reviewer): Preserve revision new-222 and its scroll behavior."
	defs := chainDefs()[:1]
	defs[0].Prompt = "Implement the panel. " + old
	c := newChainRun(t, nil, defs)
	result, _ := json.Marshal(schema.ReviewOut{
		Verdict: "repair", Summary: "panel needs repair", RepairPrompt: old,
		Issues: []schema.Issue{{Severity: "major", Description: other, File: "T1.txt"}},
	})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: string(result)}, runner.Step{Reply: reviewPass})
	c.runAttempts(1)
	defs[0].Prompt += "\n\n" + current
	q, err := c.st.EditTask(context.Background(), "coordinator", c.effort, defs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.ApproveQueue(context.Background(), "coordinator", c.effort, q.Hash); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().RunOne(context.Background(), "coordinator", c.slug); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "replacement repair complete", func() bool { return c.taskStatus() == model.StatusPassed })
	for _, role := range []string{"worker", "reviewer"} {
		calls := c.fake.CallsFor(role)
		if len(calls) != 2 {
			t.Fatalf("%s calls = %d", role, len(calls))
		}
		p := calls[1].Prompt
		last := strings.LastIndex(p, current)
		if last < 0 || !strings.Contains(p, "Apply the current task below") || last < strings.LastIndex(p, old) {
			t.Errorf("%s did not receive the current ruling after superseded guidance", role)
		}
		t.Logf("%s prompt bytes=%d; previous scope at %d, latest coordinator edit at %d", role, len(p), strings.LastIndex(p, old), last)
		if role == "worker" && (!strings.Contains(p, "> "+old) || !strings.Contains(p, other) || last < strings.Index(p, "### Changes so far")) {
			t.Error("worker repair history, unrelated finding, or final precedence missing")
		}
		if strings.Contains(calls[0].Prompt, current) {
			t.Errorf("first %s unexpectedly had later guidance", role)
		}
	}
}

// Stage stall: a queued stage past stall_minutes raises one attention item that
// clears when the stage changes.
func TestH30_QueuedStagePastStallMinutesClearsOnChange(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })

	h := newHarness(t)
	h.start()
	ctx := context.Background()

	repo := t.TempDir()
	if err := os.MkdirAll(repo+"/.git", 0755); err != nil {
		t.Fatal(err)
	}
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	sg, err := h.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "plan_reviewer", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}

	h.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }

	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, it := range items {
		if it.Kind == "stalled" && it.Stage == sg.ID {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("stage stalled items = %d, want 1: %+v", found, items)
	}

	// A model that rests until its usage is back is no reason to call the owner.
	now := h.eng.deps.Clock()
	if err := h.st.RestModelUntil(ctx, "b", "m1", "usage limit", now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if items, err = h.eng.computeAttention(ctx); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Stage == sg.ID {
			t.Errorf("a wait for a resting model is announced: %+v", it)
		}
	}

	// Clearing on change: start the stage, which updates last activity.
	if err := h.st.StartStage(ctx, sg.ID, "job"); err != nil {
		t.Fatal(err)
	}
	h.eng.deps.Clock = time.Now
	items, err = h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == "stalled" && it.Stage == sg.ID {
			t.Fatalf("stage stalled item did not clear on change: %+v", items)
		}
	}
}

// A seat that is busy or resting turns a stage away; the seat is not at fault and neither is the task.
// The stage is re-picked in the SAME attempt after a short wait: no attempt is abandoned and started
// over (each restart made a fresh worktree and a fresh stage; 47 of them in one afternoon), and no infra
// retry is spent, however often the seat says busy.
func TestBusySeatIsRepickedInTheSameAttemptWithoutAStrike(t *testing.T) {
	old := seatBusyRepickAfter
	seatBusyRepickAfter = 10 * time.Millisecond
	t.Cleanup(func() { seatBusyRepickAfter = old })
	c := newChainRun(t, nil, chainDefs()[:1])
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2")
	busy := runner.Step{ErrClass: runner.ErrSeatBusy, Err: errors.New("seat fb-1 looks busy; the stage is re-picked later")}
	c.fake.Script("worker", busy, busy, busy, busy, busy, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	if n := len(c.attempts(0)); n != 1 {
		t.Fatalf("%d attempts: a busy seat must not abandon the attempt and start another", n)
	}
	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	busyStages := 0
	for _, s := range ss {
		if s.Outcome == OutcomeInfraSeatBusy {
			busyStages++
		}
	}
	if busyStages != 5 {
		t.Fatalf("%d stages ended infra:seat_busy, want 5 (stages %+v)", busyStages, ss)
	}
	if ins, err := c.st.TaskInputs(ctx, c.effort); err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("a busy seat spent infra retries %v (%v)", ins[0].InfraIDs, err)
	}
}

// A seat in use elsewhere resubmits the stage at once in the same attempt, with no strike.
func TestSeatInUseResubmitsAtOnceWithoutAStrike(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2")
	inUse := runner.Step{ErrClass: runner.ErrSeatInUse, Err: errors.New("seat fb-1 is in use elsewhere")}
	c.fake.Script("worker", inUse, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	if n := len(c.attempts(0)); n != 1 {
		t.Fatalf("%d attempts: a seat in use must not abandon the attempt and start another", n)
	}
	ss, err := c.st.ListAttemptStages(ctx, c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	inUseStages := 0
	for _, s := range ss {
		if s.Outcome == OutcomeInfraSeatInUse {
			inUseStages++
		}
	}
	if inUseStages != 1 {
		t.Fatalf("%d stages ended infra:seat_in_use, want 1 (stages %+v)", inUseStages, ss)
	}
	if ins, err := c.st.TaskInputs(ctx, c.effort); err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("a seat in use spent infra retries %v (%v)", ins[0].InfraIDs, err)
	}
}

// When every worker is a seat, a text too long for one is too long for all. The task must not wait for ever: the try
// ends and the next one gets a newly written text.
func TestATextTooLongForEverySeatEndsTheTry(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	if _, err := c.st.DB().ExecContext(t.Context(), "UPDATE backends SET api_type=? WHERE name='gpu'", seatType); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrContext, Err: errors.New("the task is 92 KiB")},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if as := c.attempts(0); len(as) != 2 || as[0].Fingerprint != string(FailTooLong) || as[1].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	}
}

// A seat refused a text for its length. Once the owner lets seats take longer ones, the same text goes to a seat.
func TestALongerLimitLetsSeatsTakeTheText(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	st := c.stageWithPrompt(t, 90<<10)
	set, err := c.st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c.eng.tooLongForSeats(set, st) {
		t.Fatal("90 KiB are under the built-in limit")
	}
	if err := c.st.UpdateSettings(t.Context(), "owner", map[string]string{store.TuneSeatTask: "80"}); err != nil {
		t.Fatal(err)
	}
	if set, err = c.st.GetSettings(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !c.eng.tooLongForSeats(set, st) {
		t.Fatal("90 KiB are over a limit of 80")
	}
}

// stageWithPrompt is a stage whose text has this size.
func (c *chainRun) stageWithPrompt(t *testing.T, size int) model.Stage {
	t.Helper()
	st := model.Stage{ID: 4711}
	dir := c.eng.StageDir(st.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return st
}
