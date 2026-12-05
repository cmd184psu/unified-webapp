package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

func TestCleanEndpointNotFound(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/efforts/999999/clean", nil, http.StatusNotFound)
}

func TestCleanEndpointConflict(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	e.ok("POST", "/api/efforts/"+itoa(ef.ID)+"/clean", nil, http.StatusConflict)
}

func TestCleanEndpointSuccess(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	e.ok("POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/abandon", nil, http.StatusOK)
	out := e.ok("POST", "/api/efforts/"+itoa(ef.ID)+"/clean", nil, http.StatusOK)
	var res engine.CleanPlanRunResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode clean result: %v", err)
	}
}

func TestCleanEndpointRepeatedCall(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	e.ok("POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/abandon", nil, http.StatusOK)
	e.ok("POST", "/api/efforts/"+itoa(ef.ID)+"/clean", nil, http.StatusOK)
	e.ok("POST", "/api/efforts/"+itoa(ef.ID)+"/clean", nil, http.StatusOK)
}
