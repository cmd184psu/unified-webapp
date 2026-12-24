package store

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestRollup_TotalsSurviveDeletedEffort(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "proj")
	e := newEffort(t, s, "proj")
	if _, err := s.SaveQueue(ctx, "tester", e.ID, []model.TaskDef{qdef("A")}); err != nil {
		t.Fatal(err)
	}
	var taskID int64
	if err := s.db.QueryRow(`SELECT t.id FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?`, e.ID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO attempts (task, n, kind, started) VALUES (?, 1, 'normal', 1)`, taskID); err != nil {
		t.Fatal(err)
	}
	var attemptID int64
	if err := s.db.QueryRow(`SELECT id FROM attempts WHERE task = ?`, taskID).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO stages (attempt, role, state, tokens, started, finished) VALUES (?, 'worker', 'done', 42, 1000, 2000)`, attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE efforts SET status = 'complete' WHERE id = ?`, e.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	// effort row gone
	if _, err := s.GetEffort(ctx, e.ID); err == nil {
		t.Fatal("effort still present after clean")
	}
	// one row per month and project
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("rollup rows = %d, want 1", n)
	}
	efforts, tasks, attempts, tokens, _, seconds, err := s.RollupTotals(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	if efforts != 1 {
		t.Fatalf("rollup efforts = %d, want 1", efforts)
	}
	if tasks != 1 {
		t.Fatalf("rollup tasks = %d, want 1", tasks)
	}
	if attempts != 1 {
		t.Fatalf("rollup attempts = %d, want 1", attempts)
	}
	if tokens != 42 {
		t.Fatalf("rollup tokens = %d, want 42", tokens)
	}
	if seconds != 1 {
		t.Fatalf("rollup seconds = %d, want 1", seconds)
	}
	// read path returns the same row
	rows, err := s.ReadRollup(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("read rollup rows = %d, want 1", len(rows))
	}
}

func TestRollup_SecondDeleteChangesNothing(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "proj2")
	e := newEffort(t, s, "proj2")
	if _, err := s.SaveQueue(ctx, "tester", e.ID, []model.TaskDef{qdef("A")}); err != nil {
		t.Fatal(err)
	}
	var taskID int64
	if err := s.db.QueryRow(`SELECT t.id FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?`, e.ID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO attempts (task, n, kind, started) VALUES (?, 1, 'normal', 1)`, taskID); err != nil {
		t.Fatal(err)
	}
	var attemptID int64
	if err := s.db.QueryRow(`SELECT id FROM attempts WHERE task = ?`, taskID).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO stages (attempt, role, state, tokens, started, finished) VALUES (?, 'worker', 'done', 7, 1000, 2000)`, attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE efforts SET status = 'complete' WHERE id = ?`, e.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	beforeEfforts, beforeTasks, beforeAttempts, beforeTokens, beforeCost, beforeSeconds, err := s.RollupTotals(ctx, "proj2")
	if err != nil {
		t.Fatal(err)
	}
	var beforeRows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&beforeRows); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	afterEfforts, afterTasks, afterAttempts, afterTokens, afterCost, afterSeconds, err := s.RollupTotals(ctx, "proj2")
	if err != nil {
		t.Fatal(err)
	}
	var afterRows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&afterRows); err != nil {
		t.Fatal(err)
	}
	if beforeRows != afterRows {
		t.Fatalf("rollup rows changed: %d -> %d", beforeRows, afterRows)
	}
	if beforeEfforts != afterEfforts || beforeTasks != afterTasks || beforeAttempts != afterAttempts || beforeTokens != afterTokens || beforeCost != afterCost || beforeSeconds != afterSeconds {
		t.Fatalf("rollup totals changed: (%d,%d,%d,%d,%d) -> (%d,%d,%d,%d,%d)",
			beforeEfforts, beforeTasks, beforeAttempts, beforeTokens, beforeSeconds,
			afterEfforts, afterTasks, afterAttempts, afterTokens, afterSeconds)
	}
}

func TestRollup_IndependentProjects(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "p1")
	newProject(t, s, "p2")
	e1 := newEffort(t, s, "p1")
	e2 := newEffort(t, s, "p2")
	for _, e := range []model.Effort{e1, e2} {
		if _, err := s.SaveQueue(ctx, "tester", e.ID, []model.TaskDef{qdef("A")}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE efforts SET status = 'complete' WHERE id = ?`, e.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("rollup rows = %d, want 2 (one per project)", n)
	}
}
