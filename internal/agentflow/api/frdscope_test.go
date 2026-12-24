package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

var scopeFeedback = []string{
	"make build",
	"go vet ./internal/agentflow/...",
	"go test -timeout 14m ./internal/agentflow/api/... ./internal/agentflow/coord/...",
}

func TestFRDScopeFlagsGoTestPackageOutsideFeedback(t *testing.T) {
	acs := []model.FRDAC{
		{ID: "AC1", Criterion: "go test ./internal/agentflow/api -run Foo passes"},
		{ID: "AC6", Criterion: "go test ./internal/agentflow/engine -run Release passes"},
	}
	got := frdScopeProblems(acs, scopeFeedback, "")
	if len(got) != 1 || !strings.HasPrefix(got[0], "AC6:") || !strings.Contains(got[0], "internal/agentflow/engine") {
		t.Fatalf("problems = %q, want one for AC6 naming the engine package", got)
	}
}

func TestFRDScopeFlagsTestFileFoundByTail(t *testing.T) {
	repo := t.TempDir()
	for _, f := range []string{"internal/agentflow/engine/release_test.go", "internal/agentflow/api/x_test.go"} {
		p := filepath.Join(repo, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	acs := []model.FRDAC{
		{ID: "AC1", Criterion: "TestA in engine/release_test.go passes"},
		{ID: "AC2", Criterion: "TestB in api/x_test.go passes"},
		{ID: "AC3", Criterion: "TestC in nowhere/missing_test.go passes"},
	}
	got := frdScopeProblems(acs, scopeFeedback, repo)
	if len(got) != 1 || !strings.HasPrefix(got[0], "AC1:") {
		t.Fatalf("problems = %q, want only AC1 (AC2 is covered, AC3 cannot be resolved)", got)
	}
}

func TestFRDScopeQuietWithoutComparableFeedback(t *testing.T) {
	acs := []model.FRDAC{{ID: "AC1", Criterion: "go test ./internal/agentflow/engine passes"}}
	if got := frdScopeProblems(acs, nil, ""); got != nil {
		t.Fatalf("no feedback commands: %q", got)
	}
	if got := frdScopeProblems(acs, []string{"make build"}, ""); got != nil {
		t.Fatalf("no go test command: %q", got)
	}
	if got := frdScopeProblems(acs, []string{"go test ./..."}, ""); got != nil {
		t.Fatalf("./... covers everything: %q", got)
	}
}

func TestImportRefusesFRDWhoseTestsTheVerifierNeverRuns(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/projects", map[string]any{
		"slug": "scoped", "repo_path": repo(t),
		"feedback_cmds": scopeFeedback,
	}, http.StatusCreated)
	var doc map[string]any
	if err := json.Unmarshal([]byte(richFRD), &doc); err != nil {
		t.Fatal(err)
	}
	acs := doc["acceptance_criteria"].([]any)
	acs[0].(map[string]any)["criterion"] = "go test ./internal/agentflow/engine -run Release passes"
	bad, _ := json.Marshal(doc)
	e.field("POST", "/api/projects/scoped/efforts/import", string(bad), "acceptance_criteria")
	acs[0].(map[string]any)["criterion"] = "go test ./internal/agentflow/api -run Foo passes"
	good, _ := json.Marshal(doc)
	e.ok("POST", "/api/projects/scoped/efforts/import", string(good), http.StatusCreated)
}
