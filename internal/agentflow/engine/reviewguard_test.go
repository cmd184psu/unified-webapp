package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// A review that deletes the work it is judging has its verdict refused and the files put back.
func TestAReviewThatDeletesTheWorkIsUndone(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	deleted := ""
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass, Edit: func(r runner.Request) error {
		deleted = filepath.Join(r.Workdir, filepath.Base(r.Workdir)+".txt")
		return os.Remove(deleted)
	}}, runner.Step{Reply: reviewPass})
	c.run()
	var outcome string
	waitFor(t, "the first review to end", func() bool {
		for _, a := range c.attempts(0) {
			stages, _ := c.st.ListAttemptStages(ctx, a.ID)
			for _, s := range stages {
				if s.Role == "reviewer" && s.Outcome != "" {
					outcome = s.Outcome
					return true
				}
			}
		}
		return false
	})
	if outcome != OutcomePolicyViolation {
		t.Fatalf("outcome = %q", outcome)
	}
	if b, err := os.ReadFile(deleted); err != nil || len(b) == 0 {
		t.Fatalf("the work was not put back: %q %v", b, err)
	}
}
