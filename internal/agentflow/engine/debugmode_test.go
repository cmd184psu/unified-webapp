package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// While debug mode is on, finishing a stage prunes no stage home, even one the normal rules would remove;
// turning it off lets the same pass remove it.
func TestDebugModeKeepsStageHomes(t *testing.T) {
	h := newDispHarness(t)
	ctx := context.Background()
	if h.eng.debugMode(ctx) {
		t.Fatal("debug mode must be off by default")
	}
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"stage_home_keep_days": "0"}); err != nil {
		t.Fatal(err)
	}
	f := h.dispProject("dbg", "any", indep(2))
	finish := func(task int64, job string) (model.Attempt, model.Stage) {
		a, err := h.st.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m1")
		if err != nil {
			t.Fatal(err)
		}
		st, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.StartStage(ctx, st.ID, job); err != nil {
			t.Fatal(err)
		}
		if err := h.st.FinishStage(ctx, st.ID, OutcomePass, "", nil); err != nil {
			t.Fatal(err)
		}
		return a, st
	}
	a1, s1 := finish(f.tasks[0].ID, "job-1")
	m1 := seedStageHome(t, h, s1.ID)
	if err := h.st.FinishAttempt(ctx, a1.ID, model.OutcomePassed, "", "m2"); err != nil {
		t.Fatal(err)
	}
	_, s2 := finish(f.tasks[1].ID, "job-2")
	seedStageHome(t, h, s2.ID)

	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "on"}); err != nil {
		t.Fatal(err)
	}
	if !h.eng.debugMode(ctx) {
		t.Fatal("debug mode did not follow the setting")
	}
	h.eng.pruneAfterStage(ctx, s2.ID)
	if _, err := os.Stat(m1); err != nil {
		t.Fatalf("debug mode removed a stage home: %v", err)
	}

	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "off"}); err != nil {
		t.Fatal(err)
	}
	h.eng.pruneAfterStage(ctx, s2.ID)
	if _, err := os.Stat(m1); !os.IsNotExist(err) {
		t.Fatalf("with debug mode off the same pass should remove the home: %v", err)
	}
}

// Debug mode keeps a work folder for its days, and no longer.
func TestDebugModeLetsGoAfterItsDays(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("diskold", "any", indep(1))
	old := time.Now().Add(-11 * 24 * time.Hour).UnixMilli()
	id := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, old)
	home := seedStageHome(t, h, id)
	settings := map[string]string{"debug_mode": "on", "stage_home_keep_days": "0"}
	if err := h.st.UpdateSettings(ctx, "t", settings); err != nil {
		t.Fatal(err)
	}
	h.eng.pruneAfterStage(ctx, id)
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("an 11 day old home should be gone: %v", err)
	}
}
