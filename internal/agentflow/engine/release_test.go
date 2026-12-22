package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

const releaseTestBranch = "feature/release"

func TestNativeReleaseFromApprovedFRD(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	main := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-qc", releaseTestBranch)
	writeFile(t, filepath.Join(repo, "target.txt"), "target-only\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "advance target")
	base := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-q", "main")

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2", "gpu/m3")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	p.FeedbackCmds = []string{"test -r README"}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: acceptOK},
		runner.Step{Reply: acceptOK, Edit: func(r runner.Request) error {
			if r.Model != "m2" {
				return fmt.Errorf("release reviewer model is %s", r.Model)
			}
			for _, name := range []string{"a.txt", "target.txt"} {
				if _, err := os.Stat(filepath.Join(r.Workdir, name)); err != nil {
					return err
				}
			}
			matches, err := filepath.Glob(filepath.Join(r.Workdir, "docs", "releases", "*.md"))
			if err != nil || len(matches) == 0 {
				return fmt.Errorf("release notes missing from review checkout: %v", err)
			}
			return nil
		}},
	)
	logReleaseFailure(t, f.st, f.eng, f.effort)
	f.startEngine()
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortComplete)

	receipt, err := f.eng.ReleaseStatus(ctx, f.effort)
	if err != nil || receipt == nil || receipt.State != "merged" || receipt.Branch != releaseTestBranch || receipt.Candidate.Base != base {
		t.Fatalf("release receipt = %+v, %v", receipt, err)
	}
	// AC1: the merge keeps the release-notes file written before review.
	lsTree := gitT(t, repo, "ls-tree", "-r", "--name-only", releaseTestBranch)
	if !strings.Contains(lsTree, "docs/releases/") {
		t.Fatalf("release branch missing release notes after merge:\n%s", lsTree)
	}
	want := receipt.Candidate.Commit + " " + base + " " + receipt.Candidate.Source
	if got := gitT(t, repo, "rev-list", "--parents", "-1", releaseTestBranch); got != want {
		t.Fatalf("target commit and parents = %s, want %s", got, want)
	}
	if got := gitT(t, repo, "rev-parse", "HEAD"); got != main {
		t.Fatalf("operator checkout HEAD = %s, want %s", got, main)
	}
	if got := gitT(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("operator checkout changed: %s", got)
	}
	calls := f.fake.CallsFor("reviewer")
	last := calls[len(calls)-1]
	if !strings.Contains(last.Prompt, receipt.Candidate.Commit) || !strings.Contains(last.Prompt, "FRD-T") {
		t.Fatalf("release review prompt did not bind the exact commit and approved FRD: %.240q", last.Prompt)
	}
	if !strings.Contains(last.Prompt, "Diff summary") || !strings.Contains(last.Prompt, "a.txt") {
		t.Fatalf("release review prompt missing diff summary: %.240q", last.Prompt)
	}
	if _, err := os.Stat(last.Request.Workdir); !os.IsNotExist(err) {
		t.Fatalf("release review checkout was not removed: %v", err)
	}
	mergedEvents, err := f.eng.effortEvents(ctx, f.effort, eventReleaseMerged)
	if err != nil || len(mergedEvents) != 1 {
		t.Fatalf("release_merged events = %d, %v", len(mergedEvents), err)
	}
	if commands, err := f.eng.PushInstructions(ctx, f.effort); err != nil || len(commands) != 0 {
		t.Fatalf("completed native release showed legacy commands: %v, %v", commands, err)
	}
	if err := f.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	if events, err := f.eng.effortEvents(ctx, f.effort, eventReleaseMerged); err != nil || len(events) != 1 {
		t.Fatalf("release receipt written %d times: %v", len(events), err)
	}
}

