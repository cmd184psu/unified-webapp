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

const interruptedHeading = "## Interrupted worker in this attempt"

func leavesNotes(r runner.Request) error {
	if err := os.WriteFile(filepath.Join(r.Workdir, "half.txt"), []byte("half\n"), 0o644); err != nil {
		return err
	}
	return runner.KeepCutOffNotes(r.StageDir, "The parser keeps the quotes.\nNext: the test in "+r.Workdir)
}

// The next worker hears of the one before it only when that one had begun, and gets its notes.
func TestTheNextWorkerGoesOnWhereAUsedUpOneStopped(t *testing.T) {
	for name, began := range map[string]bool{"begun": true, "refused": false} {
		t.Run(name, func(t *testing.T) {
			c := newChainRun(t, nil, chainDefs()[:1])
			c.addBackend("gpu2", 1, false, false, "m3", "m4")
			c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
			c.candidates("global", "", "reviewer", "gpu2/m4")
			first := runner.Step{ErrClass: runner.ErrUsageTapped}
			if began {
				first.EditBeforeBlock = leavesNotes
			}
			c.fake.Script("worker", first, runner.Step{Reply: workerOK, Edit: writeWork})
			c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
			c.run()
			waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
			calls := c.fake.CallsFor("worker")
			if len(calls) != 2 {
				t.Fatalf("%d calls of a worker", len(calls))
			}
			told := strings.Contains(calls[1].Prompt, interruptedHeading) && strings.Contains(calls[1].Prompt, "\n> The parser keeps the quotes.\n> Next: the test in ")
			if told != began || strings.Contains(calls[1].Prompt, interruptedHeading) != began {
				t.Errorf("told of the work before it: %v, want %v", told, began)
			}
		})
	}
}

// cutOffSeat is a seat of another node that is cut off after it wrote a file.
type cutOffSeat struct{ far *farSeat }

func (c cutOffSeat) write(ctx context.Context, step AwayStep, heard func()) (AwayWork, error) {
	work, err := c.far.write(ctx, step, heard)
	if err != nil {
		return work, err
	}
	return AwayWork{Commit: work.Commit, Notes: "see " + folderMark + "/x.go"}, &runner.Error{Class: runner.ErrSeatBusy, Msg: "used up"}
}

func TestTheFilesOfASeatElsewhereComeBackWhenItIsCutOff(t *testing.T) {
	run, far := withFarSeat(t)
	ctx, folder := t.Context(), t.TempDir()
	prompt := filepath.Join(folder, "prompt.md")
	writeFile(t, prompt, "write it\n")
	head, err := run.eng.deps.Git.Head(ctx, run.repo)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := run.eng.deps.Git.AddTaskWorktree(ctx, run.repo, run.slug, "e1", "T1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	run.eng.deps.StepAway = cutOffSeat{far}.write
	req := runner.Request{Role: "worker", Backend: runner.Backend{Name: "far"}, Workdir: tree.Path, StageDir: folder, PromptPath: prompt, Job: runner.Job{Project: run.slug}}
	if _, err := run.eng.runBackend(ctx, req); classifyRun(ctx, "worker", err) != OutcomeInfraSeatBusy {
		t.Errorf("the step ended with %v", err)
	}
	files, err := filepath.Glob(filepath.Join(tree.Path, "*.txt"))
	if err != nil || len(files) != 1 {
		t.Errorf("the folder holds %v, %v", files, err)
	}
	if notes := runner.CutOffNotes(folder); notes != "see "+tree.Path+"/x.go" {
		t.Errorf("notes = %q", notes)
	}
	if left := gitT(t, run.repo, "for-each-ref", "refs/agentflow/aside"); left != "" {
		t.Errorf("left behind: %s", left)
	}
}

func TestACutOffSeatHereGivesItsFilesToTheOtherNode(t *testing.T) {
	run, _ := withFarSeat(t)
	ctx := t.Context()
	proj, err := run.st.GetProject(ctx, run.slug)
	if err != nil {
		t.Fatal(err)
	}
	head, err := run.eng.deps.Git.Head(ctx, run.repo)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := run.eng.deps.Git.ReadingCopy(ctx, run.repo, run.slug, "step-1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	req := runner.Request{Role: "worker", Workdir: tree.Path, StageDir: t.TempDir()}
	if work := run.eng.cutOffWork(ctx, proj, req); work != (AwayWork{}) {
		t.Errorf("a seat that never began sends %+v", work)
	}
	if err := leavesNotes(req); err != nil {
		t.Fatal(err)
	}
	work := run.eng.cutOffWork(ctx, proj, req)
	if !strings.HasSuffix(work.Notes, "Next: the test in "+folderMark) || gitT(t, run.repo, "show", work.Commit+":half.txt") != "half" {
		t.Errorf("it sends %+v", work)
	}
	req.Role = "reviewer"
	if work := run.eng.cutOffWork(ctx, proj, req); work != (AwayWork{}) {
		t.Errorf("a review sends files: %+v", work)
	}
}
