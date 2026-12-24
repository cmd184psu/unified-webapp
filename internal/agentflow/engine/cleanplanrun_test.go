package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// removeCleanPath lists a tree and removes each file on its own, logging every
// one, including files under a read-only Go module cache.
func TestRemoveCleanPathRemovesEachFileAndLogsIt(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "stage")
	mod := filepath.Join(root, "home", "go", "pkg", "mod", "x.org", "m@v1")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(mod, "a_test.go"), filepath.Join(mod, "b.go"), filepath.Join(root, "RESULT.json")} {
		if err := os.WriteFile(f, []byte("data"), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(base, "other.txt")
	if err := os.WriteFile(other, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{mod, filepath.Dir(mod), filepath.Join(root, "home", "go", "pkg", "mod")} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, _ error) error { _ = os.Chmod(p, 0o755); return nil })
	})
	var lines []string
	freed, err := removeCleanPath(root, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	if err != nil {
		t.Fatalf("removeCleanPath: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("tree remains: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("a neighbour was removed: %v", err)
	}
	if freed != 12 {
		t.Fatalf("freed = %d, want 12", freed)
	}
	log := strings.Join(lines, "\n")
	for _, want := range []string{"removed " + filepath.Join(mod, "a_test.go"), "removed " + filepath.Join(mod, "b.go"), "removed " + filepath.Join(root, "RESULT.json"), "removed dir " + root} {
		if !strings.Contains(log, want) {
			t.Fatalf("log lacks %q:\n%s", want, log)
		}
	}
}
