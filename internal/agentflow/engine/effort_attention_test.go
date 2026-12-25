package engine

import "testing"

// One table says which kinds need the owner: the pages, the notifications and an effort's record all follow it.
func TestNeedsOwnerIsWhatThePagesList(t *testing.T) {
	for kind := range ownerNeeds {
		if !NeedsOwner(kind) {
			t.Errorf("%s is listed for the owner and does not count as such", kind)
		}
	}
	for _, kind := range []string{"conflicting_guidance", "started_from_backlog", "orphan_worktrees", "peer_unreachable", "awaiting_peer_result", "metered_cap"} {
		if NeedsOwner(kind) {
			t.Errorf("%s calls the owner, and no page lists it", kind)
		}
	}
}

func TestEffortAttentionKeepsOnlyThatEffortsOwnerItems(t *testing.T) {
	items := []AttentionItem{
		{Project: "p", Effort: 144, Task: "T001", Kind: "task_halted", Message: "T001 is stuck", Since: 5},
		{Project: "p", Effort: 144, Kind: "conflicting_guidance", Message: "advice"},
		{Project: "p", Effort: 145, Task: "T001", Kind: "task_halted", Message: "another effort"},
		{Kind: "service_hold", Message: "service held"}, // about the whole service, effort 0
		{Project: "p", Effort: 144, Stage: 9, Kind: "stalled", Message: "stage 9 running for 20 minutes", Since: 9},
	}
	got := EffortAttention(items, 144)
	if len(got) != 2 || got[0].Kind != "task_halted" || got[1].Kind != "stalled" {
		t.Fatalf("got %+v, want the halted task then the stalled stage of effort 144", got)
	}
	if got := EffortAttention(items, 146); len(got) != 0 {
		t.Fatalf("an effort with nothing wrong got %+v", got)
	}
	if got := EffortAttention(nil, 144); got != nil && len(got) != 0 {
		t.Fatalf("no items gave %+v", got)
	}
}
