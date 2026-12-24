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

func TestAProjectHasItsOwnChoiceOfModels(t *testing.T) {
	f := homesFlow(t)
	f.ok("PUT", "/api/roles/worker", map[string]any{"sources": []string{store.SeatPool}}, http.StatusOK)
	path := "/api/projects/p1/roles"
	if worker := roleOf(t, decode[RolesView](t, f.ok("GET", path, nil, http.StatusOK)), "worker"); worker.Own || worker.Sources[0].Name != store.SeatPool {
		t.Errorf("worker = %+v, want the general choice", worker)
	}
	view := decode[RolesView](t, f.ok("PUT", path+"/worker", map[string]any{"sources": []string{"m2"}}, http.StatusOK))
	if worker := roleOf(t, view, "worker"); !worker.Own || len(worker.Sources) != 1 || worker.Sources[0].Name != "m2" {
		t.Errorf("worker = %+v, want its own choice, m2", worker)
	}
	if worker := roleOf(t, decode[RolesView](t, f.ok("GET", "/api/roles", nil, http.StatusOK)), "worker"); worker.Sources[0].Name != store.SeatPool {
		t.Errorf("the general choice changed too: %+v", worker)
	}
	if worker := roleOf(t, decode[RolesView](t, f.ok("DELETE", path+"/worker", nil, http.StatusOK)), "worker"); worker.Own {
		t.Errorf("worker = %+v, want the general choice again", worker)
	}
	f.ok("GET", "/api/projects/nobody/roles", nil, http.StatusNotFound)
}

func TestPaidModelsAreOfferedAsPaid(t *testing.T) {
	f := newFlow(t, envOpt{widthZero: true})
	f.ok("POST", "/api/backends", map[string]any{"name": "shop", "host": "https://api.example.com", "api_type": "openai_compatible", "slots": 1, "paid": true, "models": []map[string]any{{"model": "big"}}}, http.StatusCreated)
	view := decode[RolesView](t, f.ok("PUT", "/api/roles/worker", map[string]any{"sources": []string{"m2", "big" + store.PaidSuffix}}, http.StatusOK))
	worker := roleOf(t, view, "worker")
	if len(worker.Sources) != 2 || worker.Sources[0].Paid || !worker.Sources[1].Paid {
		t.Errorf("worker = %+v, want m2 and then a paid model", worker)
	}
	f.ok("PUT", "/api/roles/worker", map[string]any{"sources": []string{"big"}}, http.StatusBadRequest)
}

// The built-in coordinator needs a model only while it is switched on.
func TestTheCoordinatorsJobShowsWhileItIsOn(t *testing.T) {
	f := newFlow(t, envOpt{widthZero: true})
	for minutes, want := range map[string]bool{"0": false, "60": true} {
		f.ok("PUT", "/api/settings", map[string]any{"coordinator_check_minutes": minutes}, http.StatusOK)
		found := false
		for _, r := range decode[RolesView](t, f.ok("GET", "/api/roles", nil, http.StatusOK)).Roles {
			found = found || r.Role == "coordinator"
		}
		if found != want {
			t.Errorf("checks every %s minutes: coordinator shown = %v, want %v", minutes, found, want)
		}
	}
}
