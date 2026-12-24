package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// The attention list never waits for a repeated scan: it uses the last one while a new one runs.
func TestLeftoversAreScannedInTheBackground(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	start := time.Now()
	var passed atomic.Int64
	c.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	if found, err := c.eng.leftoverWorktrees(ctx); err != nil || len(found) != 0 {
		t.Fatalf("first scan = %+v (%v), want nothing", found, err)
	}
	head := gitT(t, c.repo, "rev-parse", "HEAD")
	if _, err := c.eng.deps.Git.AddTaskWorktree(ctx, c.repo, c.slug, "effort-99", "T1", head); err != nil {
		t.Fatal(err)
	}
	if found, _ := c.eng.leftoverWorktrees(ctx); len(found) != 0 {
		t.Errorf("scanned again at once: %+v", found)
	}
	passed.Store(int64(leftoverScanEvery))
	waitFor(t, "the background scan to find it", func() bool {
		found, err := c.eng.leftoverWorktrees(ctx)
		return err == nil && len(found) == 1
	})
}
