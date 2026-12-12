package api

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// familyLabel returns the stored family label of one backend model, or "" when
// the model carries none.
func familyLabel(t *testing.T, e *env, backend, name string) string {
	t.Helper()
	b, err := e.st.GetBackend(context.Background(), backend)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range b.Models {
		if m.Model == name {
			return m.Family
		}
	}
	t.Fatalf("backend %q has no model %q", backend, name)
	return ""
}

// setFamilyLabel labels one backend model directly in the store.
func setFamilyLabel(t *testing.T, e *env, backend, name, family string) {
	t.Helper()
	b, err := e.st.GetBackend(context.Background(), backend)
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Models {
		if b.Models[i].Model == name {
			b.Models[i].Family = family
		}
	}
	if err := e.st.UpdateBackend(context.Background(), "t", b); err != nil {
		t.Fatal(err)
	}
}

func listFamilyNames(t *testing.T, e *env) []string {
	t.Helper()
	rows := decode[[]store.Family](t, e.ok("GET", "/api/families", nil, http.StatusOK))
	names := make([]string, 0, len(rows))
	for _, f := range rows {
		names = append(names, f.Name)
	}
	return names
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// TestFamiliesCRUD covers the family name routes. A name is only a name: a
// model's family is its label, else the model's own name.
func TestFamiliesCRUD(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/backends", backendReq("b1"), http.StatusCreated)

	// POST creates a trimmed, unique family.
	created := decode[store.Family](t, e.ok("POST", "/api/families", map[string]any{"name": "  custom  "}, http.StatusCreated))
	if created.Name != "custom" {
		t.Fatalf("created name = %q", created.Name)
	}
	if names := listFamilyNames(t, e); !containsName(names, "custom") {
		t.Fatalf("created family missing from list %v", names)
	}
	e.ok("POST", "/api/families", map[string]any{"name": "custom"}, http.StatusConflict)
	e.field("POST", "/api/families", map[string]any{"name": "   "}, "name")

	// An unlabeled model is its own family.
	fams, err := e.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := model.NewFamilies(fams).Of("b1", "m1"); got != "m1" {
		t.Fatalf("unlabeled model resolved to %q, want m1", got)
	}

	// PATCH renames and keeps the explicit labels.
	setFamilyLabel(t, e, "b1", "m1", "custom")
	renamed := decode[store.Family](t, e.ok("PATCH", "/api/families/custom", map[string]any{"name": "renamed"}, http.StatusOK))
	if renamed.Name != "renamed" {
		t.Fatalf("renamed = %q", renamed.Name)
	}
	if got := familyLabel(t, e, "b1", "m1"); got != "renamed" {
		t.Fatalf("label not followed: %q", got)
	}
	if names := listFamilyNames(t, e); !containsName(names, "renamed") || containsName(names, "custom") {
		t.Fatalf("rename not reflected in list %v", names)
	}
	fams, err = e.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resolve := model.NewFamilies(fams)
	if got := resolve.Of("b1", "m1"); got != "renamed" {
		t.Fatalf("label did not win: %q", got)
	}
	if got := resolve.Of("b1", "fresh-model"); got != "fresh-model" {
		t.Fatalf("unlabeled model resolved to %q, want fresh-model", got)
	}
	e.ok("PATCH", "/api/families/nope", map[string]any{"name": "x"}, http.StatusNotFound)
	e.field("PATCH", "/api/families/renamed", map[string]any{"name": "   "}, "name")

	// DELETE unknown -> 404.
	e.ok("DELETE", "/api/families/nope", nil, http.StatusNotFound)

	// DELETE in use asks first, then unlabels.
	e.ok("POST", "/api/families", map[string]any{"name": "inuse"}, http.StatusCreated)
	setFamilyLabel(t, e, "b1", "m2", "inuse")
	e.ok("DELETE", "/api/families/inuse", nil, http.StatusConflict)
	if got := familyLabel(t, e, "b1", "m2"); got != "inuse" {
		t.Fatalf("label changed on refused delete: %q", got)
	}
	e.ok("DELETE", "/api/families/inuse", map[string]any{"confirm": true}, http.StatusNoContent)
	if got := familyLabel(t, e, "b1", "m2"); got != "" {
		t.Fatalf("label not cleared: %q", got)
	}
	fams, err = e.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := model.NewFamilies(fams).Of("b1", "m2"); got != "m2" {
		t.Fatalf("cleared label resolved to %q, want m2", got)
	}

	// cleanup renamed family (unused) for completeness
	e.ok("DELETE", "/api/families/renamed", map[string]any{"confirm": true}, http.StatusNoContent)
}
