package api

import (
	"net/http"
	"testing"
)

// Rulings can be turned off, or pointed elsewhere, for one project without touching another.
func TestRulingsPerProject(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	e.addProject("p2")
	limits := func(slug string) LimitsView {
		return decode[LimitsView](t, e.ok("GET", "/api/projects/"+slug+"/limits", nil, http.StatusOK))
	}
	put := func(body map[string]any) {
		e.ok("PUT", "/api/projects/p1/limits", map[string]any{"limits": body}, http.StatusOK)
	}
	global := limits("p2").Effective["rulings_file"]
	if global == "" {
		t.Fatal("expected a global rulings file by default")
	}

	put(map[string]any{"rulings_file": "off", "rulings_file_area_map": "off"})
	if v := limits("p1"); v.Effective["rulings_file"] != "" || v.Limits["rulings_file"] != "off" {
		t.Fatalf("p1 after off = %+v", v)
	}
	if got := limits("p2").Effective["rulings_file"]; got != global {
		t.Fatalf("p2 changed to %q, want %q", got, global)
	}

	put(map[string]any{"rulings_file": "docs/OWN.md"})
	if got := limits("p1").Effective["rulings_file"]; got != "docs/OWN.md" {
		t.Fatalf("p1 own file = %q", got)
	}
	put(map[string]any{"rulings_file": ""})
	if got := limits("p1").Effective["rulings_file"]; got != global {
		t.Fatalf("blank should inherit, got %q", got)
	}
	e.field("PUT", "/api/projects/p1/limits", map[string]any{"limits": map[string]any{"rulings_file": "../x.md"}}, "limits.rulings_file")
}
