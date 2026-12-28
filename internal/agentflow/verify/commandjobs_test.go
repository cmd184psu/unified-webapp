package verify

import (
	"context"
	"os"
	"testing"
	"time"
)

// A build took its old output away while go vet was reading it, and the task got the blame.
func TestChecksInACopyDoNotDisturbEachOther(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	cfg.WritableWorktree = true
	results, err := RunFeedback(context.Background(), cfg, []Argv{
		{"/bin/sh", "-c", "sleep 0.3; echo built > out.txt"},
		{"/bin/sh", "-c", "test -s out.txt && mv out.txt gone.txt"},
		{"/bin/sh", "-c", "sleep 0.3; test -s out.txt && test ! -e gone.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range results {
		if r.Failed() {
			t.Errorf("command %d failed: %s", i, r.Output)
		}
	}
	if left, _ := os.ReadDir(f.root); len(left) != 3 {
		t.Errorf("the copies were left behind: %v", left)
	}
}
