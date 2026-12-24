package seat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// The shape a seat is shown after a refused report is the one its role is read with, and it
// carries the task's check word.
func TestCorrectionShapeMatchesTheRole(t *testing.T) {
	for _, role := range []string{"plan_reviewer", "planner"} {
		if s := queueSchema(role, "cw-1"); !strings.Contains(s, `"output"`) || !strings.Contains(s, `"end_marker":"cw-1"`) {
			t.Fatalf("%s shape = %s", role, s)
		}
	}
	if s := queueSchema("reviewer", "cw-1"); strings.Contains(s, `"output"`) || !strings.Contains(s, `"verdict"`) {
		t.Fatalf("reviewer shape = %s", s)
	}
}

// A seat given up for refused reports while it is still working is stopped with Esc.
func TestQueueSeatGivenUpForBadReportsIsStopped(t *testing.T) {
	patience := turnEndWait
	turnEndWait = 100 * time.Millisecond
	t.Cleanup(func() { turnEndWait = patience })
	a, fm, queue := queueSeat(t, "badresult")
	a.Profiles = engagedProfiles(queue)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	o := get(t, runAsync(a, ctx, queueReq(t, "worker")))
	if !errors.Is(o.err, ErrGaveUp) {
		t.Fatalf("want the seat given up, got %+v, %v", o.res, o.err)
	}
	if typed := fm.TypedInto(ownerSession); !slices.Contains(typed, "<Escape>") {
		t.Fatalf("no Escape typed: %q", typed)
	}
}
