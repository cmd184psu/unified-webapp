package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Event is one audit row: who (actor) did what (action) to which subject.
type Event struct {
	ID          int64
	TS          time.Time
	Actor       string
	Action      string
	SubjectType string
	SubjectID   string
	DetailJSON  string
}

// AppendEvent writes an audit row inside the caller's transaction, so the
// event commits or rolls back with the state change it records. detail is
// marshalled to JSON (nil becomes "{}"). actor, action and subject_type are
// required.
func AppendEvent(tx *sql.Tx, actor, action, subjectType, subjectID string, detail any) (int64, error) {
	switch {
	case actor == "":
		return 0, Invalid("actor", "required")
	case action == "":
		return 0, Invalid("action", "required")
	case subjectType == "":
		return 0, Invalid("subject_type", "required")
	}
	detailJSON := "{}"
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return 0, Invalid("detail", fmt.Sprintf("not JSON-encodable: %v", err))
		}
		detailJSON = string(b)
	}
	res, err := tx.Exec(`
		INSERT INTO events (ts, actor, action, subject_type, subject_id, detail_json)
		VALUES (?, ?, ?, ?, ?, ?)`,
		time.Now().UnixMilli(), actor, action, subjectType, subjectID, detailJSON)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListEvents returns events oldest first. A non-empty subjectType filters on
// it (and on subjectID too when that is non-empty); limit <= 0 means 100.
func (s *Store) ListEvents(ctx context.Context, subjectType, subjectID string, limit int) ([]Event, error) {
	return s.listEvents(ctx, subjectType, subjectID, limit, false)
}

// ListLatestEvents returns the newest matching audit records, newest first.
func (s *Store) ListLatestEvents(ctx context.Context, subjectType, subjectID string, limit int) ([]Event, error) {
	return s.listEvents(ctx, subjectType, subjectID, limit, true)
}

func (s *Store) listEvents(ctx context.Context, subjectType, subjectID string, limit int, latest bool) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT id, ts, actor, action, subject_type, subject_id, detail_json FROM events`
	var args []any
	if subjectType != "" {
		q += ` WHERE subject_type = ?`
		args = append(args, subjectType)
		if subjectID != "" {
			q += ` AND subject_id = ?`
			args = append(args, subjectID)
		}
	}
	if latest {
		q += ` ORDER BY id DESC LIMIT ?`
	} else {
		q += ` ORDER BY id ASC LIMIT ?`
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var ts int64
		if err := rows.Scan(&e.ID, &ts, &e.Actor, &e.Action, &e.SubjectType, &e.SubjectID, &e.DetailJSON); err != nil {
			return nil, err
		}
		e.TS = time.UnixMilli(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// LatestEffortEvent returns the newest matching event, or a zero event.
func (s *Store) LatestEffortEvent(ctx context.Context, effort int64, action string) (Event, error) {
	return s.latestEffortEvent(ctx, effort, "action = ?", action)
}

// LatestReleaseEvent reads the latest release milestone, optionally by action.
func (s *Store) LatestReleaseEvent(ctx context.Context, effort int64, action string) (Event, error) {
	if action != "" {
		return s.LatestEffortEvent(ctx, effort, action)
	}
	return s.latestEffortEvent(ctx, effort, "action IN ('release.prepared', 'release.verifying', 'release.reviewing', 'release.blocked', 'release.merged', 'release.resumed')")
}

// LatestRunStart is the last time a build was started, or an Event without an id when it never was. A start is
// recorded on the project, with the effort in its detail.
func (s *Store) LatestRunStart(ctx context.Context, project string, effort int64) (Event, error) {
	var ev Event
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT id, ts, actor, action, subject_type, subject_id, detail_json
		FROM events WHERE subject_type = 'project' AND subject_id = ? AND action = 'run.start'
		AND json_extract(detail_json, '$.effort') = ? ORDER BY id DESC LIMIT 1`, project, effort).
		Scan(&ev.ID, &ts, &ev.Actor, &ev.Action, &ev.SubjectType, &ev.SubjectID, &ev.DetailJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, nil
	}
	ev.TS = time.UnixMilli(ts)
	return ev, err
}

func (s *Store) latestEffortEvent(ctx context.Context, effort int64, actionFilter string, args ...any) (Event, error) {
	var ev Event
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT id, ts, actor, action, subject_type, subject_id, detail_json
		FROM events WHERE subject_type = 'effort' AND subject_id = ? AND `+actionFilter+`
		ORDER BY id DESC LIMIT 1`, append([]any{fmt.Sprint(effort)}, args...)...).
		Scan(&ev.ID, &ts, &ev.Actor, &ev.Action, &ev.SubjectType, &ev.SubjectID, &ev.DetailJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, nil
	}
	ev.TS = time.UnixMilli(ts)
	return ev, err
}
