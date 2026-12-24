package api

import (
	"os/exec"
	"strings"
	"testing"
)

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=u", "-c", "user.email=u@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newFolder(t *testing.T) string {
	dir := t.TempDir()
	gitAt(t, dir, "init", "-q", "-b", "main")
	gitAt(t, dir, "commit", "-q", "--allow-empty", "-m", "start")
	return dir
}

// F15, P1: a project added on the page has a branch for its finished work, or that work would lie on a side
// branch and nobody would know. AF makes the branch; main stays the owner's.
func TestANewProjectGetsABranchForFinishedWork(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	dir := newFolder(t)
	view := decode[map[string]any](t, e.ok("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": dir, "set_up": true}, 201))
	if view["release_branch"] != "dev" || view["base_branch"] != "dev" {
		t.Fatalf("branches = %v, %v, want dev", view["base_branch"], view["release_branch"])
	}
	if gitAt(t, dir, "rev-parse", "dev") != gitAt(t, dir, "rev-parse", "main") {
		t.Error("dev does not start where main is")
	}
	if gitAt(t, dir, "branch", "--show-current") != "main" {
		t.Error("the folder was switched to another branch")
	}

	e.ok("PUT", "/api/settings", map[string]any{"new_project_branch": "work"}, 200)
	dir = newFolder(t)
	gitAt(t, dir, "branch", "work")
	view = decode[map[string]any](t, e.ok("POST", "/api/projects", map[string]any{"slug": "q", "repo_path": dir, "set_up": true}, 201))
	if view["release_branch"] != "work" {
		t.Errorf("branch = %v, want the owner's setting", view["release_branch"])
	}
	e.field("PUT", "/api/settings", map[string]any{"new_project_branch": "main"}, "new_project_branch")
}

// A branch that is open in the folder cannot take finished work. That is said when the project is added, not
// when the build is done.
func TestAFolderWithTheWorkBranchOpenIsRefused(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	dir := newFolder(t)
	gitAt(t, dir, "switch", "-q", "-c", "dev")
	e.field("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": dir, "set_up": true}, "repo_path")
}
