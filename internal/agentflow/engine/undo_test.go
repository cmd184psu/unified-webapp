package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const reviewUndoRepair = `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"put it back"}`

// An attempt that restores the files an earlier attempt committed passes verify
// and review, shows the reviewer the lines it put back, and merges cleanly so
// the integration branch keeps the starting file.
func TestUndo_RestoredWorkIsShownToTheReviewerAndMerged(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker",
		runner.Step{Reply: workerOK, Edit: writeAt("README", "wrong\n")},
		runner.Step{Reply: workerOK, Edit: writeAt("README", "readme\n")})
	c.fake.Script("reviewer",
		runner.Step{Reply: reviewUndoRepair},
		runner.Step{Reply: reviewPass})
	c.run()
	ef := c.waitComplete()

	as := c.attempts(0)
	if len(as) != 2 || as[0].Outcome != model.OutcomeFailed || as[1].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	}
	if got := attemptRoles(t, c, as[1].ID); got != "worker,verify,reviewer,merge" {
		t.Fatalf("second attempt stages = %s, want worker,verify,reviewer,merge", got)
	}
	assertSecondReviewerPrompt(t, c, "earlier attempts of this task", "+readme")
	// gitT trims trailing newlines, so "readme\n" in the blob reads as "readme".
	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":README"); got != "readme" {
		t.Fatalf("integration README = %q, want readme", got)
	}
}

func TestUndo_LongChangeIsNamedNotShown(t *testing.T) {
	short := "diff --git a/README b/README\n--- a/README\n+++ b/README\n@@ -1 +1 @@\n-wrong\n+readme\n"
	if got := undoSection(short, "abc", nil); !strings.Contains(got, "(branch commit abc)") || !strings.Contains(got, "+readme\n```") {
		t.Errorf("short undo section = %q", got)
	}
	long := "diff --git a/x b/x\n--- a/x\n+++ b/x\n" + strings.Repeat("+more\n", reviewTotalCap/5)
	if got := undoSection(long, "abc", []string{"x"}); !strings.Contains(got, "`git diff abc` prints it.") || strings.Contains(got, "+more") {
		t.Errorf("long undo section = %.200q", got)
	}
}

func assertSecondReviewerPrompt(t *testing.T, c *chainRun, wants ...string) {
	t.Helper()
	revs := c.fake.CallsFor("reviewer")
	if len(revs) != 2 {
		t.Fatalf("reviewer calls = %d, want 2", len(revs))
	}
	for _, want := range wants {
		if !strings.Contains(revs[1].Prompt, want) {
			t.Errorf("second reviewer prompt lacks %q:\n%s", want, revs[1].Prompt)
		}
	}
}

func attemptRoles(t *testing.T, c *chainRun, attempt int64) string {
	t.Helper()
	stages, err := c.st.ListAttemptStages(context.Background(), attempt)
	if err != nil {
		t.Fatal(err)
	}
	var rs []string
	for _, st := range stages {
		rs = append(rs, st.Role)
	}
	return strings.Join(rs, ",")
}
