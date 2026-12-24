package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func readText(t *testing.T, s *Store, query string) string {
	t.Helper()
	var out sql.NullString
	if err := s.db.QueryRow(query).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out.String
}

// A database from before v0.1 keeps its work. The plan reviewer takes over the critic's list, the lists of
// roles that are gone go, and an effort that waited at a step that is gone can be planned again.
func TestMigration90(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")
	old, err := openWith(path, migrations[:89])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO backends (name, host, api_type, slots, created, updated) VALUES ('b', 'http://localhost:11434', 'ollama', 2, 1, 1)`,
		`INSERT INTO backend_models (backend, model) VALUES ('b', 'm')`,
		`INSERT INTO role_candidates (scope, project_id, role, position, backend, model) VALUES
			('global', '', 'planner', 0, 'b', 'm'), ('global', '', 'architect', 0, 'b', 'm'), ('global', '', 'critic', 0, 'b', 'm'),
			('global', '', 'compiler', 0, 'b', 'm'), ('global', '', 'critique', 0, 'b', 'm'), ('global', '', 'resolver', 0, 'b', 'm'),
			('global', '', 'reviewer', 0, 'b', 'm')`,
		`INSERT INTO projects (slug, repo_path, model_scope, created, updated) VALUES ('p', '/r', 'local', 1, 1)`,
		`INSERT INTO project_limits (project, key, value) VALUES ('p', 'resolver_mode', 'auto'), ('p', 'max_attempts', '4')`,
		`INSERT INTO efforts (project, title, status, created, updated) VALUES ('p', 'e', 'plan_ready', 1, 1)`,
		`INSERT INTO queues (effort, revision, hash, status) VALUES (1, 1, 'h', 'approved')`,
		`INSERT INTO tasks (queue, task_key, title, prompt, acceptance_json, files_touched_json) VALUES (1, 'T1', 't', 'p', '[]', '[]')`,
		`INSERT INTO attempts (task, n, kind, started) VALUES (1, 1, 'normal', 1)`,
		`INSERT INTO stages (attempt, role, backend, model, state, outcome, input_hash) VALUES (1, 'critique', 'b', 'm', 'done', 'pass', 'h1')`,
		`INSERT INTO infra_retries (task, stage, reason, at) VALUES (1, 1, 'r', 1)`,
	} {
		if _, err := old.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for query, want := range map[string]string{
		`SELECT group_concat(role) FROM (SELECT role FROM role_candidates ORDER BY role)`:                         "plan_reviewer,planner,reviewer",
		`SELECT group_concat(key) FROM project_limits`:                                                            "max_attempts",
		`SELECT count(*) FROM settings WHERE key IN ('resolver_mode', 'auto_budget', 'budget_raise_cap')`:         "0",
		`SELECT status FROM efforts`:                                                                              "draft",
		`SELECT role || ' ' || outcome || ' ' || input_hash FROM stages`:                                          "critique pass h1",
		`SELECT stage FROM infra_retries`:                                                                         "1",
		`SELECT count(*) FROM sqlite_master WHERE name LIKE 'idx_stages_%' OR name LIKE 'idx_peer_result_%stage'`: "5",
		`SELECT count(*) FROM sqlite_master WHERE type = 'trigger' AND name = 'peer_stage_owner'`:                 "1",
	} {
		if got := readText(t, s, query); got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
}
