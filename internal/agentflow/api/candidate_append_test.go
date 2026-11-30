package api

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestAppendRoleCandidateAPI(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/backends", backendReq("local"), 201)
	e.addProject("p1")
	body := map[string]any{"backend": "local", "model": "m2", "roles": []string{"worker", "reviewer"}}
	e.field("POST", "/api/candidates/append", body, "paid_opt_in")
	body["paid_opt_in"] = true
	first := decode[store.CandidateAppendResult](t, e.ok("POST", "/api/candidates/append", body, 200))
	if !slices.Equal(first.Added, []string{"worker", "reviewer"}) {
		t.Fatal(first)
	}
	project := decode[store.CandidateAppendResult](t, e.ok("POST", "/api/projects/p1/candidates/append", body, 200))
	if !slices.Equal(project.Present, first.Added) {
		t.Fatal(project)
	}
	rows := decode[[]CandidateView](t, e.ok("GET", "/api/candidates", nil, 200))
	if len(rows) != 2 || rows[0].Scope != "global" || rows[1].Scope != "global" {
		t.Fatal(rows)
	}
}
