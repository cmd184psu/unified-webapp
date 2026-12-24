package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// When the account for the final check is used up, the page says so instead of promising a check at once.
func TestAFinishedProgramSaysWhichAccountItWaitsFor(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{ErrClass: runner.ErrUsageTapped, Err: errors.New("You've hit your limit")})
	c.run()
	var v BuildView
	waitFor(t, "the build to say what it waits for", func() bool {
		var err error
		v, err = c.eng.BuildView(context.Background(), c.slug, c.effort)
		return err == nil && acceptStages(c) == 1 && v.Step != "" && v.Waiting != ""
	})
	if !strings.Contains(v.Waiting, "is used up") {
		t.Errorf("it waits for %q", v.Waiting)
	}
}

// A program is finished when its last check has ended, not when its last file is written.
func TestAProgramIsFinishedAfterItsLastCheck(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.frd()
	c.script(1, reviewPass, nil)
	c.fake.Script("reviewer", runner.Step{Reply: acceptOK})
	c.run()
	c.waitComplete()
	ctx := context.Background()
	stages, err := c.st.ListEffortStages(ctx, c.effort)
	if err != nil || len(stages) == 0 {
		t.Fatal(stages, err)
	}
	last := stages[len(stages)-1].Finished
	if v, err := c.eng.BuildView(ctx, c.slug, c.effort); err != nil || v.Finished < last {
		t.Errorf("finished at %d, %v, but its last check ended at %d", v.Finished, err, last)
	}
}
