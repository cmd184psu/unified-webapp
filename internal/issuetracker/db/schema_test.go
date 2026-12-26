package db

import (
	"path/filepath"
	"testing"
)

func TestIssueEventsTableHasColumnsAndCascade(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "issues.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	rows, err := d.Query(`PRAGMA table_info(issue_events)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()

	got := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		got[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info rows: %v", err)
	}

	want := []string{"id", "issue_id", "at", "kind", "from_value", "to_value", "actor", "approximate"}
	for _, name := range want {
		if !got[name] {
			t.Errorf("issue_events missing column %q", name)
		}
	}

	if _, err := d.Exec(`INSERT INTO teams (id, key, name) VALUES ('t1', 'ENG', 'Engineering')`); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO issues (id, team_id, number, title) VALUES ('i1', 't1', 1, 'First issue')`); err != nil {
		t.Fatalf("insert issue: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO issue_events (id, issue_id, kind, to_value) VALUES ('e1', 'i1', 'created', '1')`); err != nil {
		t.Fatalf("insert issue_event: %v", err)
	}
	if _, err := d.Exec(`DELETE FROM issues WHERE id = 'i1'`); err != nil {
		t.Fatalf("delete issue: %v", err)
	}

	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM issue_events WHERE issue_id = 'i1'`).Scan(&count); err != nil {
		t.Fatalf("count issue_events: %v", err)
	}
	if count != 0 {
		t.Errorf("issue_events row count after deleting issue = %d, want 0", count)
	}
}
