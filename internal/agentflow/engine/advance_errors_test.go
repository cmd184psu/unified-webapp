package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// An error from the final step of a finished effort must show as a blocked
// release with the reason, not vanish (UNIFIED-45).
func TestFailedReleaseStepShowsAsBlockedRelease(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	ef, err := h.st.GetEffort(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.st.GetProject(ctx, ef.Project)
	if err != nil {
		t.Fatal(err)
	}
	h.eng.blockFailedRelease(ctx, p, ef, errors.New("write notes: no such directory"))
	got, err := h.eng.ReleaseStatus(ctx, effort)
	if err != nil || got == nil || got.State != "blocked" || !strings.Contains(got.Reason, "no such directory") {
		t.Fatalf("release status = %+v, %v; want blocked with the cause", got, err)
	}
	// The same failure on the next pass does not add another event.
	before, _ := h.st.LatestReleaseEvent(ctx, effort, "")
	h.eng.blockFailedRelease(ctx, p, ef, errors.New("write notes: no such directory"))
	after, _ := h.st.LatestReleaseEvent(ctx, effort, "")
	if before.ID != after.ID {
		t.Fatalf("a repeated failure added an event: %d -> %d", before.ID, after.ID)
	}
}

// A busy computer holds the last step back for a moment; the owner has nothing to do about it.
func TestABusyComputerIsNotAFailedRelease(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	ef, err := h.st.GetEffort(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.st.GetProject(ctx, ef.Project)
	if err != nil {
		t.Fatal(err)
	}
	before, err := h.eng.ReleaseStatus(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	h.eng.blockFailedRelease(ctx, p, ef, fmt.Errorf("effort %d: %w", effort, errBusyComputer))
	after, err := h.eng.ReleaseStatus(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("release status = %+v, want it as it was: %+v", after, before)
	}
}
