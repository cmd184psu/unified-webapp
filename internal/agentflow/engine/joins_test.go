package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// duringWork starts a build of one task and calls check while its worker writes, with the task's own chain. other
// commits a file to the branch the task joins, as another task does when it is merged at that moment.
func duringWork(t *testing.T, check func(e *Engine, c *chain, other func(file string) string)) {
	t.Helper()
	r := newChainRun(t, nil, []model.TaskDef{{Key: "T1", Title: "one", Prompt: "create a.txt", FilesTouched: []string{"a.txt"}, Acceptance: []string{"a.txt exists"}}})
	ctx, done := context.Background(), make(chan struct{})
	r.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(runner.Request) error {
		defer close(done)
		c, err := r.eng.loadChain(ctx, StagePayload{Project: r.slug, Effort: r.effort, Attempt: r.attempts(0)[0].ID})
		if err != nil {
			t.Error(err)
			return nil
		}
		_, dir, err := r.eng.ensureIntegration(ctx, c.proj, r.effort)
		if err != nil {
			t.Error(err)
			return nil
		}
		check(r.eng, c, func(file string) string {
			writeFile(t, filepath.Join(dir, file), "work of another task\n")
			gitT(t, dir, "add", file)
			gitT(t, dir, "commit", "-qm", file)
			return strings.TrimSpace(gitT(t, dir, "rev-parse", "HEAD"))
		})
		return nil
	}})
	r.run()
	<-done
}

// ownChanges are the files AF takes for the task's own work: what differs from its recorded start.
func ownChanges(t *testing.T, e *Engine, c *chain) string {
	t.Helper()
	base, err := os.ReadFile(e.baseCommitFile(c.task.ID))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(gitT(t, c.att.Worktree, "diff", "--name-only", strings.TrimSpace(string(base)), "HEAD"))
}

// Another task is merged between the moment AF looks up the newest commit and the moment it brings it in.
func TestAMergeInBetweenIsNotTakenForOwnWork(t *testing.T) {
	duringWork(t, func(e *Engine, c *chain, other func(string) string) {
		first := other("b.txt")
		tip := e.newerTip(context.Background(), c, c.eff.ID)
		if tip != first {
			t.Errorf("newest commit = %q, want %q", tip, first)
		}
		other("c.txt")
		if res, err := e.mergeTipIntoTask(context.Background(), c, tip); err != nil || res != nil {
			t.Errorf("bringing it in: %+v, %v", res, err)
		}
		if got := ownChanges(t, e, c); got != "" {
			t.Errorf("taken for the task's own work: %s", got)
		}
	})
}

// A merge whose checks still run can be taken back. Until it is accepted, nobody builds on it.
func TestAMergeUnderCheckIsNotBuiltOn(t *testing.T) {
	duringWork(t, func(e *Engine, c *chain, other func(string) string) {
		ctx, branch := context.Background(), joinBranch(c.eff, c.task)
		before := other("b.txt")
		e.startJoin(c.proj.RepoPath, branch, before)
		merged := other("c.txt")
		if got, err := e.acceptedCommit(ctx, c.proj.RepoPath, branch); err != nil || got != before {
			t.Errorf("while it is checked: %q, %v, want the commit before it, %q", got, err, before)
		}
		e.endJoin(c.proj.RepoPath, branch)
		if got, err := e.acceptedCommit(ctx, c.proj.RepoPath, branch); err != nil || got != merged {
			t.Errorf("once it is accepted: %q, %v, want %q", got, err, merged)
		}
	})
}