func TestNativeReleaseBlocksOnReviewGap(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, []string{"test -r README"}, chainDefs()[:1])
	c.eng.deps.Verify = testReleaseExecutor{eng: c.eng}
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	gitT(t, c.repo, "branch", releaseTestBranch)
	before := gitT(t, c.repo, "rev-parse", releaseTestBranch)
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptGap})
	logReleaseFailure(t, c.st, c.eng, c.effort)
	// The repair rounds are already used up, so the gap blocks the release.
	for i := 0; i < 2; i++ {
		if err := c.eng.noteEffort(ctx, SystemActor, eventReleaseGaps, c.effort, map[string]any{"round": i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	c.run()
	waitFor(t, "release review gap", func() bool {
		r, _ := c.eng.ReleaseStatus(ctx, c.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "Release review did not pass")
	})
	if got := gitT(t, c.repo, "rev-parse", releaseTestBranch); got != before {
		t.Fatalf("failed review advanced release from %s to %s", before, got)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil || ef.Status == model.EffortComplete {
		t.Fatalf("release with gaps marked complete: %+v, %v", ef, err)
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Effort == c.effort && item.Kind == "release_blocked" {
			return
		}
	}
	t.Fatalf("release blocker missing from attention: %+v", items)
}

func logReleaseFailure(t *testing.T, s *store.Store, e *Engine, effort int64) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx := context.Background()
		ef, _ := s.GetEffort(ctx, effort)
		plan, _ := e.PlanView(ctx, effort)
		r, _ := e.ReleaseStatus(ctx, effort)
		t.Logf("effort status=%s run=%s wait=%q release=%+v", ef.Status, e.runs.State(ef.Project), plan.Waiting, r)
		stages, _ := s.ListEffortStages(ctx, effort)
		for _, st := range stages {
			t.Logf("stage %d %s %s %s %.500q", st.ID, st.Role, st.PromptRef, st.Outcome, st.RawOutput)
		}
	})
}

// The lane and checkout are real. Stub the feedback executor for the release
// because sandbox-exec cannot nest under the development sandbox on macOS.
type testReleaseExecutor struct{ eng *Engine }

func (x testReleaseExecutor) Execute(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) (StageResult, error) {
	if !isReleaseVerify(st) {
		return (verifyExecutor{e: x.eng}).Execute(ctx, rc, st, p)
	}
	dir, err := x.eng.releaseCandidateWorktree(ctx, st, p.Project)
	if err != nil {
		return StageResult{}, err
	}
	plan, err := x.eng.releasePlanForStage(ctx, st)
	if err != nil {
		return StageResult{}, err
	}
	head, err := x.eng.deps.Git.Head(ctx, dir)
	if err != nil {
		return StageResult{}, err
	}
	if head.Branch != "" || head.Commit != plan.Candidate.Commit {
		return StageResult{}, fmt.Errorf("verification checkout %s at %s, want detached %s", head.Branch, head.Commit, plan.Candidate.Commit)
	}
	if _, err := os.ReadFile(filepath.Join(dir, "README")); err != nil {
		return StageResult{}, err
	}
	return releaseVerificationResult(verify.VerifyReport{Pass: true, Checks: []verify.Check{{Name: "test candidate checkout", Pass: true}}})
}

// A release review that finds gaps adds repair tasks (R1-n) instead of waiting
// for a person (UNIFIED-47).
func TestNativeReleaseGapsBecomeRepairTasks(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, []string{"test -r README"}, chainDefs()[:1])
	c.eng.deps.Verify = testReleaseExecutor{eng: c.eng}
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	gitT(t, c.repo, "branch", releaseTestBranch)
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptGap})
	logReleaseFailure(t, c.st, c.eng, c.effort)
	c.run()
	waitFor(t, "a repair task for the release gap", func() bool {
		tasks, err := c.st.ListTasks(ctx, c.effort)
		if err != nil {
			return false
		}
		for _, tk := range tasks {
			if strings.HasPrefix(tk.Key, "R1-") {
				return true
			}
		}
		return false
	})
	if evs, err := c.eng.effortEvents(ctx, c.effort, eventReleaseGaps); err != nil || len(evs) != 1 {
		t.Fatalf("release.gaps events = %d, %v", len(evs), err)
	}
}

