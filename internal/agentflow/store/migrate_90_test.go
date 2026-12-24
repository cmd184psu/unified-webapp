package store

import (
	"path/filepath"
	"testing"
)

// A database from before v0.1 loses the candidate lists of the second review pass and nothing else.
func TestMigration90DropsTheSecondReviewPassCandidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")
	old, err := openWith(path, migrations[:89])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO backends (name, host, api_type, slots, created, updated) VALUES ('b', 'http://localhost:11434', 'ollama', 2, 1, 1)`,
		`INSERT INTO backend_models (backend, model) VALUES ('b', 'm')`,
		`INSERT INTO role_candidates (scope, project_id, role, position, backend, model) VALUES ('global', '', 'critique', 0, 'b', 'm')`,
		`INSERT INTO role_candidates (scope, project_id, role, position, backend, model) VALUES ('global', '', 'reviewer', 0, 'b', 'm')`,
	} {
		if _, err := old.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var roles string
	if err := s.db.QueryRow(`SELECT group_concat(role) FROM role_candidates`).Scan(&roles); err != nil || roles != "reviewer" {
		t.Fatalf("roles with candidates = %q (%v), want reviewer only", roles, err)
	}
}
