package engine

import (
	"errors"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestUnavailableDifferentModelRetriesDispatchedReviewer(t *testing.T) {
	now := time.Now().Add(time.Minute)
	c := newUnavailableReviewerRun(t, func() time.Time { return now })
	c.candidates("global", "", "reviewer", unavailableReviewerBackend+"/"+unavailableReviewerModel, unavailableReviewerBackend+"/"+alternateReviewerModel)
	c.fake.Script("reviewer", runner.Step{ErrClass: runner.ErrCrash, Err: errors.New("Model unavailable: some-other-provider/" + unavailableReviewerModel)}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "reviewed task", func() bool { return c.taskStatus() == model.StatusPassed })
	calls := c.fake.CallsFor("reviewer")
	if len(calls) != 2 {
		t.Fatalf("reviewer calls = %d, want two", len(calls))
	}
	if calls[0].Request.Model != unavailableReviewerModel || calls[1].Request.Model != unavailableReviewerModel {
		t.Fatalf("reviewer models = %q, %q; want %q both times", calls[0].Request.Model, calls[1].Request.Model, unavailableReviewerModel)
	}
}
