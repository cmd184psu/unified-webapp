package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A private home folder is a cache: debug mode, which keeps records and work folders, does not keep it.
func TestDebugModeDoesNotKeepStageHomes(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("dbg", "any", indep(1))
	id := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, time.Now().UnixMilli())
	home := seedStageHome(t, h, id)
	settings := map[string]string{"debug_mode": "on", "stage_home_keep_days": "0"}
	if err := h.st.UpdateSettings(ctx, "t", settings); err != nil {
		t.Fatal(err)
	}
	h.eng.pruneAfterStage(ctx, id)
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("the home of a finished stage is still there: %v", err)
	}
}
