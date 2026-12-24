package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// K4: what the reviewer found decides, not the verdict word. A blocker, a major or an unrated issue
// is repaired; minor issues only, or none, go on to the merge.
func TestReviewOutcomeFollowsTheFindings(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"clean pass", `{"verdict":"pass","summary":"s","issues":[]}`, OutcomePass},
		{"pass with a minor issue", `{"verdict":"pass","summary":"s","issues":[{"description":"nit","severity":"minor"}]}`, OutcomePass},
		{"pass with a major issue", `{"verdict":"pass","summary":"s","issues":[{"description":"x","severity":"major"}]}`, OutcomeRepair},
		{"pass with a blocker", `{"verdict":"pass","summary":"s","issues":[{"description":"x","severity":"blocker"}]}`, OutcomeRepair},
		{"repair with only minor issues", `{"verdict":"repair","summary":"s","issues":[{"description":"nit","severity":"minor"}],"repair_prompt":"p"}`, OutcomePass},
		{"repair with a major issue", `{"verdict":"repair","summary":"s","issues":[{"description":"x","severity":"major"}],"repair_prompt":"p"}`, OutcomeRepair},
		{"repair with no issue listed", `{"verdict":"repair","summary":"s","issues":[],"repair_prompt":"p"}`, OutcomeRepair},
	}
	for _, c := range cases {
		_, got, err := parseFinal("reviewer", c.reply, false)
		if err != nil || got != c.want {
			t.Errorf("%s: outcome %q (%v), want %q", c.name, got, err, c.want)
		}
	}
}

// writeLines makes a worker edit that writes n lines to T1.txt.
func writeLines(n int) func(runner.Request) error {
	text := strings.Repeat("line\n", n)
	return func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte(text), 0o644)
	}
}

// K4: a task gets one work review each time it is built, however large the change is, and a major
// finding reaches the next worker even when the reviewer wrote "pass" and no repair prompt.
func TestOneWorkReviewForEachBuild(t *testing.T) {
	defs := chainDefs()[:1]
	defs[0].FilesTouched = []string{"T1.txt"}
	c := newChainRun(t, nil, defs)
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeLines(200)})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"pass","summary":"s","issues":[{"description":"the total is never checked","severity":"major","file":"T1.txt","line":3}]}`})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeLines(210)})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	atts := c.attempts(0)
	if len(atts) != 2 {
		t.Fatalf("attempts = %d, want 2", len(atts))
	}
	for _, a := range atts {
		stages, err := c.st.ListAttemptStages(context.Background(), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		reviews := 0
		for _, st := range stages {
			if st.Role == "reviewer" {
				reviews++
			}
			if st.Role == "critique" {
				t.Errorf("attempt %d has a second review pass", a.N)
			}
		}
		if reviews != 1 {
			t.Errorf("attempt %d has %d work reviews, want 1", a.N, reviews)
		}
	}
	second := c.fake.CallsFor("worker")[1].Prompt
	if !strings.Contains(second, "[major] T1.txt:3 the total is never checked") {
		t.Errorf("the finding did not reach the next worker")
	}
	if strings.Contains(second, "Repair proposal from the previous review") {
		t.Errorf("the prompt has a repair proposal, but the reviewer wrote none")
	}
}
