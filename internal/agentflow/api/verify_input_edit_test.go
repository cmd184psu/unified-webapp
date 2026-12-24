package api

import (
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"testing"
)

func TestProjectInputEditRequestsOnlyCurrentVerifierHalt(t *testing.T) {
	e := newEnv(t, envOpt{})
	ctx := t.Context()
	id := e.approvedProject("fixtures")
	const path = "/api/projects/fixtures"
	edit := func(values map[string]string) {
		e.ok("PATCH", path, map[string]any{"required_feedback_env": []string{"FIXTURE"}, "feedback_env": values}, 200)
	}
	edit(map[string]string{"FIXTURE": "missing"})
	ef, err := e.st.GetEffort(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateEffortStatusIf(ctx, "test", id, ef.Status, model.EffortRunning); err != nil {
		t.Fatal(err)
	}
	q, err := e.st.GetQueue(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.st.StartAttempt(ctx, tasks[0].ID, model.AttemptNormal, "", "")
	if err != nil {
		t.Fatal(err)
	}
	stage, err := e.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.FinishStage(ctx, stage.ID, model.StageVerifyEnvironment, "input unavailable", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.st.FinishAttempt(ctx, a.ID, model.OutcomeAbandoned, "", ""); err != nil {
		t.Fatal(err)
	}
	edit(map[string]string{"FIXTURE": "new-path", "MODE": "unused"})
	edit(map[string]string{"FIXTURE": "new-path", "MODE": "changed"})
	rows, err := e.st.ListEvents(ctx, "verify_input_recheck", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Action != "requested" {
		t.Fatalf("expected exactly one declared-input recheck, got %+v, %v", rows, err)
	}
	if e.eng.Runs().State("fixtures") != model.RunStopped {
		t.Fatal("input edit started a stopped project")
	}
}
