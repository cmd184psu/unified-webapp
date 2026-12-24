package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// The attention list never waits for a scan, not even for the first one: right after a restart that made
// every page wait for git to look at each working copy.
func TestLeftoversAreScannedInTheBackground(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	start := time.Now()
	var passed atomic.Int64
	c.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	addLeftover(t, c, "T1")
	if found := c.eng.leftoverWorktrees(ctx); len(found) != 0 {
		t.Fatalf("the first caller waited for the scan: %+v", found)
	}
	waitForLeftovers(t, c, 1)
	addLeftover(t, c, "T2")
	if found := c.eng.leftoverWorktrees(ctx); len(found) != 1 {
		t.Errorf("scanned again at once: %+v", found)
	}
	passed.Store(int64(leftoverScanEvery))
	waitForLeftovers(t, c, 2)
}

func addLeftover(t *testing.T, c *chainRun, task string) {
	t.Helper()
	head := gitT(t, c.repo, "rev-parse", "HEAD")
	if _, err := c.eng.deps.Git.AddTaskWorktree(context.Background(), c.repo, c.slug, "effort-99", task, head); err != nil {
		t.Fatal(err)
	}
}

func waitForLeftovers(t *testing.T, c *chainRun, want int) {
	t.Helper()
	waitFor(t, "the background scan to find it", func() bool {
		return len(c.eng.leftoverWorktrees(context.Background())) == want
	})
}
