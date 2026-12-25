package engine

import (
	"context"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A step behind another one waits for its turn. It is stuck only when nothing runs where it waits.
func TestAStepThatWaitsItsTurnIsNotStuck(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	var stages [2]int64
	for i, slug := range []string{"first", "second"} {
		if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: bareRepo(t), ModelScope: "any"}); err != nil {
			t.Fatal(err)
		}
		ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
		if err != nil {
			t.Fatal(err)
		}
		stage, err := h.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "verify", Backend: "verify"})
		if err != nil {
			t.Fatal(err)
		}
		stages[i] = stage.ID
	}
	if err := h.st.StartStage(ctx, stages[0], "job"); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	h.eng.deps.Clock = func() time.Time { return later }
	if stuckStages(t, h.eng)[stages[1]] {
		t.Error("a check behind another check is called stuck")
	}
	if err := h.st.FinishStage(ctx, stages[0], "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	if !stuckStages(t, h.eng)[stages[1]] {
		t.Error("a check that nothing runs before is not called stuck")
	}
}

// stuckStages are the stages that the owner is told stand still.
func stuckStages(t *testing.T, e *Engine) map[int64]bool {
	t.Helper()
	items, err := e.computeAttention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	stuck := map[int64]bool{}
	for _, item := range items {
		if item.Kind == "stalled" && item.Stage != 0 {
			stuck[item.Stage] = true
		}
	}
	return stuck
}
