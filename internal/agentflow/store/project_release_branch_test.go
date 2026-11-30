package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestReleaseBranchDefaultsEmptyAfterUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	var before []migration
	for _, m := range migrations {
		if m.version < 60 {
			before = append(before, m)
		}
	}
	old, err := openWith(path, before)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.db.Exec(`INSERT INTO projects(slug,repo_path,model_scope,base_branch,created,updated) VALUES('before','/repo','local','old-base',1,1)`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	project, err := s.GetProject(context.Background(), "before")
	if err != nil {
		t.Fatal(err)
	}
	if project.ReleaseBranch != "" || project.BaseBranch != "old-base" {
		t.Fatalf("migrated release branch %q, base branch %q", project.ReleaseBranch, project.BaseBranch)
	}
}