func TestReleaseStatusAllStages(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	cand := &gitsvc.ReleaseCandidate{Commit: "abc123", Base: "base", Source: "src"}

	cases := []struct {
		action string
		state  string
		reason string
	}{
		{eventReleasePrepared, "prepared", ""},
		{eventReleaseVerifying, "verifying", ""},
		{eventReleaseReviewing, "reviewing", ""},
		{eventReleaseBlocked, "blocked", "boom"},
		{eventReleaseMerged, "merged", ""},
		{eventReleaseResumed, "prepared", ""},
	}
	for _, c := range cases {
		detail := ReleaseView{Branch: "release", Candidate: cand}
		if c.action == eventReleaseBlocked {
			detail = ReleaseView{Branch: "release", Reason: c.reason}
		}
		if err := h.eng.noteEffort(ctx, SystemActor, c.action, effort, detail); err != nil {
			t.Fatal(err)
		}
		r, err := h.eng.ReleaseStatus(ctx, effort)
		if err != nil || r == nil || r.State != c.state || r.Branch != "release" {
			t.Fatalf("%s: got %+v, %v; want state %s", c.action, r, err, c.state)
		}
		if c.action == eventReleaseBlocked && r.Reason != c.reason {
			t.Fatalf("blocked reason = %q, want %q", r.Reason, c.reason)
		}
		if c.action != eventReleaseBlocked && (r.Candidate == nil || r.Candidate.Commit != "abc123") {
			t.Fatalf("%s: candidate missing: %+v", c.action, r)
		}
	}
}

func TestReleaseStatusPreparedThenBlockedAttention(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	repo, _ := obsoleteRepo(t)
	st := h.st
	if err := st.CreateProject(ctx, SystemActor, store.Project{Slug: "proj", RepoPath: repo, ReleaseBranch: "release", ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, SystemActor, "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	effort := ef.ID
	if err := h.eng.noteEffort(ctx, SystemActor, eventReleasePrepared, effort, ReleaseView{
		Branch:    "release",
		Candidate: &gitsvc.ReleaseCandidate{Commit: "abc123", Base: "base", Source: "src"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, SystemActor, eventReleaseBlocked, effort, ReleaseView{
		Branch: "release",
		Reason: "nope",
	}); err != nil {
		t.Fatal(err)
	}
	r, err := h.eng.ReleaseStatus(ctx, effort)
	if err != nil || r == nil || r.State != "blocked" || r.Reason != "nope" || r.Branch != "release" {
		t.Fatalf("release status = %+v, %v", r, err)
	}
	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Effort == effort && item.Kind == "release_blocked" && item.Message == "nope" {
			return
		}
	}
	t.Fatalf("release blocker missing from attention: %+v", items)
}

func TestReleaseBlockedOnDirtyTrackedPublishTarget(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "branch", releaseTestBranch)
	// The release branch is the one checked out, with a dirty tracked file.
	gitT(t, repo, "switch", "-q", releaseTestBranch)
	writeFile(t, filepath.Join(repo, "README"), "dirty tracked change\n")

	tick := make(chan time.Time, 4)
	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir, d.Tick = g, data, tick }
	h.start()
	f := seedPlanFix(t, h, repo)
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2", "gpu/m3")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true
	p.FeedbackCmds = []string{"test -r README"}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: acceptOK},
		runner.Step{Reply: acceptOK},
	)
	logReleaseFailure(t, f.st, f.eng, f.effort)
	f.startEngine()
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "release blocked on dirty tracked file", func() bool {
		r, _ := f.eng.ReleaseStatus(ctx, f.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "uncommitted changes")
	})
	items, err := f.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Effort == f.effort && it.Kind == "release_blocked" {
			found = true
			if !strings.Contains(it.Message, "uncommitted changes") {
				t.Fatalf("attention message = %q, want git text", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("release blocker missing from attention: %+v", items)
	}

	// Clean the dirty tracked file; the release finishes without a manual step.
	gitT(t, repo, "checkout", "--", "README")
	tick <- time.Now()
	f.waitStatus(model.EffortComplete)
}

// Scenario 1 (FR7): authors in family A, with task reviewers only in family B,
// picks the family-B reviewer as independent (no block).
// releaseOverridesFixture prepares a chainRun with an approved FRD, a release
// branch and a manual reconcile tick, and an integration branch already made.
func releaseOverridesFixture(t *testing.T, c *chainRun) {
	t.Helper()
	ctx := context.Background()
	c.eng.deps.Tick = make(chan time.Time)
	c.eng.deps.Verify = testReleaseExecutor{eng: c.eng}
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	gitT(t, c.repo, "branch", releaseTestBranch)
	if _, _, err := c.eng.ensureIntegration(ctx, p, c.effort); err != nil {
		t.Fatal(err)
	}
}

// haltFirstTask scripts two worker replies that change nothing so the first
// task becomes stuck after two attempts.
func haltFirstTask(t *testing.T, c *chainRun) {
	t.Helper()
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK})
	if got := c.runAttempts(2); got[1] != model.StatusStuck {
		t.Fatalf("setup: status = %s, want stuck", got[1])
	}
}

