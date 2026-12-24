package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RestUsedUp is the reason of a rest that lasts until the account answers again.
const RestUsedUp = "used up"

// UsageLimit is one time an account said it was used up (R22). Times are unix ms; 0 is not known, or not
// yet. Tokens is what AF's own stages spent on it since CountedFrom, the last time it came back.
type UsageLimit struct {
	ID          int64  `json:"id"`
	Backend     string `json:"backend"`
	Model       string `json:"model"` // the model that was refused, asked again to see whether it is back
	Said        string `json:"said"`
	CountedFrom int64  `json:"counted_from"`
	Tokens      int64  `json:"tokens"`
	UsedUp      int64  `json:"used_up"`
	Resets      int64  `json:"resets"`
	Checked     int64  `json:"checked"`
	Back        int64  `json:"back"`
}

const usageLimitCols = `id, backend, model, said, counted_from, tokens, used_up, resets, checked, back`

// NoteUsedUp notes that an account is used up. While it still is, hearing so again updates the stated reset
// and the time of the last check only.
func (s *Store) NoteUsedUp(ctx context.Context, l UsageLimit, now time.Time) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error { return noteUsedUp(ctx, tx, l, now.UnixMilli()) })
}

func noteUsedUp(ctx context.Context, tx *sql.Tx, l UsageLimit, now int64) error {
	res, err := tx.ExecContext(ctx, `UPDATE usage_limits SET checked = ?, resets = CASE WHEN ? > 0 THEN ? ELSE resets END
		WHERE backend = ? AND back = 0`, now, l.Resets, l.Resets, l.Backend)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(back), 0) FROM usage_limits WHERE backend = ?`, l.Backend).Scan(&l.CountedFrom)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(tokens), 0) FROM stages WHERE backend = ? AND finished >= ?`, l.Backend, l.CountedFrom).Scan(&l.Tokens)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_limits (backend, model, said, counted_from, tokens, used_up, resets, checked) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Backend, l.Model, l.Said, l.CountedFrom, l.Tokens, now, l.Resets, now)
	return err
}

// EndUsageLimit notes that an account answered again and ends its rest. It reports whether it was used up.
func (s *Store) EndUsageLimit(ctx context.Context, backend string, now time.Time) (bool, error) {
	was := false
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE usage_limits SET back = ? WHERE backend = ? AND back = 0`, now.UnixMilli(), backend)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		was = true
		_, err = tx.ExecContext(ctx, `DELETE FROM model_rest WHERE backend = ? AND reason = ?`, backend, RestUsedUp)
		return err
	})
	return was, err
}

// OpenUsageLimits are the accounts that are used up now.
func (s *Store) OpenUsageLimits(ctx context.Context) ([]UsageLimit, error) {
	return s.usageLimits(ctx, `back = 0`)
}

// UsageLimits are all notes of one account, newest first.
func (s *Store) UsageLimits(ctx context.Context, backend string) ([]UsageLimit, error) {
	return s.usageLimits(ctx, `backend = ?`, backend)
}

func (s *Store) usageLimits(ctx context.Context, where string, args ...any) ([]UsageLimit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+usageLimitCols+` FROM usage_limits WHERE `+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageLimit{}
	for rows.Next() {
		var l UsageLimit
		if err := rows.Scan(&l.ID, &l.Backend, &l.Model, &l.Said, &l.CountedFrom, &l.Tokens, &l.UsedUp, &l.Resets, &l.Checked, &l.Back); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RecordStageSession keeps the id of the provider's session a stage ran in, so that a stage that was cut
// off can carry on in it (R15).
func (s *Store) RecordStageSession(ctx context.Context, stage int64, session string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE stages SET session = ? WHERE id = ?`, session, stage)
	return err
}

// StageSession is the session a stage ran in, "" when the runner gave none.
func (s *Store) StageSession(ctx context.Context, stage int64) (string, error) {
	var session string
	err := s.db.QueryRowContext(ctx, `SELECT session FROM stages WHERE id = ?`, stage).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return session, err
}
