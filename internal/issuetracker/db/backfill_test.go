package db

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

type eventRow struct {
	At          string
	Kind        string
	FromValue   string
	ToValue     string
	Actor       string
	Approximate int
}

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	return d
}

func insertBackfillFixture(t *testing.T, d *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO teams (id, key, name) VALUES ('team1', 'ENG', 'Engineering')`,
		`INSERT INTO stories (id, team_id, number, title) VALUES ('story1', 'team1', 1, 'Story')`,
		`INSERT INTO tags (id, name) VALUES ('tag1', 'one')`,
		`INSERT INTO tags (id, name) VALUES ('tag2', 'two')`,
		`INSERT INTO issues (id, team_id, story_id, number, title, state, priority, created_at, updated_at)
		 VALUES ('issue_backlog', 'team1', 'story1', 1, 'Backlog issue', 'backlog', 2, '2025-01-01 10:00:00', '2025-01-02 10:00:00')`,
		`INSERT INTO issue_tags (issue_id, tag_id) VALUES ('issue_backlog', 'tag1')`,
		`INSERT INTO issue_tags (issue_id, tag_id) VALUES ('issue_backlog', 'tag2')`,
		`INSERT INTO issues (id, team_id, number, title, state, priority, created_at, updated_at)
		 VALUES ('issue_done', 'team1', 2, 'Completed issue', 'completed', 0, '2025-01-03 09:00:00', '2025-01-04 09:00:00')`,
	}
	for _, stmt := range stmts {
		if _, err := d.Exec(stmt); err != nil {
			t.Fatalf("fixture exec %q: %v", stmt, err)
		}
	}
}

func readEvents(t *testing.T, d *sql.DB, issueID string) []eventRow {
	t.Helper()
	rows, err := d.Query(`SELECT at, kind, from_value, to_value, actor, approximate
		FROM issue_events WHERE issue_id = ?
		ORDER BY at, kind, to_value`, issueID)
	if err != nil {
		t.Fatalf("select events for %s: %v", issueID, err)
	}
	defer rows.Close()
	var out []eventRow
	for rows.Next() {
		var e eventRow
		if err := rows.Scan(&e.At, &e.Kind, &e.FromValue, &e.ToValue, &e.Actor, &e.Approximate); err != nil {
			t.Fatalf("scan event for %s: %v", issueID, err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read events for %s: %v", issueID, err)
	}
	return out
}

func TestBackfillIssueEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issues.db")
	first := openTestDB(t, path)
	insertBackfillFixture(t, first)
	if err := first.Close(); err != nil {
		t.Fatalf("close first open: %v", err)
	}

	second := openTestDB(t, path)
	defer second.Close()

	backlogAt := "2025-01-01 10:00:00"
	wantBacklog := []eventRow{
		{At: backlogAt, Kind: "created", FromValue: "", ToValue: "", Actor: "", Approximate: 1},
		{At: backlogAt, Kind: "priority", FromValue: "", ToValue: "2", Actor: "", Approximate: 1},
		{At: backlogAt, Kind: "state", FromValue: "", ToValue: "backlog", Actor: "", Approximate: 1},
		{At: backlogAt, Kind: "story", FromValue: "", ToValue: "story1", Actor: "", Approximate: 1},
		{At: backlogAt, Kind: "tag_add", FromValue: "", ToValue: "tag1", Actor: "", Approximate: 1},
		{At: backlogAt, Kind: "tag_add", FromValue: "", ToValue: "tag2", Actor: "", Approximate: 1},
	}
	if got := readEvents(t, second, "issue_backlog"); !reflect.DeepEqual(got, wantBacklog) {
		t.Errorf("backlog issue events = %+v, want %+v", got, wantBacklog)
	}

	doneCreatedAt := "2025-01-03 09:00:00"
	doneUpdatedAt := "2025-01-04 09:00:00"
	wantDone := []eventRow{
		{At: doneCreatedAt, Kind: "created", FromValue: "", ToValue: "", Actor: "", Approximate: 1},
		{At: doneCreatedAt, Kind: "priority", FromValue: "", ToValue: "0", Actor: "", Approximate: 1},
		{At: doneCreatedAt, Kind: "state", FromValue: "", ToValue: "backlog", Actor: "", Approximate: 1},
		{At: doneUpdatedAt, Kind: "state", FromValue: "backlog", ToValue: "completed", Actor: "", Approximate: 1},
	}
	if got := readEvents(t, second, "issue_done"); !reflect.DeepEqual(got, wantDone) {
		t.Errorf("completed issue events = %+v, want %+v", got, wantDone)
	}

	var badIDs int
	if err := second.QueryRow(`SELECT COUNT(*) FROM issue_events
		WHERE length(id) != 24 OR id GLOB '*[^0-9a-f]*'`).Scan(&badIDs); err != nil {
		t.Fatalf("count bad event ids: %v", err)
	}
	if badIDs != 0 {
		t.Errorf("found %d event ids not matching 24 lowercase hex chars", badIDs)
	}
}

func TestBackfillSecondOpenAddsNoEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issues.db")
	first := openTestDB(t, path)
	insertBackfillFixture(t, first)
	if err := first.Close(); err != nil {
		t.Fatalf("close first open: %v", err)
	}

	second := openTestDB(t, path)
	var countAfterBackfill int
	if err := second.QueryRow(`SELECT COUNT(*) FROM issue_events`).Scan(&countAfterBackfill); err != nil {
		t.Fatalf("count events after backfill: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second open: %v", err)
	}
	if countAfterBackfill == 0 {
		t.Fatal("first reopen added no events")
	}

	third := openTestDB(t, path)
	defer third.Close()
	var countAfterThirdOpen int
	if err := third.QueryRow(`SELECT COUNT(*) FROM issue_events`).Scan(&countAfterThirdOpen); err != nil {
		t.Fatalf("count events after third open: %v", err)
	}
	if countAfterThirdOpen != countAfterBackfill {
		t.Errorf("issue_events count after third open = %d, want %d", countAfterThirdOpen, countAfterBackfill)
	}
}
