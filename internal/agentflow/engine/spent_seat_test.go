package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// spentSeats says which sessions have had every message this hour allows.
type spentSeats struct {
	*fakeSeats
	spent string
}

func (s spentSeats) AtHourlyLimit(session string) bool { return session == s.spent }

// A seat that may not be written to for the rest of the hour gets no job: it would only hold it, unstarted.
func TestSeatAtItsHourlyLimitGetsNoJob(t *testing.T) {
	h, _, _ := stoppedSeatHarness(t, "running")
	h.eng.deps.Seats = spentSeats{fakeSeats: newFakeSeats(), spent: "fb-1a"}
	v, err := h.eng.newView(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	spent := store.Candidate{Backend: "fb-1a", Model: "fb-1a", Role: "reviewer"}
	if got := skipReason(v, store.Project{}, spent, true); !strings.Contains(got, "seat fb-1a has had its messages for this hour") {
		t.Fatalf("reason = %q", got)
	}
	other := store.Candidate{Backend: "fb-2a", Model: "fb-2a", Role: "reviewer"}
	if got := skipReason(v, store.Project{}, other, true); got != "" {
		t.Fatalf("the other seat was skipped: %q", got)
	}
}
