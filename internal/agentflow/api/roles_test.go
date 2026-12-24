package api

import (
	"net/http"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func roleOf(t *testing.T, view RolesView, role string) RoleView {
	t.Helper()
	for _, r := range view.Roles {
		if r.Role == role {
			return r
		}
	}
	t.Fatalf("no role %s in %+v", role, view.Roles)
	return RoleView{}
}

func TestRolesAreGivenToThePoolAndToModels(t *testing.T) {
	f := homesFlow(t)
	view := decode[RolesView](t, f.ok("PUT", "/api/roles/worker", map[string]any{"sources": []string{store.SeatPool, "m2"}}, http.StatusOK))
	worker := roleOf(t, view, "worker")
	if len(worker.Sources) != 2 || worker.Sources[0].Name != store.SeatPool || worker.Sources[0].Serving != 4 || worker.Sources[1].Serving != 1 {
		t.Fatalf("worker = %+v, want the pool of 4 seats, then m2", worker)
	}
	f.ok("PUT", "/api/homes/home-2", map[string]any{"on": false}, http.StatusOK)
	view = decode[RolesView](t, f.ok("GET", "/api/roles", nil, http.StatusOK))
	if got := roleOf(t, view, "worker").Sources[0].Serving; got != 2 {
		t.Errorf("the pool has %d seats after a home was switched off, want 2", got)
	}
	f.ok("PUT", "/api/roles/worker", map[string]any{"sources": []string{"nobody"}}, http.StatusBadRequest)
}

// Claude never reviews work (R14), and a plan is not reviewed by the family that made it (R1, R3).
func TestAModelThatMustNotHaveARoleSaysWhy(t *testing.T) {
	f := newFlow(t, envOpt{widthZero: true})
	f.ok("POST", "/api/backends", map[string]any{"name": "claude", "api_type": "claude", "slots": 1, "models": []map[string]any{{"model": "claude-sonnet-5-5"}}}, http.StatusCreated)
	view := decode[RolesView](t, f.ok("GET", "/api/roles", nil, http.StatusOK))
	reasons := map[string]map[string]string{}
	for _, m := range view.Models {
		reasons[m.Name] = m.Barred
	}
	if reasons["claude-sonnet-5-5"]["reviewer"] == "" {
		t.Errorf("Claude may review work: %+v", view.Models)
	}
	if reasons["m1"]["plan_reviewer"] == "" || reasons["m3"]["planner"] == "" {
		t.Errorf("a planner may review its own plans: %+v", view.Models)
	}
	body := string(f.ok("PUT", "/api/roles/reviewer", map[string]any{"sources": []string{"claude-sonnet-5-5"}}, http.StatusBadRequest))
	if !strings.Contains(body, "Claude does not review work") {
		t.Errorf("refusal = %s", body)
	}
}
