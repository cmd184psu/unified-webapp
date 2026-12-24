package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// planFolderFix is a project whose finished work is in dev while the owner has main checked out.
func planFolderFix(t *testing.T) (*planFix, string) {
	t.Helper()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README.md"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "start")
	gitT(t, repo, "checkout", "-q", "-b", "dev")
	writeFile(t, filepath.Join(repo, "laps.go"), "package main\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "finished work")
	gitT(t, repo, "checkout", "-q", "main")
	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	f := seedPlanFix(t, h, repo)
	p, err := f.st.GetProject(context.Background(), f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.BaseBranch, p.ReleaseBranch = "dev", "dev"
	if err := f.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	f.standardPool()
	return f, repo
}

func holds(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func TestPlanningReadsTheCodeTheBuildStartsFrom(t *testing.T) {
	f, repo := planFolderFix(t)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply})
	f.plan()
	f.openQuestions(1)
	for _, role := range []string{rolePlanner, rolePlanReviewer} {
		calls := f.fake.CallsFor(role)
		if len(calls) != 1 || calls[0].Request.Workdir == repo || !holds(calls[0].Request.Workdir, "laps.go") {
			t.Errorf("%s worked in %+v; want a copy with the finished work of dev", role, calls)
		}
	}
}

// The next stage must find the code of the new base, and nothing a model left behind.
func TestThePlanningCopyFollowsTheBase(t *testing.T) {
	ctx := context.Background()
	f, repo := planFolderFix(t)
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.SetFreshBase(ctx, f.effort); err != nil {
		t.Fatal(err)
	}
	dir, err := f.eng.planFolder(ctx, p, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "stray.txt"), "left by a model\n")
	writeFile(t, filepath.Join(dir, "laps.go"), "changed by a model\n")
	gitT(t, repo, "checkout", "-q", "dev")
	writeFile(t, filepath.Join(repo, "best.go"), "package main\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "more finished work")
	if _, err := f.eng.SetFreshBase(ctx, f.effort); err != nil {
		t.Fatal(err)
	}
	again, err := f.eng.planFolder(ctx, p, f.effort)
	if err != nil || again != dir {
		t.Fatalf("folder = %q, %v; want the same one", again, err)
	}
	text, err := os.ReadFile(filepath.Join(dir, "laps.go"))
	if err != nil || string(text) != "package main\n" || !holds(dir, "best.go") || holds(dir, "stray.txt") {
		t.Errorf("laps.go = %q, %v; want exactly the files of the new base", text, err)
	}
	f.eng.dropPlanFolder(ctx, p, f.effort)
	if holds(dir, "laps.go") {
		t.Error("the copy is still there after it was dropped")
	}
	f.eng.dropPlanFolder(ctx, p, f.effort) // a second time does nothing
}

func TestThePlanningCopyGoesWhenTheBuildStarts(t *testing.T) {
	f, _ := planFolderFix(t)
	f.fake.Script(rolePlanner, runner.Step{Reply: planReply})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the build to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	dir := f.fake.CallsFor(rolePlanner)[0].Request.Workdir
	waitFor(t, "the copy to go", func() bool { return !holds(dir, "laps.go") })
}
