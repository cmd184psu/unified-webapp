package api

import (
	"context"
	"net/http"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestFamiliesCRUD(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/backends", backendReq("b1"), http.StatusCreated)

	// GET returns the seeded list.
	list := decode[[]store.Family](t, e.ok("GET", "/api/families", nil, http.StatusOK))
	if len(list) == 0 {
		t.Fatal("expected seeded families")
	}

	// POST creates a trimmed, unique family.
	created := decode[store.Family](t, e.ok("POST", "/api/families", map[string]any{"name": "  custom  "}, http.StatusCreated))
	if created.Name != "custom" {
		t.Fatalf("created name = %q", created.Name)
	}
	e.ok("POST", "/api/families", map[string]any{"name": "custom"}, http.StatusConflict)
	e.field("POST", "/api/families", map[string]any{"name": "   "}, "name")

	// PATCH renames and keeps the labels.
	b, err := e.st.GetBackend(context.Background(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Models {
		if b.Models[i].Model == "m1" {
			b.Models[i].Family = "custom"
		}
	}
	if err := e.st.UpdateBackend(context.Background(), "t", b); err != nil {
		t.Fatal(err)
	}
	renamed := decode[store.Family](t, e.ok("PATCH", "/api/families/custom", map[string]any{"name": "renamed"}, http.StatusOK))
	if renamed.Name != "renamed" {
		t.Fatalf("renamed = %q", renamed.Name)
	}
	b, err = e.st.GetBackend(context.Background(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	fam := ""
	for _, m := range b.Models {
		if m.Model == "m1" {
			fam = m.Family
		}
	}
	if fam != "renamed" {
		t.Fatalf("label not followed: %q", fam)
	}
	e.ok("PATCH", "/api/families/nope", map[string]any{"name": "x"}, http.StatusNotFound)
	e.field("PATCH", "/api/families/renamed", map[string]any{"name": "   "}, "name")

	// DELETE unknown -> 404.
	e.ok("DELETE", "/api/families/nope", nil, http.StatusNotFound)

	// DELETE in use asks first, then unlabels.
	e.ok("POST", "/api/families", map[string]any{"name": "inuse"}, http.StatusCreated)
	b2, err := e.st.GetBackend(context.Background(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range b2.Models {
		if b2.Models[i].Model == "m2" {
			b2.Models[i].Family = "inuse"
		}
	}
	if err := e.st.UpdateBackend(context.Background(), "t", b2); err != nil {
		t.Fatal(err)
	}
	e.ok("DELETE", "/api/families/inuse", nil, http.StatusConflict)
	b3, _ := e.st.GetBackend(context.Background(), "b1")
	fam2 := ""
	for _, m := range b3.Models {
		if m.Model == "m2" {
			fam2 = m.Family
		}
	}
	if fam2 != "inuse" {
		t.Fatalf("label changed on refused delete: %q", fam2)
	}
	e.ok("DELETE", "/api/families/inuse", map[string]any{"confirm": true}, http.StatusNoContent)
	b4, _ := e.st.GetBackend(context.Background(), "b1")
	fam3 := ""
	for _, m := range b4.Models {
		if m.Model == "m2" {
			fam3 = m.Family
		}
	}
	if fam3 != "" {
		t.Fatalf("label not cleared: %q", fam3)
	}

	// cleanup renamed family (unused) for completeness
	e.ok("DELETE", "/api/families/renamed", map[string]any{"confirm": true}, http.StatusNoContent)
}
