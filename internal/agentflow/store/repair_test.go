package store

import (
	"errors"
	"testing"
)

func TestSetNeedsRepair(t *testing.T) {
	s, e, ids := queueFixture(t)
	if err := s.SetNeedsRepair(ctx, ids["A"], "worktree dirty"); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.db.QueryRowContext(ctx, `SELECT needs_repair_reason FROM tasks WHERE id = ?`, ids["A"]).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "worktree dirty" {
		t.Fatalf("needs repair reason = %q, want %q", got, "worktree dirty")
	}
	if err := s.SetNeedsRepair(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
	_ = e
}

func TestNeedsRepairTasks(t *testing.T) {
	s, e, ids := queueFixture(t)
	if err := s.SetNeedsRepair(ctx, ids["A"], "r1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNeedsRepair(ctx, ids["C"], "r2"); err != nil {
		t.Fatal(err)
	}
	check := func(name string, tasks []NeedsRepairTask) {
		t.Helper()
		if len(tasks) != 2 {
			t.Fatalf("%s: len = %d, want 2", name, len(tasks))
		}
		if tasks[0].Task.ID != ids["A"] || tasks[0].Reason != "r1" {
			t.Fatalf("%s: first = id %d reason %q, want id %d reason %q", name, tasks[0].Task.ID, tasks[0].Reason, ids["A"], "r1")
		}
		if tasks[1].Task.ID != ids["C"] || tasks[1].Reason != "r2" {
			t.Fatalf("%s: second = id %d reason %q, want id %d reason %q", name, tasks[1].Task.ID, tasks[1].Reason, ids["C"], "r2")
		}
		if tasks[0].Reason == tasks[1].Reason {
			t.Fatalf("%s: reasons must stay distinct, both %q", name, tasks[0].Reason)
		}
	}
	scoped, err := s.NeedsRepairTasks(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("effort-scoped", scoped)
	all, err := s.NeedsRepairTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	check("all", all)
	if len(all) != 2 {
		t.Fatalf("all len = %d, want 2", len(all))
	}
}

func TestClearNeedsRepair(t *testing.T) {
	s, _, ids := queueFixture(t)
	if err := s.SetNeedsRepair(ctx, ids["A"], "boom"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearNeedsRepair(ctx, ids["A"]); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.db.QueryRowContext(ctx, `SELECT needs_repair_reason FROM tasks WHERE id = ?`, ids["A"]).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("reason = %q, want empty", got)
	}
	tasks, _ := s.NeedsRepairTasks(ctx)
	if len(tasks) != 0 {
		t.Fatalf("len = %d, want 0", len(tasks))
	}
	if err := s.ClearNeedsRepair(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}
