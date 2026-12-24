package engine

import "testing"

// UNIFIED-180: an effort whose task is halted still read "running" and said nothing itself. Its record
// now carries the attention items about it.
func TestNeedsOwnerSaysWhichKindsAreAdvice(t *testing.T) {
	for _, k := range []string{"task_halted", "stalled", "seat_question", "task_resolved", "plan_halted", "compile_halted", "budget_cap", "task_needs_files", "seat_in_use"} {
		if !NeedsOwner(k) {
			t.Errorf("%s should need the owner", k)
		}
	}
	for _, k := range []string{"conflicting_guidance", "conflicting_guidance_summary", "started_from_backlog"} {
		if NeedsOwner(k) {
			t.Errorf("%s is advice for the agents, not a call for the owner", k)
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
