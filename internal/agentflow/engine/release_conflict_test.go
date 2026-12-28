package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// conflictFix is one build that changes lines.txt while its worker is held.
func conflictFix(t *testing.T) (f *turnsFix, repo string, effort int64, work *turnsLatch) {
	t.Helper()
	f = newTurnsFix(t)
	p, err := f.st.GetProject(context.Background(), f.slug)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.RepoPath, "lines.txt"), turnsLines("top", "bottom"))
	gitT(t, p.RepoPath, "add", "-A")
	gitT(t, p.RepoPath, "commit", "-q", "-m", "lines")
	repo = f.releases(t)
	effort = f.addEffort(t, "Build", turnsFRD("R1", "lines.txt starts with a greeting"))
	work = f.scriptHeldBuild(effort, writeAt("lines.txt", turnsLines("from the build", "bottom")))
	f.scriptPlan(effort, turnsPlan("R1", "lines.txt"))
	return f, repo, effort, work
}

// landOnRelease puts a commit with another first line on the release branch, as other work would.
func landOnRelease(t *testing.T, repo, first string) (commit string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "other")
	gitT(t, repo, "worktree", "add", "-q", dir, releaseTestBranch)
	writeFile(t, filepath.Join(dir, "lines.txt"), turnsLines(first, "bottom"))
	gitT(t, dir, "commit", "-qam", "other work")
	commit = gitT(t, dir, "rev-parse", "HEAD")
	gitT(t, repo, "worktree", "remove", "--force", dir)
	return commit
}

// UNIFIED-239: AF brings the release branch into a finished build that conflicts with it, has a worker settle the
// clash, and releases it without anybody stepping in.
func TestAFinishedBuildThatConflictsIsBroughtUpToDate(t *testing.T) {
	f, repo, effort, work := conflictFix(t)
	seen := make(chan string, 1)
	both := turnsLines("from the other work\nfrom the build", "bottom")
	f.fake.Script("worker", turnsMatched(effort, runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		b, err := os.ReadFile(filepath.Join(r.Workdir, "lines.txt"))
		seen <- string(b)
		if err != nil {
			return err
		}
		return writeAt("lines.txt", both)(r)
	}}))
	f.fake.Script("reviewer", turnsMatched(effort, runner.Step{Reply: reviewPass}))
	f.scriptRelease(effort)
	f.turnsStart(t)
	f.planEffort(t, effort)
	work.wait(t, "the build to start")
	other := landOnRelease(t, repo, "from the other work")
	work.open()
	f.waitStatusOf(t, effort, model.EffortComplete)
	if got := <-seen; !strings.Contains(got, "<<<<<<<") || !strings.Contains(got, "from the build") || !strings.Contains(got, "from the other work") {
		t.Errorf("the worker saw %q, want both versions between conflict marks", got)
	}
	if got := gitT(t, repo, "show", releaseTestBranch+":lines.txt") + "\n"; got != both {
		t.Errorf("lines.txt on the release branch = %q, want both changes", got)
	}
	if got := gitT(t, repo, "merge-base", other, releaseTestBranch); got != other {
		t.Errorf("the other work %s is not part of the release branch", other)
	}
}

// After several rounds the owner is told which files conflict, and "Check again" lets AF go on.
func TestAConflictThatComesBackNamesTheFiles(t *testing.T) {
	ctx := context.Background()
	f, repo, effort, work := conflictFix(t)
	f.scriptRelease(effort)
	f.turnsStart(t)
	f.planEffort(t, effort)
	work.wait(t, "the build to start")
	landOnRelease(t, repo, "from the other work")
	for i := range conflictRounds {
		if err := f.eng.noteEffort(ctx, SystemActor, eventReleaseConflict, effort, releaseConflict{Task: fmt.Sprintf("M%d-1", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	work.open()
	waitFor(t, "the release to be held back with the file named", func() bool {
		r, _ := f.eng.ReleaseStatus(ctx, effort)
		return r != nil && r.State == "blocked" && strings.Contains(r.Reason, "lines.txt") && strings.Contains(r.Reason, "Check again")
	})
	if err := f.eng.CheckReleaseAgain(ctx, "owner", effort); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "another round", func() bool {
		tasks, err := f.st.ListTasks(ctx, effort)
		return err == nil && len(tasks) == 2 && tasks[1].Key == "M4-1"
	})
}
