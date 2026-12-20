package store

import (
	"context"
	"database/sql"
	"errors"
)

// SaveEffortCleanSummary inserts or replaces an effort's clean summary body.
func (s *Store) SaveEffortCleanSummary(ctx context.Context, effort int64, body []byte, updated int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO effort_clean_summaries (effort, body, updated) VALUES (?, ?, ?)
		ON CONFLICT(effort) DO UPDATE SET body=excluded.body, updated=excluded.updated`,
		effort, string(body), updated)
	return err
}

// GetEffortCleanSummary reads an effort's clean summary body, ErrNotFound when
// there is none.
func (s *Store) GetEffortCleanSummary(ctx context.Context, effort int64) ([]byte, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM effort_clean_summaries WHERE effort=?`, effort).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return []byte(body), nil
}
