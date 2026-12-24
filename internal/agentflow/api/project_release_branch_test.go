package api

import (
	"database/sql"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestProjectReleaseBranchConfig(t *testing.T) {
	e := newEnv(t, envOpt{})
	project := "/api/projects/p"
	assertBranch := func(body []byte, want string) {
		t.Helper()
		view := decode[map[string]any](t, body)
		if got := view["release_branch"]; got != want {
			t.Fatalf("release_branch = %v, want %q", got, want)
		}
	}
	dir := repo(t)
	e.field("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": dir, "release_branch": "-bad"}, "release_branch")
	assertBranch(e.ok("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": dir, "release_branch": "release/test"}, 201), "release/test")
	assertBranch(e.ok("PATCH", project, `{"release_branch":"release/next"}`, 200), "release/next")
	assertBranch(e.ok("PATCH", project, `{"base_branch":"main"}`, 200), "release/next")
	e.field("PATCH", project, `{"release_branch":"-bad"}`, "release_branch")
	e.field("PATCH", project, `{"release_branch":"main"}`, "release_branch")
	assertBranch(e.ok("GET", project, nil, 200), "release/next")
	assertBranch(e.ok("PATCH", project, `{"release_branch":""}`, 200), "")
}

func TestActiveProjectReleaseReceipt(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": repo(t), "release_branch": "release/test"}, 201)
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p/efforts", map[string]any{"title": "feature"}, 201))
	err := e.st.WithTx(t.Context(), func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, "engine", "release.blocked", "effort", itoa(ef.ID), map[string]string{"branch": "release/test", "reason": "branch moved"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	views := decode[[]ProjectView](t, e.ok("GET", "/api/projects", nil, 200))
	if len(views) != 1 || views[0].Effort == nil || views[0].Effort.ID != ef.ID {
		t.Fatal("missing active effort")
	}
	r := views[0].Effort.Release
	if r == nil || r.State != "blocked" || r.Branch != "release/test" || r.Reason != "branch moved" {
		t.Fatalf("receipt = %+v", r)
	}
}
