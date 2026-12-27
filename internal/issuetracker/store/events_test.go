package store

import (
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
)

func TestListIssueEventsReturnsInsertedEvents(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	teamID := NewID()
	if _, err := database.Exec(`INSERT INTO teams (id, key, name) VALUES (?, ?, ?)`,
		teamID, "ENG", "Engineering"); err != nil {
		t.Fatal(err)
	}
	issueID := NewID()
	if _, err := database.Exec(`INSERT INTO issues (id, team_id, number, title) VALUES (?, ?, ?, ?)`,
		issueID, teamID, 1, "A test issue"); err != nil {
		t.Fatal(err)
	}

	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := insertIssueEvent(tx, issueID, "state", "backlog", "in_progress", "user-1", false); err != nil {
		t.Fatal(err)
	}
	if err := insertIssueEvent(tx, issueID, "priority", "0", "2", "user-2", true); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	st := New(database)
	events, err := st.ListIssueEvents(issueID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}

	state := events[0]
	if state.ID == "" {
		t.Error("state event id is empty")
	}
	if state.IssueID != issueID || state.Kind != "state" ||
		state.FromValue != "backlog" || state.ToValue != "in_progress" ||
		state.Actor != "user-1" || state.Approximate {
		t.Errorf("state event = %+v", state)
	}
	if state.At == "" {
		t.Error("state event at is empty")
	}

	priority := events[1]
	if priority.ID == "" || priority.ID == state.ID {
		t.Errorf("priority event id = %q, want a distinct non-empty id", priority.ID)
	}
	if priority.IssueID != issueID || priority.Kind != "priority" ||
		priority.FromValue != "0" || priority.ToValue != "2" ||
		priority.Actor != "user-2" || !priority.Approximate {
		t.Errorf("priority event = %+v", priority)
	}
	if priority.At == "" {
		t.Error("priority event at is empty")
	}
}
