package store

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestDeleteEffortRows_CleansAndRollsUp(t *testing.T) {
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
	if _, err := s.db.Exec(`INSERT INTO stages (attempt, role, state) VALUES (?, 'worker', 'done')`, attemptID); err != nil {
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
	// rollup row present
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("rollup rows = %d, want 1", n)
	}
	var efforts int
	if err := s.db.QueryRow(`SELECT efforts_merged FROM effort_rollups`).Scan(&efforts); err != nil {
		// fallback column name
		if err2 := s.db.QueryRow(`SELECT efforts FROM effort_rollups`).Scan(&efforts); err2 != nil {
			t.Fatalf("read rollup: %v / %v", err, err2)
		}
	}
	if efforts != 1 {
		t.Fatalf("rollup efforts = %d, want 1", efforts)
	}

	// second call removes nothing and keeps rollup row
	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM effort_rollups`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("rollup rows after second call = %d, want 1", n)
	}
}

func TestDeleteEffortRows_AlreadyCleaned(t *testing.T) {
	s, _ := openTemp(t)
	newProject(t, s, "proj2")
	e := newEffort(t, s, "proj2")
	if _, err := s.db.Exec(`UPDATE efforts SET status = 'complete' WHERE id = ?`, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	// already cleaned: second call removes nothing
	if err := s.DeleteEffortRows(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
}