package store

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A planner's short side job (wording an answer) says nothing about how long a plan takes, and a plan
// nothing about a side job.
func TestTypicalStageKeepsSideJobsApart(t *testing.T) {
	s, e, _ := queueFixture(t)
	runs := []struct {
		ref     string
		minutes int64
	}{{"", 8}, {"", 9}, {"", 10}, {"reword:1", 1}, {"reword:2", 1}, {"reword:3", 1}, {"reword:4", 1}}
	for _, r := range runs {
		st, err := s.CreateStage(ctx, StageSpec{Effort: e.ID, Role: "planner", Backend: "b", Model: "m", PromptRef: r.ref})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE stages SET state = 'done', outcome = 'pass', started = 1000, finished = ? WHERE id = ?`, 1000+r.minutes*60_000, st.ID); err != nil {
			t.Fatal(err)
		}
	}
	for ref, want := range map[string]time.Duration{"": 9 * time.Minute, "reword:9": time.Minute} {
		if got, err := s.TypicalStage(ctx, "planner", ref); err != nil || got != want {
			t.Errorf("TypicalStage(planner, %q) = %v, %v, want %v", ref, got, err, want)
		}
	}
}

// How long a file takes runs from its first attempt to the end of the one that passed. A file that never
// passed says nothing.
func TestTypicalTaskCountsFromTheFirstAttemptToThePass(t *testing.T) {
	s, e, _ := queueFixture(t)
	tasks, err := s.ListTasks(ctx, e.ID)
	if err != nil || len(tasks) < 2 {
		t.Fatalf("tasks = %v, %v", tasks, err)
	}
	const minute = int64(60_000)
	runs := []struct {
		task              int64
		outcome           string
		started, finished int64
	}{
		{tasks[0].ID, model.OutcomeFailed, minute, 3 * minute},
		{tasks[0].ID, model.OutcomePassed, 4 * minute, 8 * minute},
		{tasks[1].ID, model.OutcomeFailed, minute, 60 * minute},
	}
	for i, r := range runs {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO attempts (task, n, kind, outcome, started, finished) VALUES (?, ?, 'normal', ?, ?, ?)`,
			r.task, i+1, r.outcome, r.started, r.finished); err != nil {
			t.Fatal(err)
		}
	}
	for _, effort := range []int64{e.ID, 0} {
		if got, err := s.TypicalTask(ctx, effort); err != nil || got != 7*time.Minute {
			t.Errorf("TypicalTask(%d) = %v, %v, want 7m", effort, got, err)
		}
	}
}
