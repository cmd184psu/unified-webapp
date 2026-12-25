package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Where a stage belongs is read from its task. Looking through every job there ever was, once for each busy seat,
// kept the pages waiting for seconds.
func TestWhereAStageBelongsIsReadFromItsTask(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx := t.Context()
	att, err := run.st.StartAttempt(ctx, run.tasks[0].ID, model.AttemptNormal, "", "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := run.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	project, effort, task := run.eng.stageWhere(ctx, st)
	if project != run.slug || effort != run.effort || task != "T1" {
		t.Errorf("the stage belongs to %q, %d, %q", project, effort, task)
	}
}
