package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// consolidation runs one effort end to end against a project whose release branch has a bare remote. Another clone pushes
// to the release branch before the run, so the release has to take it in.
func consolidation(t *testing.T, mutate func(*store.Project), adopt func(repo string) string, before func(repo, remote string)) (f *planFix, repo, remote, mainCommit string) {
	f, repo, remote, mainCommit = startConsolidation(t, mutate, adopt, before)
	f.waitStatus(model.EffortComplete)
	return f, repo, remote, mainCommit
}

// startConsolidation sets the consolidation fixture up and starts the engine without waiting for an effort status.
func startConsolidation(t *testing.T, mutate func(*store.Project), adopt func(repo string) string, before func(repo, remote string)) (f *planFix, repo, remote, mainCommit string) {
	t.Helper()
	ctx := context.Background()
	fastPoll(t)
	repo = t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	mainCommit = gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "branch", releaseTestBranch, "main")
	remote = filepath.Join(t.TempDir(), "origin.git")
	gitT(t, filepath.Dir(remote), "init", "-q", "--bare", "-b", "main", remote)
	gitT(t, repo, "remote", "add", "origin", remote)
	gitT(t, repo, "push", "-q", "origin", "main", releaseTestBranch)
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "clone", "-q", remote, other)
	gitT(t, other, "checkout", "-q", releaseTestBranch)
	writeFile(t, filepath.Join(other, "elsewhere.txt"), "pushed by the other node\n")
	gitT(t, other, "add", ".")
	gitT(t, other, "commit", "-qm", "other node")
	gitT(t, other, "push", "-q", "origin", releaseTestBranch)

	h := newHarness(t)
	// The release pass runs the cleaner, which removes the integration worktree.
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on"}); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f = seedPlanFix(t, h, repo)
	h.eng.netEvery = -1
	h.eng.deps.Verify = testReleaseExecutor{eng: h.eng}
	if _, err := f.st.ApproveDoc(ctx, "owner", f.effort, model.DocFRD, 1); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2")
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	p.PublishRemote = "origin"
	p.FeedbackCmds = []string{"test -r README"}
	if mutate != nil {
		mutate(&p)
	}
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("compiler", runner.Step{Reply: compileOne})
	f.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("from effort\n"), 0o644)
	}})
	f.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: acceptOK}, runner.Step{Reply: acceptOK})
	logReleaseFailure(t, f.st, f.eng, f.effort)
	if before != nil {
		before(repo, remote)
	}
	f.startEngine()
	if adopt != nil {
		branch := adopt(repo)
		if _, err := f.eng.AdoptBranch(ctx, "owner", f.effort, branch, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.eng.SetYOLO(ctx, "owner", f.effort, true, true); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.GeneratePlan(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	return f, repo, remote, mainCommit
}

func TestConsolidationSyncsPublishesAndRetiresTheEffortBranches(t *testing.T) {
	ctx := context.Background()
	f, repo, remote, mainCommit := consolidation(t, nil, nil, nil)

	tip := gitT(t, repo, "rev-parse", releaseTestBranch)
	if got := gitT(t, remote, "rev-parse", releaseTestBranch); got != tip {
		t.Fatalf("remote %s = %s, local = %s: the release was not published", releaseTestBranch, got, tip)
	}
	for _, file := range []string{"a.txt", "elsewhere.txt", "README"} {
		if gitT(t, repo, "cat-file", "-t", releaseTestBranch+":"+file) != "blob" {
			t.Fatalf("%s is missing from the published release branch: the effort or the other node's commit was lost", file)
		}
	}
	if got := gitT(t, remote, "rev-parse", "main"); got != mainCommit {
		t.Fatalf("main moved on the remote: %s", got)
	}
	// The cleaner removes the integration worktree and its branch on the engine's
	// sweep, so allow it a moment.
	branchesLeft := func() string {
		return gitT(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/agentflow", "refs/heads/agentflow-task", "refs/heads/af", "refs/heads/af-task")
	}
	waitFor(t, "effort branches retired", func() bool { return branchesLeft() == "" })
	receipt, err := f.eng.ReleaseStatus(ctx, f.effort)
	if err != nil || receipt == nil || receipt.State != "merged" || !receipt.Published {
		t.Fatalf("release receipt = %+v, %v", receipt, err)
	}
	if got := gitT(t, repo, "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Fatalf("operator checkout moved to %s", got)
	}
}

func TestConsolidationBlocksOnRefusedPublish(t *testing.T) {
	ctx := context.Background()
	f, _, _, _ := startConsolidation(t, nil, nil, func(_, remote string) {
		writeFile(t, filepath.Join(remote, "hooks", "pre-receive"), "#!/bin/sh\necho 'pre-receive policy: push refused'\nexit 1\n")
		if err := os.Chmod(filepath.Join(remote, "hooks", "pre-receive"), 0o755); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "release blocked on refused publish", func() bool {
		r, _ := f.eng.ReleaseStatus(ctx, f.effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "Could not publish "+releaseTestBranch+" to origin") && strings.Contains(r.Reason, "pre-receive policy: push refused")
	})
	r, err := f.eng.ReleaseStatus(ctx, f.effort)
	if err != nil || r == nil || r.State != "blocked" {
		t.Fatalf("release status = %+v, %v", r, err)
	}
	items, err := f.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Effort == f.effort && it.Kind == "release_blocked" {
			found = true
			if !strings.Contains(it.Message, "pre-receive policy: push refused") {
				t.Fatalf("attention message = %q, want the remote message", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("release blocker missing from attention: %+v", items)
	}
	if ef, err := f.st.GetEffort(ctx, f.effort); err != nil || ef.Status == model.EffortComplete {
		t.Fatalf("refused publish must not complete the effort: %+v, %v", ef, err)
	}
}

func TestConsolidationKeepsBranchesWhenAsked(t *testing.T) {
	_, repo, remote, _ := consolidation(t, func(p *store.Project) { p.KeepMergedBranches = true }, nil, nil)
	if got := gitT(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/af"); !strings.Contains(got, "af/effort-") {
		t.Fatalf("keep_merged_branches=true must leave the integration branch, got %q", got)
	}
	if gitT(t, remote, "rev-parse", releaseTestBranch) != gitT(t, repo, "rev-parse", releaseTestBranch) {
		t.Fatal("the release must still be published")
	}
}

func TestConsolidationWithoutARemoteStaysLocal(t *testing.T) {
	_, repo, remote, _ := consolidation(t, func(p *store.Project) { p.PublishRemote = "" }, nil, nil)
	if gitT(t, remote, "rev-parse", releaseTestBranch) == gitT(t, repo, "rev-parse", releaseTestBranch) {
		t.Fatal("no publish_remote: nothing may be pushed")
	}
	waitFor(t, "local retirement without a remote", func() bool {
		return gitT(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/agentflow", "refs/heads/agentflow-task", "refs/heads/af", "refs/heads/af-task") == ""
	})
}

// featureBranch is somebody's own branch with work on it, made before agentflow is asked to pick it up.
func featureBranch(repo string, t *testing.T) string {
	t.Helper()
	gitT(t, repo, "switch", "-qc", "feature/audio")
	writeFile(t, filepath.Join(repo, "music.txt"), "title theme\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "start the music")
	gitT(t, repo, "switch", "-q", "main")
	return "feature/audio"
}

func TestAdoptedFeatureBranchIsResumedMergedAndRetired(t *testing.T) {
	f, repo, remote, _ := consolidation(t, nil, func(repo string) string { return featureBranch(repo, t) }, nil)
	for _, file := range []string{"music.txt", "a.txt", "elsewhere.txt"} {
		if gitT(t, repo, "cat-file", "-t", releaseTestBranch+":"+file) != "blob" {
			t.Fatalf("%s did not reach the release branch: the adopted work or the effort's own was lost", file)
		}
	}
	waitFor(t, "the adopted branch and its markers retired once merged", func() bool {
		return gitT(t, repo, "for-each-ref", "--format=%(refname:short)", "refs/heads/feature/audio", "refs/agentflow") == ""
	})
	if gitT(t, remote, "rev-parse", releaseTestBranch) != gitT(t, repo, "rev-parse", releaseTestBranch) {
		t.Fatal("the release was not published")
	}
	ef, err := f.st.GetEffort(context.Background(), f.effort)
	if err != nil || ef.Status != model.EffortComplete {
		t.Fatalf("effort = %+v, %v", ef, err)
	}
}

func TestAbandoningGivesAnAdoptedBranchBackUntouched(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "branch", releaseTestBranch, "main")
	branch := featureBranch(repo, t)
	tip := gitT(t, repo, "rev-parse", branch)

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.AdoptBranch(ctx, "owner", f.effort, branch, ""); err == nil {
		t.Fatal("adopting needs a release branch to merge into")
	}
	p.ReleaseBranch = releaseTestBranch
	p.AllowSameFamilyReview = true // these fixtures run on one model family
	if err := f.st.UpdateProject(ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.AdoptBranch(ctx, "owner", f.effort, "main", ""); err == nil {
		t.Fatal("main must not be adoptable")
	}
	if _, err := f.eng.AdoptBranch(ctx, "owner", f.effort, releaseTestBranch, ""); err == nil {
		t.Fatal("the release branch must not be adoptable")
	}
	if _, err := f.eng.AdoptBranch(ctx, "owner", f.effort, branch, ""); err != nil {
		t.Fatal(err)
	}
	if !g.IsAdopted(ctx, repo, branch) {
		t.Fatal("the branch should be marked adopted")
	}
	if err := f.eng.AbandonEffort(ctx, "owner", f.effort); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, repo, "rev-parse", branch); got != tip {
		t.Fatalf("the abandoned effort changed or lost the adopted branch: %s", got)
	}
	if g.IsAdopted(ctx, repo, branch) {
		t.Fatal("agentflow should have let go of the branch")
	}
}

// effortBranchNames must discover task branches under both the new (af-task/)
// and the legacy (agentflow-task/) prefixes.
func TestEffortBranchNamesFindsNewAndOldTaskBranches(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	gitT(t, repo, "commit", "--allow-empty", "-q", "-m", "initial")

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()

	p := store.Project{Slug: "p", RepoPath: repo, ModelScope: "any"}
	if err := h.st.CreateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}

	gitT(t, repo, "branch", "af/"+effortName(ef.ID))
	gitT(t, repo, "branch", "agentflow/"+effortName(ef.ID))
	gitT(t, repo, "branch", "af-task/"+effortName(ef.ID)+"/T1")
	gitT(t, repo, "branch", "agentflow-task/"+effortName(ef.ID)+"/T2")

	got, err := h.eng.effortBranchNames(ctx, p, ef)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, b := range got {
		have[b] = true
	}
	for _, want := range []string{
		"af/" + effortName(ef.ID),
		"agentflow/" + effortName(ef.ID),
		"af-task/" + effortName(ef.ID) + "/T1",
		"agentflow-task/" + effortName(ef.ID) + "/T2",
	} {
		if !have[want] {
			t.Fatalf("effortBranchNames = %v, missing %s", got, want)
		}
	}
}