func overriddenReason(slug string, effort int64, keys string) string {
	return fmt.Sprintf("Release requires every task to pass verification and review, including overridden tasks: %s. Confirm release with overridden tasks (POST /api/projects/%s/efforts/%d/release/accept-overrides with a reason) to accept the missing work.", keys, slug, effort)
}

// AC1: an overridden task blocks the release, names the task and leaves the
// release branch unmoved until the operator accepts the overrides.
func TestReleaseBlockedOnOverriddenTaskUntilOperatorAccepts(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	releaseOverridesFixture(t, c)
	haltFirstTask(t, c)
	before := gitT(t, c.repo, "rev-parse", releaseTestBranch)

	if err := c.eng.Override(ctx, "owner", c.tasks[0].ID, "fixed by hand", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().Start(ctx, "owner", c.slug); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptOK})
	if err := c.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "release blocked on overridden task", func() bool {
		r, _ := c.eng.ReleaseStatus(ctx, c.effort)
		return r != nil && r.State == "blocked" && r.Reason == overriddenReason(c.slug, c.effort, "T1")
	})
	if got := gitT(t, c.repo, "rev-parse", releaseTestBranch); got != before {
		t.Fatalf("blocked release moved %s to %s", before, got)
	}

	if err := c.eng.AcceptReleaseOverrides(ctx, "owner", c.effort, "operator accepts the overridden task"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	c.waitComplete()
	r, err := c.eng.ReleaseStatus(ctx, c.effort)
	if err != nil || r == nil || r.State != "merged" {
		t.Fatalf("release after acceptance = %+v, %v", r, err)
	}
}

// AC2: a task overridden after the operator's acceptance is not in the
// accepted set, so the release blocks again and names it.
func TestReleaseBlocksAgainWhenAnotherTaskIsOverriddenAfterAcceptance(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:2])
	releaseOverridesFixture(t, c)
	haltFirstTask(t, c)
	before := gitT(t, c.repo, "rev-parse", releaseTestBranch)

	if err := c.eng.Override(ctx, "owner", c.tasks[0].ID, "fixed by hand", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().Start(ctx, "owner", c.slug); err != nil {
		t.Fatal(err)
	}
	// T2 runs once T1 is overridden: one worker edit, one passing review,
	// then the acceptance check and the release review.
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptOK})
	waitFor(t, "release blocked on overridden task T1", func() bool {
		r, _ := c.eng.ReleaseStatus(ctx, c.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "including overridden tasks: T1.")
	})

	if err := c.eng.AcceptReleaseOverrides(ctx, "owner", c.effort, "accept T1"); err != nil {
		t.Fatal(err)
	}
	// T2 passed normally; the operator marks it overridden after acceptance.
	if err := c.st.OverrideTask(ctx, "owner", c.tasks[1].ID, "second manual override"); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "release blocked again on T2", func() bool {
		r, _ := c.eng.ReleaseStatus(ctx, c.effort)
		return r != nil && r.State == "blocked" && r.Reason == overriddenReason(c.slug, c.effort, "T1,T2")
	})
	if got := gitT(t, c.repo, "rev-parse", releaseTestBranch); got != before {
		t.Fatalf("re-blocked release moved %s to %s", before, got)
	}
}

