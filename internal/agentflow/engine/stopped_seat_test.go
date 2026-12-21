package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// UNIFIED-179: a managed seat the owner stopped takes no new stage. Left in a role list it used to be
// picked, and the stage then waited for ever on a session that AF never starts.
func stoppedSeatHarness(t *testing.T, desired string) (*harness, *view, store.Candidate) {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	for _, name := range []string{"fb-1a", "fb-2a"} {
		if err := h.eng.AddBackend(ctx, "t", store.Backend{Name: name, APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: name}}}); err != nil {
			t.Fatal(err)
		}
		state := "running"
		if name == "fb-1a" {
			state = desired
		}
		if err := h.st.CreateSeat(ctx, "t", store.Seat{Callsign: name, Provider: "freebuff", Workdir: "/w", Backend: name, Profile: name, Session: name, DesiredState: state}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := h.eng.newView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return h, v, store.Candidate{Backend: "fb-1a", Model: "fb-1a", Role: "reviewer"}
}

func TestStoppedManagedSeatIsSkippedByCandidateSelection(t *testing.T) {
	_, v, stopped := stoppedSeatHarness(t, "stopped")
	got := skipReason(v, store.Project{}, stopped, true)
	if !strings.Contains(got, "stopped") || !strings.Contains(got, "fb-1a") {
		t.Fatalf("reason for the stopped seat = %q, want it to say seat fb-1a is stopped", got)
	}
	if !v.down["fb-1a"] {
		t.Fatalf("the pickers that read view.down still offer a stopped seat")
	}
	running := store.Candidate{Backend: "fb-2a", Model: "fb-2a", Role: "reviewer"}
	if got := skipReason(v, store.Project{}, running, true); got != "" {
		t.Fatalf("a running seat was skipped: %q", got)
	}
	if v.down["fb-2a"] {
		t.Fatalf("a running seat counted as down")
	}
}

func TestStartedManagedSeatIsNoLongerSkipped(t *testing.T) {
	_, v, c := stoppedSeatHarness(t, "running")
	if got := skipReason(v, store.Project{}, c, true); got != "" {
		t.Fatalf("a seat whose desired state is running was skipped: %q", got)
	}
}

// Stopping a seat changes the next pass; nothing needs a restart.
func TestSeatStoppedAfterwardsIsSkippedOnTheNextPass(t *testing.T) {
	ctx := context.Background()
	h, v, c := stoppedSeatHarness(t, "running")
	if got := skipReason(v, store.Project{}, c, true); got != "" {
		t.Fatalf("running seat skipped: %q", got)
	}
	seat, err := h.st.GetSeat(ctx, "fb-1a")
	if err != nil {
		t.Fatal(err)
	}
	seat.DesiredState = "stopped"
	if err := h.st.UpdateSeat(ctx, "t", seat); err != nil {
		t.Fatal(err)
	}
	v2, err := h.eng.newView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := skipReason(v2, store.Project{}, c, true); !strings.Contains(got, "stopped") {
		t.Fatalf("reason after stopping = %q", got)
	}
}
