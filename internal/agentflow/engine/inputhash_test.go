package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type reviewedStage struct {
	payload  StagePayload
	stage    model.Stage
	task     model.Task
	worktree string
}

// reviewedStage creates an attempt and a completed reviewer stage carrying the
// effective-input hash production stages receive. The inner slice is the
// "exact reviewed PASS" that an unrelated queue edit must not disturb.
func (c *chainRun) reviewedStage(t *testing.T, index int) reviewedStage {
	t.Helper()
	ctx := context.Background()
	task := c.tasks[index]
	q, err := c.st.GetQueue(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(c.eng.deps.Git.WorktreeRoot(), fmt.Sprintf("stage-hash-%d", fixtureSeq.Add(1)))
	gitT(t, c.repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt, "m1")
	if err != nil {
		t.Fatal(err)
	}
	ih, err := c.eng.stageInputHash(ctx, c.slug, model.Stage{Attempt: att.ID, Role: "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	sg, err := c.st.CreateStage(ctx, store.StageSpec{
		Attempt: att.ID, Role: "reviewer", Backend: "gpu", Model: "m2",
		QueueHash: q.Hash, InputHash: ih,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.StartStage(ctx, sg.ID, "review-job"); err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, sg.ID, OutcomePass, reviewPass, []byte(reviewPass)); err != nil {
		t.Fatal(err)
	}
	return reviewedStage{
		payload:  StagePayload{Project: c.slug, Effort: c.effort, Task: task.ID, Stage: sg.ID, Attempt: att.ID, QueueHash: q.Hash},
		stage:    sg,
		task:     task,
		worktree: wt,
	}
}

func (c *chainRun) editTaskAndResume(t *testing.T, index int, edit func(*model.TaskDef)) {
	t.Helper()
	def := c.tasks[index].TaskDef
	edit(&def)
	if _, err := c.eng.EditTaskAndResume(context.Background(), "t", c.effort, def); err != nil {
		t.Fatal(err)
	}
}

func TestQA2_UnrelatedTaskEditKeepsReviewedPass(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}},
	})
	ctx := context.Background()
	first := c.reviewedStage(t, 0)
	second := c.reviewedStage(t, 1)

	c.editTaskAndResume(t, 0, func(d *model.TaskDef) {
		d.Prompt += "\nClarification for the unrelated first task."
	})

	staleSecond, err := c.eng.stale(ctx, second.payload)
	if err != nil {
		t.Fatal(err)
	}
	if staleSecond {
		t.Fatal("an unrelated edit invalidated the reviewed T2 stage")
	}
	got, err := c.st.GetStage(ctx, second.stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.InputHash != second.stage.InputHash || got.Outcome != OutcomePass || got.RawOutput != reviewPass {
		t.Fatalf("reviewed PASS changed: %+v", got)
	}
	staleFirst, err := c.eng.stale(ctx, first.payload)
	if err != nil {
		t.Fatal(err)
	}
	if !staleFirst {
		t.Fatal("editing T1 did not invalidate T1's own stage")
	}
}

// Another task's end shortens the list of files other tasks own, which the review's prompt shows. That is
// no reason to throw a running review away.
func TestAnotherTasksEndKeepsARunningReview(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}, FilesTouched: []string{"first.go"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}, FilesTouched: []string{"second.go"}},
	})
	ctx := context.Background()
	first := c.reviewedStage(t, 0)
	second := c.reviewedStage(t, 1)
	if err := c.st.FinishAttempt(ctx, first.payload.Attempt, model.OutcomePassed, "", "m2"); err != nil {
		t.Fatal(err)
	}
	stale, err := c.eng.stale(ctx, second.payload)
	if err != nil {
		t.Fatal(err)
	}
	if stale {
		t.Fatal("the end of T1 threw the review of T2 away")
	}
}

