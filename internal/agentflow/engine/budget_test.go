package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestAT12_BudgetThresholds(t *testing.T) {
	cases := []struct {
		name     string
		b        Budget
		exhaust  bool
		fraction float64
		set      bool
	}{
		{"no limit", Budget{Tokens: 1 << 40, Seconds: 1 << 40}, false, 0, false},
		{"under 90%", Budget{Tokens: 899, TokenLimit: 1000}, false, 0.899, true},
		{"90%", Budget{Tokens: 900, TokenLimit: 1000}, false, 0.9, true},
		{"100%", Budget{Tokens: 1000, TokenLimit: 1000}, true, 1, true},
		{"time decides", Budget{Tokens: 10, TokenLimit: 1000, Seconds: 95, SecondsLimit: 100}, false, 0.95, true},
	}
	for _, c := range cases {
		if c.b.Set() != c.set || c.b.Exhausted() != c.exhaust || c.b.Fraction() != c.fraction {
			t.Errorf("%s: set=%v exhausted=%v fraction=%v", c.name, c.b.Set(), c.b.Exhausted(), c.b.Fraction())
		}
	}
	if usageTokens(nil) != 0 || usageTokens(&runner.Usage{InputTokens: 3, OutputTokens: 4}) != 7 ||
		usageTokens(&runner.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 9}) != 9 {
		t.Error("usageTokens must prefer the reported total, else input plus output")
	}
}

// AT12 / S5: the tokens of every runner call of a stage, the corrective
// follow-up included, are stored on the stage.
func TestAT12_StageTokensComeFromRunnerUsage(t *testing.T) {
	h := newStageHarness(t)
	h.fake.Script("reviewer",
		runner.Step{Reply: reviewBad, Usage: &runner.Usage{InputTokens: 100, OutputTokens: 20}},
		runner.Step{Reply: reviewPass, Usage: &runner.Usage{TotalTokens: 50}})
	f := h.attemptStage("alpha", "reviewer")
	h.run(f)
	st, err := h.st.GetStage(context.Background(), f.stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Tokens != 170 {
		t.Fatalf("stage tokens = %d, want 120 + 50", st.Tokens)
	}
	if tokens, _, err := h.st.EffortUsage(context.Background(), f.payload.Effort, 0); err != nil || tokens != 170 {
		t.Fatalf("effort usage = %d (%v), want 170", tokens, err)
	}
}

// R21: usage is counted and shown, never used to stop or hold work. An effort far over a budget from an
// older version still starts, starts new tasks and keeps running.
func TestR21_ABudgetNeverStopsWork(t *testing.T) {
	h := newDispHarness(t)
	h.standard(2)
	fix := h.dispProject("alpha", "any", indep(3))
	ctx := context.Background()
	limit := int64(1)
	if _, err := h.st.UpdateEffort(ctx, "t", fix.effort, store.EffortPatch{BudgetTokens: &limit}); err != nil {
		t.Fatal(err)
	}
	h.startRun("alpha")
	h.pass()
	open := h.openStages()
	if len(open) != 2 {
		t.Fatalf("first pass placed %d stages, want the 2 slots", len(open))
	}
	if err := h.st.RecordStageTokens(ctx, open[0].ID, 5000); err != nil {
		t.Fatal(err)
	}
	h.finish(open[0])
	h.pass()
	if n := len(h.openStages()); n != 2 {
		t.Fatalf("open stages over the budget = %d, want the next task started", n)
	}
	if got := h.eng.Runs().State("alpha"); got != model.RunRunning {
		t.Fatalf("run state over the budget = %s", got)
	}
	if err := h.eng.Runs().Stop(ctx, "t", "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Runs().Start(ctx, "t", "alpha"); err != nil {
		t.Fatalf("starting over the budget = %v", err)
	}
	b, err := h.eng.EffortBudget(ctx, mustEffort(t, h, fix.effort))
	if err != nil || b.Tokens != 5000 {
		t.Fatalf("usage = %+v (%v), want it counted", b, err)
	}
}

func mustEffort(t *testing.T, h *harness, id int64) model.Effort {
	t.Helper()
	ef, err := h.st.GetEffort(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return ef
}
