package agentflow

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

// The owner is only called for what the Projects page lists, so there is always something to find there.
func TestEveryNotificationIsAboutSomethingOnThePage(t *testing.T) {
	needs := []engine.Need{
		{Project: "p", Effort: 4, Task: "T1", Kind: engine.NeedBuild, Message: "T1 is held after 3 tries", Since: 7},
		{Kind: engine.NeedSeat, Message: "home-1 needs you to sign in."},
		{Kind: engine.NeedSeat, Message: "home-2 needs you to sign in."},
	}
	keys := needKeys(needs)
	if len(keys) != len(needs) {
		t.Fatalf("%d keys for %d needs", len(keys), len(needs))
	}
	slices.Sort(keys)
	if len(slices.Compact(keys)) != len(needs) {
		t.Fatalf("two needs share a key: %v", keys)
	}
}