func TestQA2_RelevantAndDependencyEditsStillInvalidate(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}, DependsOn: []string{"T1"}},
	})
	ctx := context.Background()
	dependent := c.reviewedStage(t, 1)

	c.editTaskAndResume(t, 0, func(d *model.TaskDef) {
		d.Prompt += "\nChanged dependency."
	})
	stale, err := c.eng.stale(ctx, dependent.payload)
	if err != nil {
		t.Fatal(err)
	}
	if !stale {
		t.Fatal("a dependency edit did not invalidate the dependent stage")
	}

	c2 := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}},
	})
	own := c2.reviewedStage(t, 1)
	c2.editTaskAndResume(t, 1, func(d *model.TaskDef) {
		d.Acceptance = append(d.Acceptance, "new criterion")
	})
	stale, err = c2.eng.stale(ctx, own.payload)
	if err != nil {
		t.Fatal(err)
	}
	if !stale {
		t.Fatal("a relevant task edit did not invalidate its stage")
	}
}

func TestQA2_ConcurrentEditsPreserveOnlyTheUnrelatedStage(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
		{Key: "T2", Phase: "P", Title: "second", Prompt: "do second", Acceptance: []string{"ok"}},
	})
	ctx := context.Background()
	second := c.reviewedStage(t, 1)

	// The unrelated edit and the stale check race. Whichever wins, T2's
	// effective inputs are unchanged, so its reviewed PASS must survive.
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		<-start
		def := c.tasks[0].TaskDef
		def.Prompt += "\nUnrelated note."
		_, err := c.eng.EditTaskAndResume(ctx, "t", c.effort, def)
		done <- err
	}()
	close(start)
	concurrent, err := c.eng.stale(ctx, second.payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if concurrent {
		t.Fatal("concurrent unrelated edit invalidated T2")
	}
	after, err := c.eng.stale(ctx, second.payload)
	if err != nil {
		t.Fatal(err)
	}
	if after {
		t.Fatal("T2 stayed stale after the concurrent unrelated edit")
	}

	// The relevant edit may win the race or lose it, but after it commits the
	// stage must be stale. This is the other outcome of the same check.
	def := c.tasks[1].TaskDef
	def.Prompt += "\nRelevant change."
	start = make(chan struct{})
	go func() {
		<-start
		_, err := c.eng.EditTaskAndResume(ctx, "t", c.effort, def)
		done <- err
	}()
	close(start)
	_, err = c.eng.stale(ctx, second.payload) // the racing observation
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after, err = c.eng.stale(ctx, second.payload)
	if err != nil {
		t.Fatal(err)
	}
	if !after {
		t.Fatal("a relevant edit did not invalidate T2 after it committed")
	}
}

func TestStageInputHashChangesWithTreePolicyAndCommit(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do first", Acceptance: []string{"ok"}},
	})
	ctx := context.Background()
	reviewed := c.reviewedStage(t, 0)
	hash := func() string {
		t.Helper()
		got, err := c.eng.stageInputHash(ctx, c.slug, reviewed.stage)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	base := hash()

	writeFile(t, filepath.Join(reviewed.worktree, "README"), "tree changed\n")
	afterTree := hash()
	if afterTree == base {
		t.Fatal("a worktree tree change did not change the input hash")
	}

	if err := c.st.UpdateSettings(ctx, "t", map[string]string{"rulings_file": "RULINGS.md"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(reviewed.worktree, "RULINGS.md"), "# Rulings\n\nPolicy one.\n")
	afterPolicy := hash()
	if afterPolicy == afterTree {
		t.Fatal("a policy change did not change the input hash")
	}

	writeFile(t, filepath.Join(reviewed.worktree, "RULINGS.md"), "# Rulings\n\nPolicy two.\n")
	gitT(t, reviewed.worktree, "add", "-A")
	gitT(t, reviewed.worktree, "commit", "-q", "-m", "policy two")
	afterCommit := hash()
	if afterCommit == afterPolicy {
		t.Fatal("a commit change did not change the input hash")
	}
}
