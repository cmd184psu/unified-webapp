package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// An FRD imported through the import route creates an effort with auto_start on.
func TestExportImportedFRDAutoStartOn(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	e.addProject("p2")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	e.ok("PUT", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/frd", frdBody, http.StatusOK)

	out := e.ok("GET", "/api/efforts/"+itoa(ef.ID)+"/frd/export", nil, http.StatusOK)
	imp := decode[EffortView](t, e.ok("POST", "/api/projects/p2/efforts/import", string(out), http.StatusCreated))
	if !imp.AutoStart {
		t.Fatalf("imported FRD auto_start = false, want true: %+v", imp)
	}
}

// applyEffortExport (bundle import) leaves auto_start off.
func TestExportApplyEffortExportAutoStartOff(t *testing.T) {
	f := newFlow(t, envOpt{})
	f.planAndCompile()

	var ex EffortExport
	if err := json.Unmarshal(f.ok("GET", "/api/efforts/"+itoa(f.effort)+"/export", nil, http.StatusOK), &ex); err != nil {
		t.Fatal(err)
	}
	f.ok("POST", "/api/projects", map[string]any{"slug": "p2", "repo_path": repo(t)}, http.StatusCreated)

	ef, err := f.api.applyEffortExport(context.Background(), "tester", "p2", ex, true)
	if err != nil {
		t.Fatal(err)
	}
	if ef.AutoStart {
		t.Fatalf("bundle-imported effort auto_start = true, want false: %+v", ef)
	}
	got, err := f.st.GetEffort(context.Background(), ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoStart {
		t.Fatalf("stored bundle-imported effort auto_start = true, want false: %+v", got)
	}
}
