package api

import (
	"testing"
	"time"
)

// An effort's disk use is a walk over every stage folder, worktree and queue of the effort, and the total does
// it for every effort of every project: about 1.4 seconds per request on a busy machine, paid again on every
// poll of every open tab. The answer is kept for a short time.
func TestDiskUseIsCachedForAShortTime(t *testing.T) {
	oldTTL, oldNow := diskUseTTL, diskUseNow
	t.Cleanup(func() { diskUseTTL, diskUseNow = oldTTL, oldNow; resetDiskUseCache() })
	resetDiskUseCache()
	now := time.Unix(1000, 0)
	diskUseNow = func() time.Time { return now }
	diskUseTTL = time.Minute
	calls := 0
	compute := func() int64 { calls++; return int64(100 * calls) }

	if got := cachedDiskUse(7, compute); got != 100 {
		t.Fatalf("first call = %d, want 100", got)
	}
	now = now.Add(30 * time.Second)
	if got := cachedDiskUse(7, compute); got != 100 || calls != 1 {
		t.Fatalf("within the TTL: got %d after %d walks, want the cached 100 after 1", got, calls)
	}
	if got := cachedDiskUse(8, compute); got != 200 || calls != 2 {
		t.Fatalf("another effort has its own entry: got %d after %d walks", got, calls)
	}
	now = now.Add(31 * time.Second)
	if got := cachedDiskUse(7, compute); got != 300 || calls != 3 {
		t.Fatalf("after the TTL it walks again: got %d after %d walks", got, calls)
	}
	diskUseTTL = 0
	cachedDiskUse(7, compute)
	cachedDiskUse(7, compute)
	if calls != 5 {
		t.Fatalf("a TTL of 0 turns the cache off: %d walks, want 5", calls)
	}
}
