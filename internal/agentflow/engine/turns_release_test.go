package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// releases gives the project a release branch, so that a finished build is checked and merged into it.
func (f *turnsFix) releases(t *testing.T) (repo string) {
	t.Helper()
	ctx := context.Background()
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, p.RepoPath, "branch", releaseTestBranch, "main")
	p.BaseBranch, p.ReleaseBranch = releaseTestBranch, releaseTestBranch
	p.AllowSameFamilyReview = true
	p.FeedbackCmds = []string{"test -r README"}
	if err := f.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	f.eng.netEvery = -1
	f.eng.deps.Verify = testReleaseExecutor{eng: f.eng}
	return p.RepoPath
}

// scriptRelease approves the requirements of an effort and answers the review of the release of an effort, after the reviews of its tasks.
func (f *turnsFix) scriptRelease(efforts ...int64) {
	for _, id := range efforts {
		if _, err := f.st.ApproveDoc(context.Background(), "owner", id, model.DocFRD, 1); err != nil {
			f.t.Fatal(err)
		}
		f.fake.Script("reviewer", turnsMatched(id, runner.Step{Reply: acceptOK}), turnsMatched(id, runner.Step{Reply: acceptOK}))
	}
}

func turnsLines(first, last string) string {
	return first + "\n" + strings.Repeat("line\n", 20) + last + "\n"
}

// 2.5: two builds that ran side by side are both merged, one on top of the other.
func TestEachBuildMergesOneAtATime(t *testing.T) {
	f := newTurnsFix(t)
	repo := f.releases(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "a.txt holds a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
	workFirst := f.scriptHeldBuild(first, writeAt("a.txt", "from first\n"))
	workSecond := f.scriptHeldBuild(second, writeAt("b.txt", "from second\n"))
	f.scriptRelease(first, second)
	f.scriptPlan(first, turnsPlan("R1", "a.txt"))
	f.scriptPlan(second, turnsPlan("R1", "b.txt"))
	f.turnsStart(t)
	f.planEffort(t, first)
	f.planEffort(t, second)
	workFirst.wait(t, "the first build to start")
	workSecond.wait(t, "the second build to start beside the first")
	workSecond.open()
	f.waitStatusOf(t, second, model.EffortComplete)
	if got := f.eng.Runs().State(f.slug); got != model.RunRunning {
		t.Errorf("the project is %s after its second build finished, want the first still running", got)
	}
	workFirst.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	for file, want := range map[string]string{"a.txt": "from first", "b.txt": "from second"} {
		if got := gitT(t, repo, "show", releaseTestBranch+":"+file); got != want {
			t.Errorf("%s on the release branch = %q, want %q", file, got, want)
		}
	}
}

// 2.8: a build that changed a file outside its plan, which a build in front also touches, is merged after that one.
func TestMergeChecksChangedFilesOutsidePlan(t *testing.T) {
	ctx := context.Background()
	f := newTurnsFix(t)
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.RepoPath, "lines.txt"), turnsLines("top", "bottom"))
	gitT(t, p.RepoPath, "add", "-A")
	gitT(t, p.RepoPath, "commit", "-q", "-m", "lines")
	repo := f.releases(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "lines.txt starts with a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
	workFirst := f.scriptHeldBuild(first, writeAt("lines.txt", turnsLines("hello", "bottom")))
	editSecond := func(r runner.Request) error {
		if err := writeAt("b.txt", "from second\n")(r); err != nil {
			return err
		}
		return writeAt("lines.txt", turnsLines("top", "goodbye"))(r)
	}
	workSecond := f.scriptHeldBuild(second, editSecond)
	// A task that is given a file starts again.
	f.fake.Script("worker", turnsMatched(second, runner.Step{Reply: workerOK, Edit: editSecond}))
	f.scriptRelease(first, second)
	f.scriptPlan(first, turnsPlan("R1", "lines.txt"))
	f.scriptPlan(second, turnsPlan("R1", "b.txt"))
	f.turnsStart(t)
	f.planEffort(t, first)
	f.planEffort(t, second)
	workFirst.wait(t, "the first build to start")
	workSecond.wait(t, "the second build to start beside the first")
	tasks, err := f.st.ListTasks(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	// While it is built, a task can be given a file that no plan named.
	if err := f.st.AllowTaskFiles(ctx, "t", tasks[0].ID, []string{"lines.txt"}); err != nil {
		t.Fatal(err)
	}
	workSecond.open()
	waitFor(t, "the second build to wait with its merge and name the file", func() bool {
		return strings.Contains(f.eng.planWaitingFor(second, nil), "lines.txt") && f.eng.waitsToMerge(second)
	})
	if ef, err := f.st.GetEffort(ctx, second); err != nil || ef.Status == model.EffortComplete {
		t.Fatalf("second build = %+v, %v; want it held back", ef, err)
	}
	workFirst.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	f.waitStatusOf(t, second, model.EffortComplete)
	if got, want := gitT(t, repo, "show", releaseTestBranch+":lines.txt")+"\n", turnsLines("hello", "goodbye"); got != want {
		t.Errorf("lines.txt on the release branch = %q, want both changes", got)
	}
	if f.eng.waitsToMerge(second) {
		t.Error("the merged build still says that it waits")
	}
}
