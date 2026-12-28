package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// farSeat stands in for the node "box", whose seat "far" writes what a task asks for.
type farSeat struct {
	run   *chainRun
	fault error
	hold  chan struct{} // when set, the seat works until it is closed
	mu    sync.Mutex
	steps []AwayStep
}

func (f *farSeat) asked() []AwayStep {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steps)
}

func (f *farSeat) free(context.Context) map[string]string { return map[string]string{"far": "box"} }

func (f *farSeat) write(ctx context.Context, step AwayStep, heard func()) (AwayWork, error) {
	f.mu.Lock()
	f.steps = append(f.steps, step)
	f.mu.Unlock()
	heard()
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			return AwayWork{}, &runner.Error{Class: runner.ErrDetached, Msg: "left alone"}
		}
	}
	if f.fault != nil {
		return AwayWork{}, f.fault
	}
	if step.Role == "reviewer" {
		return AwayWork{Final: reviewPass}, nil
	}
	git, proj := f.run.eng.deps.Git, f.run.slug
	folder, err := git.ReadingCopy(ctx, f.run.repo, proj, "step-"+step.ID, step.Commit)
	if err != nil {
		return AwayWork{}, err
	}
	if err := os.WriteFile(filepath.Join(folder.Path, step.Task+".txt"), []byte("written on box\n"), 0o644); err != nil {
		return AwayWork{}, err
	}
	commit, err := git.CommitAside(ctx, f.run.repo, folder.Path)
	return AwayWork{Final: workerOK, Commit: commit}, err
}