// AC3: AcceptReleaseOverrides refuses an empty reason, an effort with no
// overridden task, a complete effort and an abandoned effort.
func TestAcceptReleaseOverridesRefusals(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	var field *store.FieldError
	if err := c.eng.AcceptReleaseOverrides(ctx, "owner", c.effort, "   "); !errors.As(err, &field) || field.Field != "reason" {
		t.Fatalf("empty reason = %v, want a reason FieldError", err)
	}
	if err := c.eng.AcceptReleaseOverrides(ctx, "owner", c.effort, "a reason"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("no overridden task = %v, want ErrConflict", err)
	}

	complete := haltedRun(t, chainDefs()[:1])
	if err := complete.eng.Override(ctx, "owner", complete.tasks[0].ID, "fixed by hand", ""); err != nil {
		t.Fatal(err)
	}
	if ef, err := complete.st.GetEffort(ctx, complete.effort); err != nil || ef.Status != model.EffortComplete {
		t.Fatalf("setup: effort = %+v, %v", ef, err)
	}
	if err := complete.eng.AcceptReleaseOverrides(ctx, "owner", complete.effort, "late"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("complete effort = %v, want ErrConflict", err)
	}

	abandoned := haltedRun(t, chainDefs()[:1])
	if err := abandoned.eng.AbandonEffort(ctx, "owner", abandoned.effort); err != nil {
		t.Fatal(err)
	}
	if err := abandoned.eng.AcceptReleaseOverrides(ctx, "owner", abandoned.effort, "late"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("abandoned effort = %v, want ErrConflict", err)
	}
}

func TestReleaseDiffSummaryParsesFiles(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n-package x\n+package y\n-func old() {}\n+func NewExport() {}\n"
	files := parseReleaseDiff(diff)
	if len(files) != 1 || files[0].path != "a.go" || files[0].added != 2 || files[0].removed != 2 {
		t.Fatalf("parsed files = %+v", files)
	}
	if got := collectNewExports(files); len(got) != 1 || got[0] != "NewExport" {
		t.Fatalf("exports = %v", got)
	}
}

func TestPickReleaseReviewerIndependentReviewerFamily(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	if err := h.st.AddFamily(ctx, "t", "A"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.AddFamily(ctx, "t", "B"); err != nil {
		t.Fatal(err)
	}
	h.addBackend("gpu", 5, false, false, "mA", "mB")
	b, err := h.st.GetBackend(ctx, "gpu")
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Models {
		switch b.Models[i].Model {
		case "mA":
			b.Models[i].Family = "A"
		case "mB":
			b.Models[i].Family = "B"
		}
	}
	if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
		t.Fatal(err)
	}
	h.candidates("global", "", "reviewer", "gpu/mB")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	att, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt", "mA")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "mA"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, ws.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	rs, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "reviewer", Backend: "gpu", Model: "mB"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, rs.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}

	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	pick, availableLater, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil {
		t.Fatal(err)
	}
	if availableLater {
		t.Fatalf("availableLater = true, want false")
	}
	if pick != (Pick{Backend: "gpu", Model: "mB"}) {
		t.Fatalf("pick = %+v, want gpu/mB", pick)
	}
}

// Scenario 2 (FR7): only family A is available and same-family review is off,
// so the picker blocks (no pick) with no later availability.
func TestPickReleaseReviewerSameFamilyStillReviews(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	if err := h.st.AddFamily(ctx, "t", "A"); err != nil {
		t.Fatal(err)
	}
	h.addBackend("gpu", 5, false, false, "mA", "mB")
	b, err := h.st.GetBackend(ctx, "gpu")
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Models {
		b.Models[i].Family = "A"
	}
	if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
		t.Fatal(err)
	}
	h.candidates("global", "", "reviewer", "gpu/mB")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	att, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt", "mA")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "mA"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, ws.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}

	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.AllowSameFamilyReview = false
	if err := h.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	p, _ = h.st.GetProject(ctx, f.slug)

	pick, availableLater, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil {
		t.Fatal(err)
	}
	// UNIFIED-201: a pool made only of the authoring family still reviews the release (never block
	// for lack of an independent family), and the pick says so.
	if pick.Model == "" {
		t.Fatalf("pick = %+v, want a reviewer from the authoring family", pick)
	}
	if !strings.Contains(pick.Note, "authored 1 of 1 tasks") {
		t.Fatalf("pick note = %q, want it to say the family also authored 1 of 1 tasks", pick.Note)
	}
	if availableLater {
		t.Fatalf("availableLater = true, want false")
	}
}

