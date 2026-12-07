package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestTasksViewNeedsRepairReason(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{
		{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}},
		{Key: "T2", Title: "second", Phase: "P1", Prompt: "do second", Acceptance: []string{"b"}},
	}
	if _, err := e.st.SaveQueue(t.Context(), "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(t.Context(), ef.ID)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
	if err := e.st.SetNeedsRepair(t.Context(), tasks[0].ID, "worktree dirty"); err != nil {
		t.Fatal(err)
	}

	out := e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks", nil, http.StatusOK)
	var views []TaskView
	if err := json.Unmarshal(out, &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("views = %d", len(views))
	}
	var withReason, without *TaskView
	for i := range views {
		if views[i].Key == "T1" {
			withReason = &views[i]
		}
		if views[i].Key == "T2" {
			without = &views[i]
		}
	}
	if withReason == nil || without == nil {
		t.Fatalf("views = %+v", views)
	}
	if withReason.NeedsRepairReason != "worktree dirty" {
		t.Fatalf("reason with = %q", withReason.NeedsRepairReason)
	}
	if !withReason.NeedsRepair {
		t.Fatalf("needs repair flag not set: %+v", withReason)
	}
	if without.NeedsRepairReason != "" {
		t.Fatalf("reason without = %q", without.NeedsRepairReason)
	}
	if without.NeedsRepair {
		t.Fatalf("needs repair flag set without reason: %+v", without)
	}
}