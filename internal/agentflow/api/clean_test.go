package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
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

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCandidateCheckoutEndpoint(t *testing.T) {
	e := newEnv(t, envOpt{})
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(dir+"/README", []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "add", ".")
	gitCmd(t, dir, "commit", "-qm", "initial")
	head := gitCmd(t, dir, "rev-parse", "HEAD")

	e.ok("POST", "/api/projects", map[string]any{"slug": "p1", "repo_path": dir}, http.StatusCreated)
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))

	ctx := context.Background()
	if err := e.st.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, "test", "release.merged", "effort", itoa(ef.ID), map[string]any{
			"branch":    "release",
			"state":     "merged",
			"candidate": map[string]any{"base": head, "source": head, "commit": head},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	out := e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/candidate", nil, http.StatusOK)
	var res struct {
		Path          string `json:"path"`
		Commit        string `json:"commit"`
		ReadOnly      bool   `json:"read_only"`
		ReadOnlyState bool   `json:"read_only_state"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode candidate: %v", err)
	}
	if res.Path == "" {
		t.Fatalf("empty path: %s", out)
	}
	if !res.ReadOnly && !res.ReadOnlyState && res.State != "read-only" {
		t.Fatalf("read-only state missing: %s", out)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Fatalf("checkout path missing: %v", err)
	}
}

func TestCandidateCheckoutEndpointNotFound(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	e.ok("GET", "/api/projects/p1/efforts/999999/candidate", nil, http.StatusNotFound)
}

func TestCleanEndpointManualDeferredCleanup(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	e.ok("POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/abandon", nil, http.StatusOK)
	ctx := context.Background()
	if err := e.st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	e.ok("POST", "/api/efforts/"+itoa(ef.ID)+"/clean", nil, http.StatusOK)
	scriptPath := filepath.Join(e.dataDir, "cleanup-effort-"+itoa(ef.ID)+".sh")
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("manual clean did not produce plan script: %v", err)
	}
}
