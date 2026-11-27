package api

import "testing"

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
