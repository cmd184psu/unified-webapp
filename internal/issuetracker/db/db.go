package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"strconv"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Open opens (and creates if needed) the SQLite database at path using the
// pure-Go modernc.org/sqlite driver (no CGO) and applies the schema.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	d.SetMaxOpenConns(1) // sqlite: serialize writes, avoids "database is locked"
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	if _, err := d.Exec(schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := ensureTeamSkipWeekends(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate teams skip_weekends: %w", err)
	}
	if err := backfillIssueEvents(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("backfill issue events: %w", err)
	}
	return d, nil
}

// ensureTeamSkipWeekends adds the teams.skip_weekends column to old databases.
func ensureTeamSkipWeekends(d *sql.DB) error {
	rows, err := d.Query(`PRAGMA table_info(teams)`)
	if err != nil {
		return fmt.Errorf("read teams columns: %w", err)
	}
	hasColumn := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("scan teams columns: %w", err)
		}
		if name == "skip_weekends" {
			hasColumn = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read teams columns: %w", err)
	}
	rows.Close()
	if hasColumn {
		return nil
	}
	if _, err := d.Exec(`ALTER TABLE teams ADD COLUMN skip_weekends INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("add teams.skip_weekends: %w", err)
	}
	return nil
}

// backfillIssue records the fields of an issue that needs history filled in.
type backfillIssue struct {
	id        string
	state     string
	priority  int
	storyID   sql.NullString
	createdAt string
	updatedAt string
}

// backfillIssueEvents adds history rows for every issue that has none yet.
// It runs in one transaction, so a failure leaves the database unchanged.
func backfillIssueEvents(d *sql.DB) error {
	tx, err := d.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT i.id, i.state, i.priority, i.story_id, i.created_at, i.updated_at
		FROM issues i
		WHERE NOT EXISTS (SELECT 1 FROM issue_events e WHERE e.issue_id = i.id)
		ORDER BY i.id`)
	if err != nil {
		return fmt.Errorf("select issues without history: %w", err)
	}
	var issues []backfillIssue
	for rows.Next() {
		var issue backfillIssue
		if err := rows.Scan(&issue.id, &issue.state, &issue.priority, &issue.storyID, &issue.createdAt, &issue.updatedAt); err != nil {
			rows.Close()
			return fmt.Errorf("scan issue without history: %w", err)
		}
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read issues without history: %w", err)
	}
	rows.Close()

	stmt, err := tx.Prepare(`INSERT INTO issue_events
		(id, issue_id, at, kind, from_value, to_value, actor, approximate)
		VALUES (lower(hex(randomblob(12))), ?, ?, ?, ?, ?, '', 1)`)
	if err != nil {
		return fmt.Errorf("prepare event insert: %w", err)
	}
	defer stmt.Close()

	for _, issue := range issues {
		if err := backfillOneIssue(tx, stmt, issue); err != nil {
			return fmt.Errorf("issue %s: %w", issue.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// backfillOneIssue writes the initial history rows for one issue.
func backfillOneIssue(tx *sql.Tx, stmt *sql.Stmt, issue backfillIssue) error {
	if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "created", "", ""); err != nil {
		return err
	}
	if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "priority", "", strconv.Itoa(issue.priority)); err != nil {
		return err
	}
	if issue.state == "completed" || issue.state == "canceled" {
		if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "state", "", "backlog"); err != nil {
			return err
		}
		if err := insertBackfillEvent(stmt, issue.id, issue.updatedAt, "state", "backlog", issue.state); err != nil {
			return err
		}
	} else {
		if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "state", "", issue.state); err != nil {
			return err
		}
	}
	tags, err := issueTagIDs(tx, issue.id)
	if err != nil {
		return err
	}
	for _, tagID := range tags {
		if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "tag_add", "", tagID); err != nil {
			return err
		}
	}
	if issue.storyID.Valid {
		if err := insertBackfillEvent(stmt, issue.id, issue.createdAt, "story", "", issue.storyID.String); err != nil {
			return err
		}
	}
	return nil
}

// issueTagIDs returns the tag ids attached to an issue, sorted for stable rows.
func issueTagIDs(tx *sql.Tx, issueID string) ([]string, error) {
	rows, err := tx.Query(`SELECT tag_id FROM issue_tags WHERE issue_id = ? ORDER BY tag_id`, issueID)
	if err != nil {
		return nil, fmt.Errorf("select issue tags: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan issue tag: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read issue tags: %w", err)
	}
	return ids, nil
}

// insertBackfillEvent writes one approximate event with no actor.
func insertBackfillEvent(stmt *sql.Stmt, issueID, at, kind, fromValue, toValue string) error {
	if _, err := stmt.Exec(issueID, at, kind, fromValue, toValue); err != nil {
		return fmt.Errorf("insert %s event: %w", kind, err)
	}
	return nil
}
