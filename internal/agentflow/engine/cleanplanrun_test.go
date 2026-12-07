package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanPlanRunSkippedGuardLeavesTreeUntouched(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dataDir, "leftover.txt")
	if err := os.WriteFile(target, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := CleanPlan{
		EffortID: 1,
		Actions: []CleanAction{
			{
				Kind:  CleanRemovePath,
				Path:  target,
				Guard: func() bool { return false },
			},
		},
	}
	if err := runCleanPlan(context.Background(), dataDir, plan); err != nil {
		t.Fatalf("runCleanPlan: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("skipped guard removed %s: %v", target, err)
	}
}

func TestCleanPlanRunSecondRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dataDir, "removable.txt")
	if err := os.WriteFile(target, []byte("remove me"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := CleanPlan{
		EffortID: 2,
		Actions: []CleanAction{
			{
				Kind:  CleanRemovePath,
				Path:  target,
				Guard: func() bool { return true },
			},
		},
	}
	if err := runCleanPlan(context.Background(), dataDir, plan); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("first run did not remove %s", target)
	}
	// Second run must not recreate or alter anything.
	if err := runCleanPlan(context.Background(), dataDir, plan); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("second run changed state for %s", target)
	}
}
