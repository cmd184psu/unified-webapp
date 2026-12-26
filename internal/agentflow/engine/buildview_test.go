package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func viewFiles(states ...string) []BuildFile {
	var out []BuildFile
	for i, s := range states {
		out = append(out, BuildFile{Task: string(rune('A' + i)), State: s})
	}
	return out
}

func TestPercentCountsWrittenAndCheckedFiles(t *testing.T) {
	cases := []struct {
		files []BuildFile
		want  int
	}{
		{nil, 0},
		{viewFiles(FileWaiting, FileWriting), 0},
		{viewFiles(FileDone, FileChecking, FileWaiting, FileWaiting), 38},
		{viewFiles(FileDone, FileDone), 100},
	}
	for _, c := range cases {
		if got := percentDone(c.files); got != c.want {
			t.Errorf("percentDone(%v) = %d, want %d", c.files, got, c.want)
		}
	}
}

func TestMinutesLeftFollowsTheLongestChain(t *testing.T) {
	files := viewFiles(FileDone, FileWriting, FileWaiting, FileWaiting, FileWaiting)
	files[2].after = []string{"B"}
	files[3].after = []string{"C"}
	// Four files of ten minutes on four seats, but three of them wait for each other.
	if got := minutesLeft(files, 10*time.Minute, 4, time.Now()); got != 30 {
		t.Errorf("with four seats: %d minutes, want 30", got)
	}
	// On one seat the four run one after another.
	if got := minutesLeft(files, 10*time.Minute, 1, time.Now()); got != 40 {
		t.Errorf("with one seat: %d minutes, want 40", got)
	}
	if got := minutesLeft(files, 0, 4, time.Now()); got != 0 {
		t.Errorf("without past runs: %d minutes, want 0 (not known)", got)
	}
	if got := minutesLeft(viewFiles(FileDone), 10*time.Minute, 1, time.Now()); got != 0 {
		t.Errorf("nothing left: %d minutes, want 0", got)
	}
}

// A file that takes much longer than usual shows that the usual time does not fit.
func TestMinutesLeftGrowsWithAFileThatTakesLonger(t *testing.T) {
	now := time.Now()
	files := viewFiles(FileDone, FileWriting)
	files[0].begun = now.Add(-5 * time.Hour).UnixMilli() // done: it no longer counts
	for ran, want := range map[time.Duration]int{5 * time.Minute: 10, 10 * time.Minute: 10, 90 * time.Minute: 90} {
		files[1].begun = now.Add(-ran).UnixMilli()
		if got := minutesLeft(files, 10*time.Minute, 1, now); got != want {
			t.Errorf("after %v: %d minutes, want %d", ran, got, want)
		}
	}
}

func TestMinutesLeftEndsOnTasksThatWaitForEachOther(t *testing.T) {
	files := viewFiles(FileWaiting, FileWaiting)
	files[0].after, files[1].after = []string{"B"}, []string{"A"}
	if got := minutesLeft(files, 10*time.Minute, 2, time.Now()); got <= 0 {
		t.Errorf("minutes = %d, want an estimate and no endless loop", got)
	}
}

func TestBuildViewShowsWhoWritesWhat(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{Key: "T1", Phase: "Pages", Title: "first", Prompt: "create a.txt", FilesTouched: []string{"a.txt"}, Acceptance: []string{"a.txt exists"}}})
	writing, carryOn := make(chan struct{}), make(chan struct{})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		close(writing)
		<-carryOn
		return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("work\n"), 0o644)
	}})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	<-writing
	v, err := c.eng.BuildView(context.Background(), c.slug, c.effort)
	close(carryOn)
	if err != nil {
		t.Fatal(err)
	}
	if v.Phase != PhaseBuilding || v.Percent != 0 || len(v.Files) != 1 {
		t.Fatalf("view while writing = %+v", v)
	}
	f := v.Files[0]
	if f.Name != "a.txt" || f.State != FileWriting || f.Backend != "gpu" || f.Stage == 0 || f.LastOutput == 0 {
		t.Errorf("file while writing = %+v", f)
	}
	waitFor(t, "the build to end", func() bool {
		v, err := c.eng.BuildView(context.Background(), c.slug, c.effort)
		return err == nil && v.Phase == PhaseDone && v.Percent == 100 && v.Files[0].State == FileDone && v.Finished > 0
	})
}

func TestBuildViewBeforeThereIsAPlan(t *testing.T) {
	f := newPlanFix(t, true)
	v, err := f.eng.BuildView(context.Background(), f.slug, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	if v.Phase != PhaseDocuments || len(v.Files) != 0 {
		t.Errorf("view = %+v, want the documents phase and no files", v)
	}
}

// While there are no files yet, the page names the one who works on the plan, so that it can be watched (U4).
func TestThePlanNamesWhoWorksOnIt(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{Key: "T1", Phase: "Pages", Title: "first", Prompt: "create a.txt", FilesTouched: []string{"a.txt"}, Acceptance: []string{"a.txt exists"}}})
	ctx := context.Background()
	st, err := c.st.CreateStage(ctx, store.StageSpec{Effort: c.effort, Role: rolePlanner, Backend: "gpu", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	v := BuildView{}
	st.State = model.StageRunning
	if err := c.eng.stageTimes(ctx, []model.Stage{{State: model.StageDone, Role: rolePlanReviewer}, st}, &v); err != nil {
		t.Fatal(err)
	}
	if v.Worker == nil || *v.Worker != (StepWorker{Stage: st.ID, Role: rolePlanner, Backend: "gpu", Model: "m"}) {
		t.Errorf("worker = %+v", v.Worker)
	}
	v = BuildView{}
	if err := c.eng.stageTimes(ctx, []model.Stage{{State: model.StageDone, Role: rolePlanner}}, &v); err != nil || v.Worker != nil {
		t.Errorf("between two stages = %+v, %v", v.Worker, err)
	}
}

// When every file is done the build is not: the finished program is checked, reviewed and merged first.
func TestAFinishedProgramIsStillBeingChecked(t *testing.T) {
	done := model.Stage{State: model.StageDone, Outcome: OutcomePass, Role: rolePlanner}
	cases := []struct {
		role, ref, want string
	}{
		{rolePlanReviewer, acceptanceRef, stepFinalCheck},
		{"verify", "", stepReleaseTests},
		{"reviewer", "", stepReleaseReview},
	}
	for _, c := range cases {
		v := BuildView{Phase: PhaseBuilding, Files: viewFiles(FileDone, FileDone), Percent: 100}
		running := model.Stage{State: model.StageRunning, Role: c.role, PromptRef: c.ref}
		if got := finishingStep(v, []model.Stage{done, running}); got != c.want {
			t.Errorf("step for %s = %q, want %q", c.role, got, c.want)
		}
	}
	v := BuildView{Phase: PhaseBuilding, Files: viewFiles(FileDone, FileWaiting)}
	if got := finishingStep(v, []model.Stage{done}); got != "" {
		t.Errorf("step while a file is open = %q, want none", got)
	}
	v.Files = viewFiles(FileDone)
	if got := finishingStep(v, []model.Stage{done}); got != stepNext {
		t.Errorf("step between two checks = %q", got)
	}
}
