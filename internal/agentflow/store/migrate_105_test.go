package store

import (
	"path/filepath"
	"testing"
)

// The kinds of tasks that are there stay, the new ones are taken, and anything else is still refused.
func TestTasksCanBePartOfABuildWithOneBranch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kinds.db")
	old, err := openWith(path, migrations[:104])
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.db.Exec(`PRAGMA foreign_keys = OFF;
		INSERT INTO tasks (queue, task_key, title, prompt, acceptance_json, files_touched_json, cluster, part) VALUES (1, 'T1', 't', 'p', '[]', '[]', 'ab', 'close')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := openWith(path, migrations)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s.Close()
	var part string
	if err := s.db.QueryRow(`SELECT part FROM tasks WHERE task_key = 'T1'`).Scan(&part); err != nil || part != "close" {
		t.Fatalf("part %q, %v", part, err)
	}
	for kind, ok := range map[string]bool{"write": true, "mend": true, "check": true, "other": false} {
		if _, err := s.db.Exec(`UPDATE tasks SET part = ?`, kind); (err == nil) != ok {
			t.Errorf("%s: %v", kind, err)
		}
	}
	var triggers int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name = 'peer_task_readonly'`).Scan(&triggers); err != nil || triggers != 1 {
		t.Errorf("%d triggers, %v", triggers, err)
	}
}
