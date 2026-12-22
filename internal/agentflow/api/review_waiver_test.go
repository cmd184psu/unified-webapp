package api

import (
	"fmt"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestTasksAcceptWithoutReviewRefusals(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}}}
	if _, err := e.st.SaveQueue(t.Context(), "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks := fmt.Sprintf("/api/projects/p1/efforts/%d/tasks/", ef.ID)
	e.ok("POST", tasks+"T1/accept-without-review", map[string]any{"reason": " "}, http.StatusBadRequest)
	e.ok("POST", tasks+"T9/accept-without-review", map[string]any{"reason": "why"}, http.StatusNotFound)
	e.ok("POST", tasks+"T1/accept-without-review", map[string]any{"reason": "why"}, http.StatusConflict)
}
