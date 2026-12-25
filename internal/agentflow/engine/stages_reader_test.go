package engine

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// The checks ran before the review. A work reviewer's own commands are kept short, a worker's are not.
func TestAWorkReviewersCommandsAreKeptShort(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	run.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	run.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	run.run()
	waitUntil(t, "the review", func() bool { return len(run.fake.CallsFor("reviewer")) > 0 })
	if got := run.fake.CallsFor("reviewer")[0].Request; got.CommandLimit != 3*time.Minute || got.CommandHint == "" {
		t.Errorf("reviewer: %s, %q", got.CommandLimit, got.CommandHint)
	}
	if got := run.fake.CallsFor("worker")[0].Request; got.CommandLimit != 0 {
		t.Errorf("worker: %s", got.CommandLimit)
	}
}
