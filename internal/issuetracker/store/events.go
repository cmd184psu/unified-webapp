package store

import (
	"database/sql"
	"fmt"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

// insertIssueEvent records one issue change in the caller's transaction.
func insertIssueEvent(tx *sql.Tx, issueID, kind, fromValue, toValue, actorID string, approximate bool) error {
	approx := 0
	if approximate {
		approx = 1
	}
	_, err := tx.Exec(`INSERT INTO issue_events
		(id, issue_id, at, kind, from_value, to_value, actor, approximate)
		VALUES (?, ?, datetime('now'), ?, ?, ?, ?, ?)`,
		NewID(), issueID, kind, fromValue, toValue, actorID, approx)
	if err != nil {
		return fmt.Errorf("insert issue event: %w", err)
	}
	return nil
}

// ListIssueEvents returns the change history of an issue, oldest first.
func (s *Store) ListIssueEvents(issueID string) ([]models.IssueEvent, error) {
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, from_value, to_value, actor, approximate
		FROM issue_events WHERE issue_id = ? ORDER BY at ASC, rowid ASC`, issueID)
	if err != nil {
		return nil, fmt.Errorf("list issue events: %w", err)
	}
	defer rows.Close()
	out := []models.IssueEvent{}
	for rows.Next() {
		var e models.IssueEvent
		if err := rows.Scan(&e.ID, &e.IssueID, &e.At, &e.Kind,
			&e.FromValue, &e.ToValue, &e.Actor, &e.Approximate); err != nil {
			return nil, fmt.Errorf("scan issue event: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list issue events: %w", err)
	}
	return out, nil
}
