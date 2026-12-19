package store

import (
	"context"
	"database/sql"
	"errors"
)

// JobRow is one a-la-carte job (engine/job.go). Body is the job's status as JSON; the columns
// are what the lists and the restart sweep need without decoding it.
type JobRow struct {
	ID       string
	State    string
	Started  int64
	Finished int64
	Body     []byte
}

// SaveJob inserts the job or replaces its row.
func (s *Store) SaveJob(ctx context.Context, j JobRow) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO jobs (id, state, started, finished, body) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET state=excluded.state, finished=excluded.finished, body=excluded.body`,
		j.ID, j.State, j.Started, j.Finished, string(j.Body))
	return err
}

// GetJobRow reads one job, ErrNotFound when there is none.
func (s *Store) GetJobRow(ctx context.Context, id string) (JobRow, error) {
	var j JobRow
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT id, state, started, finished, body FROM jobs WHERE id=?`, id).
		Scan(&j.ID, &j.State, &j.Started, &j.Finished, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return JobRow{}, ErrNotFound
	}
	j.Body = []byte(body)
	return j, err
}

// ListJobRows returns the newest jobs first, at most limit.
func (s *Store) ListJobRows(ctx context.Context, limit int) ([]JobRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, state, started, finished, body FROM jobs ORDER BY started DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		var j JobRow
		var body string
		if err := rows.Scan(&j.ID, &j.State, &j.Started, &j.Finished, &body); err != nil {
			return nil, err
		}
		j.Body = []byte(body)
		out = append(out, j)
	}
	return out, rows.Err()
}
