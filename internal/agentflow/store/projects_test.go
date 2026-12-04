package store

import "testing"
import "strings"

func TestProjectSandboxNoneIsAccepted(t *testing.T) {
	for _, mode := range []string{"", "host", "docker", "none"} {
		p := Project{Slug: "p", RepoPath: "/r", ModelScope: "local", Sandbox: mode}
		if mode == "docker" {
			p.DockerImage = "golang:1"
		}
		if err := validateDocker(p); err != nil {
			t.Errorf("sandbox %q refused: %v", mode, err)
		}
	}
	if err := validateDocker(Project{Sandbox: "bogus"}); err == nil || !strings.Contains(err.Error(), "none") {
		t.Errorf("bogus mode: %v", err)
	}
}
