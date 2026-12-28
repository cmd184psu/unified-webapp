package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A group knows only the model that wrote most of it, not its backend, and the model of a seat has the name of
// its backend. The seat must still not review its own work, even when it is listed first.
func TestAGroupIsNotReviewedByTheSeatThatWroteIt(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	c.addBackend("seat", 4, false, false, "seat")
	c.candidates("global", "", "worker", "seat/seat")
	c.candidates("global", "", "reviewer", "seat/seat", "gpu/m2")
	c.work(3, goodWriters().write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	calls := c.fake.CallsFor("reviewer")
	if len(calls) == 0 || calls[0].Request.Model != "m2" {
		t.Errorf("the group was reviewed by %q, which wrote it", calls[0].Request.Model)
	}
}

func TestLimitSeatFamilyAttribution(t *testing.T) {
	v := limitView("home-1", "fb-1a", "fb-1b", "fb-1-beam")
	families := []struct {
		model  string
		family string
		tier   int
	}{
		{seatModelDeepSeek, "deepseek", 2},
		{seatModelBeam, "beam", 2},
		{seatModelSolar, "solar", 2},
		{seatModelFlint, seatModelFlint, 3},
	}
	for _, tc := range families {
		if got := seatAwareFamily(v, "fb-1a", tc.model); got != tc.family {
			t.Fatalf("seatAwareFamily(%s) = %q, want %q", tc.model, got, tc.family)
		}
		if got := seatModelTier(v.snap, "fb-1a", tc.model); got != tc.tier {
			t.Fatalf("seatModelTier(%s) = %d, want %d", tc.model, got, tc.tier)
		}
	}

	v.snap.Candidates = []store.Candidate{
		{Scope: "global", Role: "reviewer", Position: 1, Backend: "fb-1b", Model: "freebuff"},
		{Scope: "global", Role: "reviewer", Position: 2, Backend: "fb-1-beam", Model: "freebuff"},
	}
	writer := Pick{Backend: "fb-1a", Model: seatModelDeepSeek, SeatModel: seatModelDeepSeek}
	project := store.Project{Slug: "proj", AllowSameFamilyReview: false}
	pk, reason := reviewerFor(v, project, v.candidates("reviewer", ""), writer, true)
	if reason != "" {
		t.Fatalf("reviewerFor = %q, want a reviewer seat from the pool", reason)
	}
	if pk.Backend != "fb-1-beam" {
		t.Fatalf("reviewer backend = %q, want fb-1-beam", pk.Backend)
	}
	if pk.SeatModel != seatModelBeam {
		t.Fatalf("reviewer seat model = %q, want %s (a different allowed family from the writer)", pk.SeatModel, seatModelBeam)
	}
	if got := seatAwareFamily(v, pk.Backend, pk.SeatModel); got != "beam" {
		t.Fatalf("reviewer family = %q, want beam", got)
	}
}
