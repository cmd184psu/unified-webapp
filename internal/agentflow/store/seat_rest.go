package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SeatRests lists every seat with a rest row, resting now or not.
func (s *Store) SeatRests(ctx context.Context) ([]SeatRest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT backend, model, until, strike, since, reason FROM seat_rest ORDER BY until DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeatRest
	for rows.Next() {
		var r SeatRest
		if err := rows.Scan(&r.Backend, &r.Model, &r.Until, &r.Strike, &r.Since, &r.Reason); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if out == nil {
		out = []SeatRest{}
	}
	return out, rows.Err()
}

// ClearSeatRest ends a seat's rest and its strike; it reports whether there was one.
func (s *Store) ClearSeatRest(ctx context.Context, backend, model string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM seat_rest WHERE backend = ? AND model = ?`, backend, model)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ClearInUseSeatRest ends a seat's rest only when it was recorded because the
// seat was in use elsewhere: it deletes seat_rest rows whose reason starts
// with "in use". It reports whether such a row existed.
func (s *Store) ClearInUseSeatRest(ctx context.Context, backend, model string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM seat_rest WHERE backend = ? AND model = ? AND reason LIKE 'in use%'`, backend, model)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RestSeat rests a seat (backend/model). It accepts, after ctx, backend, model and
// an optional reason, then any of: a strike count (int), base/max durations
// (time.Duration), a "now" time (time.Time) and an explicit "until" time
// (time.Time). A streak from a previous calendar day (before midnight local)
// starts over. With no durations or explicit until, the rest runs to midnight
// local of the following day.
func (s *Store) RestSeat(ctx context.Context, args ...any) (SeatRest, error) {
	// Parse positional arguments.
	if len(args) < 2 {
		return SeatRest{}, Invalid("seat_rest", "backend and model are required")
	}
	backend, ok := args[0].(string)
	if !ok {
		return SeatRest{}, Invalid("seat_rest", "backend must be a string")
	}
	model, ok := args[1].(string)
	if !ok {
		return SeatRest{}, Invalid("seat_rest", "model must be a string")
	}
	i := 2
	reason := ""
	if i < len(args) {
		if r, ok := args[i].(string); ok {
			reason = r
			i++
		}
	}
	var strike int
	hasStrike := false
	var base, max time.Duration
	hasBase, hasMax := false, false
	now := time.Now()
	hasNow := false
	var until time.Time
	hasUntil := false
	for ; i < len(args); i++ {
		switch v := args[i].(type) {
		case int:
			strike = v
			hasStrike = true
		case int64:
			strike = int(v)
			hasStrike = true
		case int32:
			strike = int(v)
			hasStrike = true
		case float64:
			strike = int(v)
			hasStrike = true
		case time.Duration:
			if !hasBase {
				base = v
				hasBase = true
			} else if !hasMax {
				max = v
				hasMax = true
			}
		case time.Time:
			if !hasNow {
				now = v
				hasNow = true
			} else if !hasUntil {
				until = v
				hasUntil = true
			}
		}
	}
	if !hasNow {
		now = time.Now()
	}

	// Daily strike reset boundary: midnight local at the start of now's day.
	midnightToday := midnightLocalStart(now)

	var rest SeatRest
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		r := SeatRest{Backend: backend, Model: model, Reason: reason, Strike: 1, Since: now.UnixMilli()}
		var prev SeatRest
		err := tx.QueryRowContext(ctx, `SELECT until, strike, since FROM seat_rest WHERE backend = ? AND model = ?`, backend, model).
			Scan(&prev.Until, &prev.Strike, &prev.Since)
		countStrike := false
		if err == nil {
			if prev.Since >= midnightToday.UnixMilli() {
				countStrike = true
			}
			if hasBase {
				mm := max
				if !hasMax {
					mm = base
				}
				if !(prev.Until > now.Add(-2*mm).UnixMilli()) {
					countStrike = false
				}
			}
		}
		switch {
		case err == nil && countStrike:
			// Same day (and recent): count the strike.
			if hasStrike && strike > 0 {
				r.Strike = strike
			} else {
				r.Strike = prev.Strike + 1
			}
			r.Since = prev.Since
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		default:
			// New day or no previous row.
			if hasStrike && strike > 0 {
				r.Strike = strike
			} else {
				r.Strike = 1
			}
		}
		// If an explicit strike was provided, prefer it.
		if hasStrike && strike > 0 {
			r.Strike = strike
		}

		// Compute Until.
		if hasUntil {
			r.Until = until.UnixMilli()
		} else if hasBase {
			if !hasMax {
				max = base
			}
			d := base
			for i := 1; i < r.Strike && d < max; i++ {
				d *= 2
			}
			if d > max {
				d = max
			}
			r.Until = now.Add(d).UnixMilli()
		} else {
			r.Until = midnightLocalNext(now).UnixMilli()
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO seat_rest (backend, model, until, strike, since, reason) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (backend, model) DO UPDATE SET until = excluded.until, strike = excluded.strike, since = excluded.since, reason = excluded.reason`,
			r.Backend, r.Model, r.Until, r.Strike, r.Since, r.Reason)
		rest = r
		return err
	})
	return rest, err
}

// midnightLocalStart returns midnight (00:00) at the start of now's day in local time.
func midnightLocalStart(now time.Time) time.Time {
	t := now.In(time.Local)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// midnightLocalNext returns midnight (00:00) at the start of the next day in local time.
func midnightLocalNext(now time.Time) time.Time {
	return midnightLocalStart(now).Add(24 * time.Hour)
}

// Exported helpers and aliases for strike-reset parsing (default midnight local).
func SeatRestResetTime(now time.Time) time.Time { return midnightLocalStart(now) }
func SeatRestUntil(now time.Time) time.Time     { return midnightLocalNext(now) }
func StrikeResetTime(now time.Time) time.Time   { return midnightLocalStart(now) }
func StrikeReset(now time.Time) time.Time       { return midnightLocalStart(now) }
func NextMidnight(now time.Time) time.Time      { return midnightLocalNext(now) }
func MidnightLocal(now time.Time) time.Time     { return midnightLocalStart(now) }

func ParseStrikeReset(s string) (time.Time, error) {
	return parseStrikeReset(s, time.Now())
}
func ParseStrikeResetTime(s string, now time.Time) time.Time {
	t, err := parseStrikeReset(s, now)
	if err != nil {
		return midnightLocalStart(now)
	}
	return t
}
func ParseSeatRestReset(s string) (time.Time, error) {
	return parseStrikeReset(s, time.Now())
}
func ParseSeatRestResetTime(s string, now time.Time) time.Time {
	t, err := parseStrikeReset(s, now)
	if err != nil {
		return midnightLocalStart(now)
	}
	return t
}

func parseStrikeReset(s string, now time.Time) (time.Time, error) {
	s = fmt.Sprintf("%s", s)
	s = strings.TrimSpace(s)
	if s == "" {
		return midnightLocalStart(now), nil
	}
	// Accept HH:MM (and HH:MM:SS) times of day; default midnight on parse failure.
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return midnightLocalStart(now), fmt.Errorf("invalid time %q", s)
	}
	h, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return midnightLocalStart(now), err
	}
	m, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return midnightLocalStart(now), err
	}
	sec := 0
	if len(parts) >= 3 {
		sec, err = strconv.Atoi(strings.TrimSpace(parts[2]))
		if err != nil {
			return midnightLocalStart(now), err
		}
	}
	if h < 0 || h > 23 || m < 0 || m > 59 || sec < 0 || sec > 59 {
		return midnightLocalStart(now), fmt.Errorf("invalid time %q", s)
	}
	t := now.In(time.Local)
	y, mo, d := t.Date()
	return time.Date(y, mo, d, h, m, sec, 0, time.Local), nil
}
