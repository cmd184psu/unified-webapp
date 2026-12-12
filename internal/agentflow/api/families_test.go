package api

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// familyNames returns the names the GET /api/families route lists.
func familyNames(t *testing.T, e *env) []string {
	t.Helper()
	rows := decode[[]store.Family](t, e.ok("GET", "/api/families", nil, http.StatusOK))
	names := make([]string, 0, len(rows))
	for _, f := range rows {
		names = append(names, f.Name)
	}
	return names
}

func hasFamilyName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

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

func TestFamiliesList(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/families", map[string]any{"name": "listed"}, http.StatusCreated)
	if names := familyNames(t, e); !hasFamilyName(names, "listed") {
		t.Fatalf("list %v is missing listed", names)
	}
}

func TestFamiliesCreate(t *testing.T) {
	e := newEnv(t, envOpt{})

	created := decode[store.Family](t, e.ok("POST", "/api/families", map[string]any{"name": "  custom  "}, http.StatusCreated))
	if created.Name != "custom" {
		t.Fatalf("created name = %q", created.Name)
	}
	e.ok("POST", "/api/families", map[string]any{"name": "custom"}, http.StatusConflict)
	e.field("POST", "/api/families", map[string]any{"name": "   "}, "name")

	// name is the only accepted field; a second name is a defect.
	e.field("POST", "/api/families", map[string]any{"family": "custom"}, "family")
	e.field("POST", "/api/families", map[string]any{"name": "custom", "old": "x"}, "old")
}

func TestFamiliesRename(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/backends", backendReq("b1"), http.StatusCreated)
	e.ok("POST", "/api/families", map[string]any{"name": "custom"}, http.StatusCreated)
	setFamilyLabel(t, e, "b1", "m1", "custom")

	renamed := decode[store.Family](t, e.ok("PATCH", "/api/families", map[string]any{"old": "custom", "new": "renamed"}, http.StatusOK))
	if renamed.Name != "renamed" {
		t.Fatalf("renamed = %q", renamed.Name)
	}
	if got := familyLabel(t, e, "b1", "m1"); got != "renamed" {
		t.Fatalf("label not followed: %q", got)
	}
	names := familyNames(t, e)
	if !hasFamilyName(names, "renamed") || hasFamilyName(names, "custom") {
		t.Fatalf("rename not reflected in list %v", names)
	}

	e.ok("PATCH", "/api/families", map[string]any{"old": "nope", "new": "x"}, http.StatusNotFound)
	e.field("PATCH", "/api/families", map[string]any{"old": "renamed", "new": "   "}, "name")

	// old and new are the only accepted fields; the old path/body shapes are gone.
	e.field("PATCH", "/api/families", map[string]any{"name": "renamed"}, "name")
	e.field("PATCH", "/api/families", map[string]any{"old": "renamed", "new": "x", "from": "renamed"}, "from")
}

func TestFamiliesDelete(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/backends", backendReq("b1"), http.StatusCreated)
	e.ok("POST", "/api/families", map[string]any{"name": "inuse"}, http.StatusCreated)
	setFamilyLabel(t, e, "b1", "m2", "inuse")

	// In use asks first, leaving the label alone.
	e.ok("DELETE", "/api/families", map[string]any{"name": "inuse"}, http.StatusConflict)
	if got := familyLabel(t, e, "b1", "m2"); got != "inuse" {
		t.Fatalf("label changed on refused delete: %q", got)
	}
	e.ok("DELETE", "/api/families", map[string]any{"name": "inuse", "confirm": true}, http.StatusNoContent)
	if got := familyLabel(t, e, "b1", "m2"); got != "" {
		t.Fatalf("label not cleared: %q", got)
	}

	e.ok("DELETE", "/api/families", map[string]any{"name": "inuse"}, http.StatusNotFound)

	// name and confirm are the only accepted fields.
	e.field("DELETE", "/api/families", map[string]any{"name": "x", "confirmed": true}, "confirmed")
	e.field("DELETE", "/api/families", map[string]any{"confirmed": true}, "confirmed")
}