func TestReleaseReviewerPrefersListOrderOverUnusedFamily(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, fam := range []string{"deepseek", "beam", "third-family", "kilo"} {
		if err := h.st.AddFamily(ctx, "t", fam); err != nil {
			t.Fatal(err)
		}
	}
	h.addBackend("ds", 5, false, false, "mds")
	h.addBackend("bm", 5, false, false, "mbm")
	h.addBackend("tf", 5, false, false, "mtf")
	h.addBackend("kl", 5, false, false, "mkl")
	for _, spec := range []struct {
		backend, model, family string
	}{
		{"ds", "mds", "deepseek"},
		{"bm", "mbm", "beam"},
		{"tf", "mtf", "third-family"},
		{"kl", "mkl", "kilo"},
	} {
		b, err := h.st.GetBackend(ctx, spec.backend)
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Models {
			if b.Models[i].Model == spec.model {
				b.Models[i].Family = spec.family
			}
		}
		if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	h.candidates("global", "", "reviewer", "bm/mbm", "tf/mtf", "kl/mkl")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	att, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt", "mds")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "ds", Model: "mds"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, ws.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	rs, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "reviewer", Backend: "bm", Model: "mbm"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, rs.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}

	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	pick, availableLater, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil {
		t.Fatal(err)
	}
	if availableLater {
		t.Fatalf("availableLater = true, want false")
	}
	if pick != (Pick{Backend: "bm", Model: "mbm"}) {
		t.Fatalf("pick = %+v, want bm/mbm", pick)
	}
}

func TestReleaseReviewerNeverPicksAuthorFamily(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, fam := range []string{"deepseek", "beam", "third-family", "kilo"} {
		if err := h.st.AddFamily(ctx, "t", fam); err != nil {
			t.Fatal(err)
		}
	}
	h.addBackend("ds", 5, false, false, "mds")
	h.addBackend("ds2", 5, false, false, "mds2")
	h.addBackend("bm", 5, false, false, "mbm")
	h.addBackend("tf", 5, false, false, "mtf")
	h.addBackend("kl", 5, false, false, "mkl")
	for _, spec := range []struct {
		backend, model, family string
	}{
		{"ds", "mds", "deepseek"},
		{"ds2", "mds2", "deepseek"},
		{"bm", "mbm", "beam"},
		{"tf", "mtf", "third-family"},
		{"kl", "mkl", "kilo"},
	} {
		b, err := h.st.GetBackend(ctx, spec.backend)
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Models {
			if b.Models[i].Model == spec.model {
				b.Models[i].Family = spec.family
			}
		}
		if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	h.candidates("global", "", "reviewer", "ds/mds", "ds2/mds2", "bm/mbm", "tf/mtf", "kl/mkl")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	att, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt", "mds")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "ds", Model: "mds"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, ws.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	rs, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "reviewer", Backend: "bm", Model: "mbm"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, rs.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}

	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.AllowSameFamilyReview = false
	if err := h.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	p, _ = h.st.GetProject(ctx, f.slug)

	pick, availableLater, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil {
		t.Fatal(err)
	}
	if pick != (Pick{Backend: "bm", Model: "mbm"}) {
		t.Fatalf("pick = %+v, want bm/mbm (deepseek not chosen)", pick)
	}
	if availableLater {
		t.Fatalf("availableLater = true, want false")
	}
}

func TestReleaseReviewRetriesPastTwoInfraFailures(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "switch", "-qc", releaseTestBranch)
	writeFile(t, filepath.Join(repo, "target.txt"), "target-only\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "advance target")
	gitT(t, repo, "switch", "-q", "main")

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2", "gpu/m3")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true
	p.FeedbackCmds = []string{"test -r README"}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: acceptOK},
		runner.Step{ErrClass: runner.ErrContext, Err: errors.New("context full")},
		runner.Step{ErrClass: runner.ErrRateLimit, Err: errors.New("rate limit")},
		runner.Step{Reply: acceptOK},
	)
	logReleaseFailure(t, f.st, f.eng, f.effort)
	f.startEngine()
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	f.waitStatus(model.EffortComplete)
	calls := f.fake.CallsFor("reviewer")
	if got := len(calls); got != 5 {
		t.Fatalf("reviewer calls = %d, want 5 (task review, acceptance, 3 release reviews)", got)
	}
	if calls[4].Request.Model != "m1" {
		t.Fatalf("third release review ran on %s, want m1", calls[4].Request.Model)
	}
	r, _ := f.eng.ReleaseStatus(ctx, f.effort)
	if r == nil || r.State == "blocked" {
		t.Fatalf("release blocked: %+v", r)
	}
}

