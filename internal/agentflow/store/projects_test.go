package store

import (
	"path/filepath"
	"testing"
)

// TestMaxRunningDefault: an unset limit defaults to 2, and an explicit limit
// is stored as given.
func TestMaxRunningDefault(t *testing.T) {
	for _, c := range []struct {
		in, want int
	}{
		{-1, 2}, {0, 2}, {1, 1}, {2, 2}, {4, 4},
	} {
		if got := maxRunning(c.in); got != c.want {
			t.Fatalf("maxRunning(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

// TestNewProjectAllowsTwoRunningBuilds: a new project with no limit set stores
// the default of 2.
func TestNewProjectAllowsTwoRunningBuilds(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := Project{Slug: "defaultcap", RepoPath: mkRepo(t), ModelScope: "local"}
	if err := s.CreateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProject(ctx, "defaultcap")
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxRunningEfforts != 2 {
		t.Fatalf("MaxRunningEfforts = %d, want 2", got.MaxRunningEfforts)
	}
}
