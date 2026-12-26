package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenMigratesOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open old db: %v", err)
	}
	oldStmts := []string{
		`CREATE TABLE teams (
			id          TEXT PRIMARY KEY,
			key         TEXT NOT NULL UNIQUE,
			name        TEXT NOT NULL,
			color       TEXT NOT NULL DEFAULT '#6e79d6',
			counter     INTEGER NOT NULL DEFAULT 0,
			created_at  TEXT NOT NULL DEFAULT (datetime('now'))
		)`,
		`INSERT INTO teams (id, key, name) VALUES ('team1', 'ENG', 'Engineering')`,
	}
	for _, stmt := range oldStmts {
		if _, err := old.Exec(stmt); err != nil {
			old.Close()
			t.Fatalf("old db exec %q: %v", stmt, err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatalf("close old db: %v", err)
	}

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer d.Close()

	rows, err := d.Query(`PRAGMA table_info(teams)`)
	if err != nil {
		t.Fatalf("pragma table_info(teams): %v", err)
	}
	hasSkipWeekends := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatalf("scan table_info(teams): %v", err)
		}
		if name == "skip_weekends" {
			hasSkipWeekends = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("read table_info(teams): %v", err)
	}
	rows.Close()
	if !hasSkipWeekends {
		t.Fatalf("teams table has no skip_weekends column after Open")
	}

	var skipWeekends int
	if err := d.QueryRow(`SELECT skip_weekends FROM teams WHERE id = 'team1'`).Scan(&skipWeekends); err != nil {
		t.Fatalf("select old team skip_weekends: %v", err)
	}
	if skipWeekends != 0 {
		t.Errorf("old team skip_weekends = %d, want 0", skipWeekends)
	}

	if _, err := d.Exec(`UPDATE teams SET skip_weekends = 1 WHERE id = 'team1'`); err != nil {
		t.Fatalf("update teams skip_weekends: %v", err)
	}

	if _, err := d.Exec(`INSERT INTO burndown_charts (name, team_id, start_date, due_date)
		VALUES ('Sprint', 'team1', '2026-01-01', '2026-01-15')`); err != nil {
		t.Fatalf("insert burndown_charts: %v", err)
	}
	var name string
	if err := d.QueryRow(`SELECT name FROM burndown_charts WHERE team_id = 'team1'`).Scan(&name); err != nil {
		t.Fatalf("select burndown_charts: %v", err)
	}
	if name != "Sprint" {
		t.Errorf("burndown_charts name = %q, want %q", name, "Sprint")
	}
}