func TestReleaseBlocksWhenNoReviewerLeftAfterInfraFailures(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "switch", "-qc", releaseTestBranch)
	writeFile(t, filepath.Join(repo, "target.txt"), "target-only\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "advance target")
	gitT(t, repo, "switch", "-q", "main")

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2", "gpu/m3")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true
	p.FeedbackCmds = []string{"test -r README"}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: acceptOK},
		runner.Step{ErrClass: runner.ErrContext, Err: errors.New("context full")},
		runner.Step{ErrClass: runner.ErrRateLimit, Err: errors.New("rate limit")},
		runner.Step{ErrClass: runner.ErrContext, Err: errors.New("context full")},
	)
	logReleaseFailure(t, f.st, f.eng, f.effort)
	f.startEngine()
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "release blocked", func() bool {
		r, _ := f.eng.ReleaseStatus(ctx, f.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "No eligible release reviewer left:")
	})
	r, _ := f.eng.ReleaseStatus(ctx, f.effort)
	if !strings.Contains(r.Reason, "gpu infra:context_full") || !strings.Contains(r.Reason, "gpu infra:rate_limit") {
		t.Fatalf("block reason = %q", r.Reason)
	}
}

func TestReleaseReviewVerdictFailureStillBlocks(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, []string{"test -r README"}, chainDefs()[:1])
	c.eng.deps.Verify = testReleaseExecutor{eng: c.eng}
	c.frd()
	if _, err := c.st.ApproveDoc(ctx, "owner", c.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true
	if err := c.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	gitT(t, c.repo, "branch", releaseTestBranch)
	for i := 0; i < 2; i++ {
		if err := c.eng.noteEffort(ctx, SystemActor, eventReleaseGaps, c.effort, map[string]any{"round": i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptGap})
	logReleaseFailure(t, c.st, c.eng, c.effort)
	c.run()
	waitFor(t, "release blocked on review gap", func() bool {
		r, _ := c.eng.ReleaseStatus(ctx, c.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "Release review did not pass")
	})
}

// UNIFIED-201: when every reviewer's family also wrote some of the work, the family that wrote the
// fewest tasks reviews, even when another family is first in the list.
func TestReleaseReviewerFallsBackToTheFamilyThatAuthoredFewestTasks(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, fam := range []string{"A", "B"} {
		if err := h.st.AddFamily(ctx, "t", fam); err != nil {
			t.Fatal(err)
		}
	}
	setFamily := func(backend, fam string, models ...string) {
		h.addBackend(backend, 5, false, false, models...)
		b, err := h.st.GetBackend(ctx, backend)
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Models {
			b.Models[i].Family = fam
		}
		if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	setFamily("ga", "A", "wa", "ra")
	setFamily("gb", "B", "wb", "rb")
	h.candidates("global", "", "reviewer", "ga/ra", "gb/rb") // family A is first in the list

	f := h.dispProject("proj", "any", indep(3))
	author := func(taskIdx int, backend, mdl string) {
		att, err := h.st.StartAttempt(ctx, f.tasks[taskIdx].ID, model.AttemptNormal, "wt", mdl)
		if err != nil {
			t.Fatal(err)
		}
		ws, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: backend, Model: mdl})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.FinishStage(ctx, ws.ID, OutcomePass, "", nil); err != nil {
			t.Fatal(err)
		}
		if err := h.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	author(0, "ga", "wa")
	author(1, "ga", "wa")
	author(2, "gb", "wb")

	p, _ := h.st.GetProject(ctx, f.slug)
	pick, _, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil {
		t.Fatal(err)
	}
	if pick.Backend != "gb" || pick.Model != "rb" {
		t.Fatalf("pick = %+v, want gb/rb: family B authored 1 of 3 tasks, family A 2 of 3", pick)
	}
	if !strings.Contains(pick.Note, "authored 1 of 3 tasks") {
		t.Fatalf("note = %q", pick.Note)
	}
}

// UNIFIED-201: task review and critique judge independence against THIS attempt's worker only. A family
// that was the worker on an earlier attempt is a fine reviewer, and a listed seat of it is chosen ahead of
// a model lower in the list (kilo).
func TestTaskReviewPicksAnEarlierWorkerFamilyAheadOfALaterListedModel(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, fam := range []string{"deepseek", "beam", "kilo"} {
		if err := h.st.AddFamily(ctx, "t", fam); err != nil {
			t.Fatal(err)
		}
	}
	setFamily := func(backend, fam string, models ...string) {
		h.addBackend(backend, 5, false, false, models...)
		b, err := h.st.GetBackend(ctx, backend)
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Models {
			b.Models[i].Family = fam
		}
		if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	setFamily("ds", "deepseek", "ds-worker", "ds-review")
	setFamily("bm", "beam", "bm-worker")
	setFamily("kl", "kilo", "kilo-review")
	h.candidates("global", "", "reviewer", "ds/ds-review", "kl/kilo-review")
	h.candidates("global", "", "critique", "ds/ds-review", "kl/kilo-review")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	// Attempt 1: the worker was DeepSeek and the attempt failed.
	a1, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt1", "ds-worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, a1.ID, model.OutcomeFailed, "review_repair", ""); err != nil {
		t.Fatal(err)
	}
	p, _ := h.st.GetProject(ctx, f.slug)
	// Attempt 2: the worker is Beam. A DeepSeek seat reviews it, not kilo.
	for _, role := range []string{"reviewer", "critique"} {
		pk, why, err := h.eng.pickBackend(ctx, role, tk, p, "bm", "bm-worker")
		if err != nil || why != "" {
			t.Fatalf("%s: pick failed: %q, %v", role, why, err)
		}
		if pk.Backend != "ds" || pk.Model != "ds-review" {
			t.Fatalf("%s: picked %+v, want ds/ds-review ahead of kilo", role, pk)
		}
	}
}

// UNIFIED-201, the owner's scenario: attempt 1 had Family A as worker and Family B as reviewer and failed;
// attempt 2's worker is Family C. Family A is a fine reviewer for attempt 2, and the earlier reviewer gets
// no preference (K3: no sticky reviewer), so the first-listed eligible reviewer is chosen, never kilo.
func TestReviewerAfterAFamilyAWorkerFamilyBReviewerAttemptCanBeFamilyA(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, fam := range []string{"A", "B", "C", "K"} {
		if err := h.st.AddFamily(ctx, "t", fam); err != nil {
			t.Fatal(err)
		}
	}
	setFamily := func(backend, fam string, models ...string) {
		h.addBackend(backend, 5, false, false, models...)
		b, err := h.st.GetBackend(ctx, backend)
		if err != nil {
			t.Fatal(err)
		}
		for i := range b.Models {
			b.Models[i].Family = fam
		}
		if err := h.eng.UpdateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	setFamily("fa", "A", "wa", "ra")
	setFamily("fb", "B", "rb")
	setFamily("fc", "C", "wc")
	setFamily("fk", "K", "rk")
	h.candidates("global", "", "reviewer", "fa/ra", "fb/rb", "fk/rk")
	h.candidates("global", "", "critique", "fa/ra", "fb/rb", "fk/rk")

	f := h.dispProject("proj", "any", indep(1))
	tk := f.tasks[0]
	a1, err := h.st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "wt1", "wa")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, a1.ID, model.OutcomeFailed, "review_repair", "rb"); err != nil { // reviewed by B
		t.Fatal(err)
	}
	p, _ := h.st.GetProject(ctx, f.slug)

	pick := func(role string) Pick {
		pk, why, err := h.eng.pickBackend(ctx, role, tk, p, "fc", "wc")
		if err != nil || why != "" {
			t.Fatalf("%s: %q, %v", role, why, err)
		}
		return pk
	}
	for _, role := range []string{"reviewer", "critique"} {
		if pk := pick(role); pk.Model != "ra" {
			t.Fatalf("%s: %+v, want ra (Family A is first listed and eligible; no preference for the earlier reviewer)", role, pk)
		}
	}
	// A cannot serve now: Family B reviews, not kilo.
	if err := h.st.RestModelUntil(ctx, "fa", "ra", "test", time.Now().Add(time.Hour), time.Now()); err != nil {
		t.Fatal(err)
	}
	if pk := pick("reviewer"); pk.Model != "rb" {
		t.Fatalf("reviewer with A resting: %+v, want rb, not kilo", pk)
	}
}