// A clash is solved later. By then the branch can be further on than what was merged in.
func TestASolvedClashStartsFromWhatWasMerged(t *testing.T) {
	duringWork(t, func(e *Engine, c *chain, other func(string) string) {
		ctx := context.Background()
		other("b.txt")
		if _, err := e.deps.Git.PrepareConflictRepair(ctx, c.proj.RepoPath, c.att.Worktree, joinBranch(c.eff, c.task)); err != nil {
			t.Error(err)
			return
		}
		other("c.txt")
		admin, err := e.deps.Git.AdminGitDir(ctx, c.proj.RepoPath, c.att.Worktree)
		if err != nil {
			t.Error(err)
			return
		}
		if res, err := e.finishEarlierRefresh(ctx, c, admin); err != nil || res != nil {
			t.Errorf("finishing: %+v, %v", res, err)
		}
		if got := ownChanges(t, e, c); got != "" {
			t.Errorf("taken for the task's own work: %s", got)
		}
	})
}

// While a clash waits for the worker, the copy holds the others' finished work too. That is not the worker's change.
func TestAnOpenClashShowsOnlyTheTasksOwnChange(t *testing.T) {
	duringWork(t, func(e *Engine, c *chain, other func(string) string) {
		ctx := context.Background()
		other("b.txt")
		writeFile(t, filepath.Join(c.att.Worktree, "mine.txt"), "mine\n")
		if _, err := e.deps.Git.PrepareConflictRepair(ctx, c.proj.RepoPath, c.att.Worktree, joinBranch(c.eff, c.task)); err != nil {
			t.Error(err)
			return
		}
		diff, err := e.taskDiff(ctx, c.proj, c.att, 0)
		if err != nil || !strings.Contains(diff, "mine.txt") || strings.Contains(diff, "b.txt") {
			t.Errorf("the task's own change is mine.txt, shown is (%v):\n%s", err, diff)
		}
	})
}

// A clash that a model solves starts from accepted code too.
func TestAMergerNeverSeesAMergeUnderCheck(t *testing.T) {
	duringWork(t, func(e *Engine, c *chain, other func(string) string) {
		before := other("b.txt")
		e.startJoin(c.proj.RepoPath, joinBranch(c.eff, c.task), before)
		other("c.txt")
		if err := e.prepareMergerConflict(context.Background(), c.proj, c.att, c.eff.ID); err != nil {
			t.Error(err)
			return
		}
		_, accepted := os.Stat(filepath.Join(c.att.Worktree, "b.txt"))
		_, checking := os.Stat(filepath.Join(c.att.Worktree, "c.txt"))
		if accepted != nil || checking == nil {
			t.Error("want the accepted b.txt and not c.txt, which is still being checked")
		}
	})
}

// While the checks of a real merge run, the branch already holds the merge, but nobody may build on it yet.
func TestARealMergeIsAcceptedOnlyAfterItsChecks(t *testing.T) {
	r := newChainRun(t, []string{"sleep 2"}, chainDefs()[:1])
	r.script(1, reviewPass, nil)
	r.run()
	ctx, git := context.Background(), r.deps().Git
	proj, err := r.st.GetProject(ctx, r.slug)
	if err != nil {
		t.Fatal(err)
	}
	var branch, start string
	waitFor(t, "the build's own branch", func() bool {
		ef, err := r.st.GetEffort(ctx, r.effort)
		if err != nil || ef.IntegrationBranch == "" {
			return false
		}
		branch = ef.IntegrationBranch
		start, err = git.HeadOfBranch(ctx, proj.RepoPath, branch)
		return err == nil
	})
	waitFor(t, "the merge", func() bool {
		tip, err := git.HeadOfBranch(ctx, proj.RepoPath, branch)
		return err == nil && tip != start
	})
	if got, err := r.eng.acceptedCommit(ctx, proj.RepoPath, branch); err != nil || got != start {
		t.Errorf("during its checks others may build on %q, %v, want %q", got, err, start)
	}
	r.waitComplete()
	tip, _ := git.HeadOfBranch(ctx, proj.RepoPath, branch)
	if got, err := r.eng.acceptedCommit(ctx, proj.RepoPath, branch); err != nil || got != tip || tip == start {
		t.Errorf("after its checks others may build on %q, %v, want %q", got, err, tip)
	}
}
