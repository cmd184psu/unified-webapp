package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// The owner may add a check while a build runs. What it says about the code the build started from is no fault
// of the work.
func TestACheckAddedDuringABuildIsJudgedByHowItWasBefore(t *testing.T) {
	c := newChainRun(t, []string{"sh old.sh"}, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}})
	ctx := context.Background()
	writeFile(t, c.repo+"/old.sh", "exit 0\n")
	writeFile(t, c.repo+"/added.sh", "echo 'error: this never worked'; exit 1\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "checks")
	start := gitT(t, c.repo, "rev-parse", "HEAD")
	if err := c.eng.saveBaseline(ctx, c.effort, verify.Baseline{Commit: start, Commands: []string{"sh old.sh"}}); err != nil {
		t.Fatal(err)
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = []string{"sh old.sh", "sh added.sh"}
	if err := c.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	c.script(1, reviewPass, nil)
	c.run()
	c.waitComplete()
	if workers := len(c.fake.CallsFor("worker")); workers != 1 {
		t.Errorf("%d workers, want 1: the work was blamed for what failed before it", workers)
	}
	base, err := c.eng.loadBaseline(ctx, c.effort)
	if err != nil || len(base.Commands) != 2 || len(base.Failures) != 1 {
		t.Errorf("baseline = %+v, %v", base, err)
	}
}
