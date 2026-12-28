package engine

import (
	"context"
	"testing"
	"time"
)

// UNIFIED-286: the last review of the resume build asked twelve seats for a model with the name of the seat, and each refused.
func TestASeatIsAskedForItsOwnModelInEveryStep(t *testing.T) {
	ctx := context.Background()
	h, f := newLimitDispatch(t, &fakeSeats{}, time.Now, map[string]string{"fb-1a": "home-1", "fb-1b": "home-1", "fb-1-beam": "home-1"})
	addLimitBackend(t, h, "fb-1-beam")
	h.candidates("global", "", "reviewer", "fb-1-beam/freebuff")
	h.candidates("global", "", rolePlanReviewer, "fb-1-beam/freebuff")
	p, err := h.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	last, later, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, "")
	if err != nil || last.Backend != "fb-1-beam" || last.Model != seatModelBeam {
		t.Errorf("the last review: %+v, later %v, %v", last, later, err)
	}
	plan, _, why, err := h.eng.pickEffortStage(ctx, p, rolePlanReviewer, nil, "")
	if err != nil || plan.Backend != "fb-1-beam" || plan.Model != seatModelBeam {
		t.Errorf("the plan review: %+v (%s), %v", plan, why, err)
	}
	tried := avoidKey("fb-1-beam", seatModelBeam)
	if again, _, err := h.eng.pickReleaseReviewer(ctx, p, f.effort, tried); err != nil || again.Model != "" {
		t.Errorf("a seat that failed was asked again: %+v, %v", again, err)
	}
}