// withFarSeat is a build whose only seats here are switched off, and one of another node.
func withFarSeat(t *testing.T) (*chainRun, *farSeat) {
	t.Helper()
	run := newSeatChain(t, newFakeSeats(), nil)
	ctx, far := t.Context(), &farSeat{run: run}
	if err := run.eng.AddBackend(ctx, "t", store.Backend{Name: "far", APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	if err := run.st.SeatLeaves(ctx, "far"); err != nil {
		t.Fatal(err)
	}
	if err := run.st.SeatIsAway(ctx, "far"); err != nil {
		t.Fatal(err)
	}
	if _, err := run.eng.RetireBackend(ctx, "t", "far", RetireOptions{}); err != nil {
		t.Fatal(err)
	}
	run.eng.deps.SeatsElsewhere, run.eng.deps.StepAway = far.free, far.write
	return run, far
}

// addLocalFiles gives the project a folder that is not in git.
func addLocalFiles(t *testing.T, run *chainRun) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(run.repo, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(run.repo, "assets", "licensed.dat"), "licensed\n")
	proj, err := run.st.GetProject(t.Context(), run.slug)
	if err != nil {
		t.Fatal(err)
	}
	proj.LocalFiles = []string{"assets"}
	if err := run.st.UpdateProject(t.Context(), "t", proj); err != nil {
		t.Fatal(err)
	}
}

// A task goes to the free seat of another node once the seats here are taken. Its work arrives in the task's folder,
// and the review and the merge happen here.
func TestATaskIsWrittenOnAnotherNode(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	if v, err := run.eng.newView(ctx); err != nil || v.free["far"] != 1 {
		t.Fatalf("the seat of the other node is not free: %v, %v", v.free, err)
	}
	if !run.eng.lent.take("fb", SeatJob{For: "box"}) {
		t.Fatal("the seat here is taken already")
	}
	run.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	run.run()
	waitUntil(t, "the task to be merged", func() bool {
		ef, err := run.st.GetEffort(ctx, run.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	if held := gitT(t, run.repo, "show", "af/"+effortName(run.effort)+":T1.txt"); held != "written on box" {
		t.Errorf("the merged file holds %q", held)
	}
	if len(far.steps) != 1 || far.steps[0].Task != "T1" || strings.Contains(far.steps[0].Prompt, run.eng.deps.Git.WorktreeRoot()) {
		t.Errorf("the other node was asked for %+v", far.steps)
	}
	if left := gitT(t, run.repo, "for-each-ref", "refs/agentflow/aside"); strings.Contains(left, far.steps[0].Commit) {
		t.Errorf("the commit that was sent is left behind: %s", left)
	}
}

// A free seat of another node also reviews. It is told that the checks ran where the project's files are, because a
// review that counts their absence as a fault would send good work back.
func TestATaskIsReviewedOnAnotherNode(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	addLocalFiles(t, run)
	run.candidates("global", "", "worker", "gpu/m2")
	run.candidates("global", "", "reviewer", "fb/freebuff")
	run.eng.lent.take("fb", SeatJob{For: "box"})
	run.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	run.run()
	waitUntil(t, "the task to be merged", func() bool {
		ef, err := run.st.GetEffort(ctx, run.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	steps := far.asked()
	if len(steps) != 1 || steps[0].Role != "reviewer" {
		t.Fatalf("the other node was asked for %+v", steps)
	}
	if !strings.Contains(steps[0].Prompt, missingFiles+"assets") || strings.Contains(steps[0].Prompt, "name in your report") {
		t.Errorf("the reviewer is not told how to judge without the files: %s", steps[0].Prompt)
	}
}

// Research reads folders that only this computer has, so it stays here.
func TestOnlyWorkThatNeedsAFolderOfThisComputerStaysHere(t *testing.T) {
	run, _ := withFarSeat(t)
	v, err := run.eng.newView(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	plain, reads := store.Project{Slug: run.slug}, store.Project{Slug: run.slug}
	reads.Research.Read = []string{"/data/originals"}
	code, names, note := run.tasks[0], run.tasks[0], run.tasks[0]
	names.Prompt += " Take the list from /data/originals/list.txt."
	note.Kind = model.KindResearch
	for _, tc := range []struct {
		name string
		proj store.Project
		task model.Task
		want bool
	}{
		{"plain", plain, code, true},
		{"the project has files outside git", store.Project{Slug: run.slug, LocalFiles: []string{"assets"}}, code, true},
		{"the project's research reads a folder", reads, code, true},
		{"the task names that folder", reads, names, false},
		{"research", reads, note, false},
	} {
		if got := namesBackend(v.writers(tc.proj, tc.task), "far"); got != tc.want {
			t.Errorf("%s: may be written on the other node: %v", tc.name, got)
		}
	}
}

// The seats of another node belong to the pool. They come after the seats here and before what the owner put behind
// the pool, which would otherwise do their work while they stand idle.
func TestSeatsOfAnotherNodeStandWhereThePoolStands(t *testing.T) {
	run, _ := withFarSeat(t)
	for _, tc := range []struct{ given, want string }{
		{"fb/freebuff gpu/m2", "fb far gpu"},
		{"gpu/m2 fb/freebuff", "gpu fb far"},
	} {
		run.candidates("global", "", "worker", strings.Fields(tc.given)...)
		v, err := run.eng.newView(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, c := range v.writers(store.Project{Slug: run.slug}, run.tasks[0]) {
			order = append(order, c.Backend)
		}
		if got := strings.Join(order, " "); got != tc.want {
			t.Errorf("%s: asked in the order %q, want %q", tc.given, got, tc.want)
		}
	}
}

func namesBackend(cands []store.Candidate, name string) bool {
	for _, c := range cands {
		if c.Backend == name {
			return true
		}
	}
	return false
}

// The project's files that are not in git never leave this computer. The seat of the other node is told that they are missing.
func TestLocalFilesStayHereWhenATaskIsLent(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	addLocalFiles(t, run)
	far.hold = make(chan struct{})
	run.eng.lent.take("fb", SeatJob{For: "box"})
	run.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	run.run()
	waitUntil(t, "the other node to be asked", func() bool { return len(far.asked()) == 1 })
	step := far.asked()[0]
	if sent := gitT(t, run.repo, "ls-tree", "-r", "--name-only", step.Commit); strings.Contains(sent, "assets") {
		t.Errorf("the files that stay here were sent: %s", sent)
	}
	if !strings.Contains(step.Prompt, missingFiles+"assets") {
		t.Errorf("the prompt does not say what is missing there: %s", step.Prompt)
	}
	close(far.hold)
	waitUntil(t, "the task to be merged", func() bool {
		ef, err := run.st.GetEffort(ctx, run.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
}

// AF here starts again while a seat of another node writes. The seat goes on, and the new AF asks for the same step.
func TestAStepOnAnotherNodeOutlivesARestart(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	far.hold = make(chan struct{})
	run.eng.lent.take("fb", SeatJob{For: "box"})
	run.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	run.run()
	waitUntil(t, "the other node to be asked", func() bool { return len(far.asked()) == 1 })

	run.restart()
	run.eng.deps.SeatsElsewhere, run.eng.deps.StepAway = far.free, far.write
	if err := run.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the other node to be asked again", func() bool { return len(far.asked()) == 2 })
	close(far.hold)
	waitUntil(t, "the task to be merged", func() bool {
		ef, err := run.st.GetEffort(ctx, run.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	if steps := far.asked(); len(steps) != 2 || steps[0].ID != steps[1].ID {
		t.Errorf("the other node was asked for %d steps, first %s, last %s", len(steps), steps[0].ID, steps[len(steps)-1].ID)
	}
	if n := len(run.attempts(0)); n != 1 {
		t.Errorf("the restart cost a try: %d", n)
	}
}

// While this computer stays busy, its own seats start nothing, but a seat of another node costs it nothing.
func TestABusyComputerStillGivesWorkToOtherNodes(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	run.eng.deps.LoadGate = func(context.Context) bool { return false }
	now := run.eng.deps.Clock()
	run.eng.gate.busySince, run.eng.gate.busySeen = now.Add(-busyBeforeAway), now
	v, err := run.eng.newView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v.shutHere()
	if v.free["fb"] != 0 || v.free["gpu"] != 0 || v.free["far"] != 1 {
		t.Errorf("free: %v", v.free)
	}
	run.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	run.run()
	waitUntil(t, "the other node to get the task", func() bool { return len(run.attempts(0)) == 1 })
	waitUntil(t, "the work to arrive", func() bool {
		stages, err := run.st.ListAttemptStages(ctx, run.attempts(0)[0].ID)
		return err == nil && len(stages) > 0 && stages[0].State == model.StageDone
	})
	if len(far.steps) != 1 {
		t.Errorf("the other node was asked for %+v", far.steps)
	}
}

// A computer that would refuse the work does not offer its seats either.
func TestABusyComputerLendsNoSeat(t *testing.T) {
	run := newSeatChain(t, newFakeSeats(), nil)
	seat := store.Seat{Callsign: "fb", Provider: "freebuff", Workdir: "/w", Backend: "fb", Profile: "fb", Session: "fb", DesiredState: "running"}
	if err := run.st.CreateSeat(t.Context(), "t", seat); err != nil {
		t.Fatal(err)
	}
	for _, room := range []bool{true, false} {
		run.eng.deps.LoadGate = func(context.Context) bool { return room }
		seats, err := run.eng.SeatsToLend(t.Context())
		if err != nil || (len(seats) > 0) != room {
			t.Errorf("with room %v, the seats on offer are %v, %v", room, seats, err)
		}
	}
}

// Another node that refuses or goes silent costs the task no try.
func TestAFaultOfTheOtherNodeCostsNoTry(t *testing.T) {
	run, far := withFarSeat(t)
	ctx := t.Context()
	folder := t.TempDir()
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
	req := runner.Request{Role: "worker", Backend: runner.Backend{Name: "far"}, Workdir: tree.Path, StageDir: folder, PromptPath: prompt, Job: runner.Job{Project: run.slug}}
	for want, fault := range map[string]error{
		OutcomeInfraSeatBusy:    &runner.Error{Class: runner.ErrSeatBusy, Msg: "it took work of its own"},
		OutcomeInfraUnreachable: &runner.Error{Class: runner.ErrUnreachable, Msg: "it went silent"},
	} {
		far.fault = fault
		if _, err := run.eng.runBackend(ctx, req); classifyRun(ctx, "worker", err) != want {
			t.Errorf("%v counts as %q, want %q", fault, classifyRun(ctx, "worker", err), want)
		}
	}
}

// A seat here writes for another node in a folder of its own, takes nothing else meanwhile, and leaves only the commit.
func TestASeatHereWritesForAnotherNode(t *testing.T) {
	seats := newFakeSeats()
	run := newSeatChain(t, seats, nil)
	ctx, e := t.Context(), run.eng
	head, err := e.deps.Git.Head(ctx, run.repo)
	if err != nil {
		t.Fatal(err)
	}
	step := AwayStep{ID: "7-abc", Project: run.slug, Commit: head.Commit, Seat: "fb", Model: "freebuff", Role: "worker", Prompt: "Work in " + folderMark + ".", Effort: 7, Task: "T9", Name: "x.go", For: "mac"}
	type answer struct {
		work AwayWork
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		work, err := e.WorkForAnother(ctx, step)
		done <- answer{work, err}
	}()
	waitUntil(t, "the seat to get the step", func() bool { return seats.callCount() == 1 })
	call := seats.lastCall()
	if text, err := os.ReadFile(call.PromptPath); err != nil || string(text) != "Work in "+call.Workdir+"." {
		t.Errorf("the prompt is %q, %v", text, err)
	}
	if _, err := e.WorkForAnother(ctx, step); !errors.Is(err, errSeatNotFree) {
		t.Errorf("the seat was lent twice: %v", err)
	}
	jobs, err := e.SeatJobs(ctx)
	if job := jobs["fb"]; err != nil || job.For != "mac" || job.Name != "x.go" {
		t.Errorf("the pages see %+v, %v", jobs, err)
	}
	writeFile(t, filepath.Join(call.Workdir, "x.go"), "package x\n")
	seats.ch(call.Job.Stage) <- "done in " + call.Workdir
	got := <-done
	if got.err != nil || got.work.Final != "done in "+folderMark {
		t.Fatalf("%+v", got)
	}
	if held := gitT(t, run.repo, "show", got.work.Commit+":x.go"); held != "package x" {
		t.Errorf("the commit holds %q", held)
	}
	if _, err := os.Stat(call.Workdir); err == nil {
		t.Error("the folder is left behind")
	}
	if jobs, _ := e.SeatJobs(ctx); len(jobs) != 0 {
		t.Errorf("the seat still counts as lent: %+v", jobs)
	}
	if err := e.DropWork(ctx, run.slug, got.work.Commit); err != nil || gitT(t, run.repo, "for-each-ref", "refs/agentflow/aside") != "" {
		t.Errorf("the commit is left behind: %v", err)
	}
}

// A seat here reviews for another node. What it leaves in the folder is thrown away: a review changes no files.
func TestASeatHereReviewsForAnotherNode(t *testing.T) {
	seats := newFakeSeats()
	run := newSeatChain(t, seats, nil)
	ctx := t.Context()
	head, err := run.eng.deps.Git.Head(ctx, run.repo)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan AwayWork, 1)
	go lendForReview(t, run.eng, AwayStep{ID: "7-abc", Project: run.slug, Commit: head.Commit, Seat: "fb", Model: "freebuff", Role: "reviewer", Prompt: "Judge.", Task: "T9", For: "mac"}, done)
	waitUntil(t, "the seat to get the step", func() bool { return seats.callCount() == 1 })
	call := seats.lastCall()
	if call.CommandLimit <= 0 || call.CommandHint == "" {
		t.Errorf("the reviewer's commands have no limit: %v, %q", call.CommandLimit, call.CommandHint)
	}
	writeFile(t, filepath.Join(call.Workdir, "notes.txt"), "mine\n")
	seats.ch(call.Job.Stage) <- reviewPass
	if work := <-done; work.Final != reviewPass || work.Commit != "" {
		t.Errorf("%+v", work)
	}
}

func lendForReview(t *testing.T, e *Engine, step AwayStep, done chan<- AwayWork) {
	work, err := e.WorkForAnother(t.Context(), step)
	if err != nil {
		t.Errorf("the review: %v", err)
	}
	done <- work
}
