package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// The reasons a home is recorded as used up: its hours ran out, or the daily
// request limit was reached.
const (
	RefusalHours      = "hours"
	RefusalDailyLimit = "daily_limit"
)

// HomeUsedUp is a home that cannot take work for a model until Until: the
// account is out of hours or it reached its daily request limit.
type HomeUsedUp struct {
	Home   string `json:"home"`
	Model  string `json:"model"`
	Until  int64  `json:"until"` // unix ms
	Reason string `json:"reason,omitempty"`
	Since  int64  `json:"since,omitempty"` // unix ms of when the refusal was recorded
}

// SeatModelState is the model a seat last had (MB8): the one AF put on it, the
// one it refused, and whether it must go back to the last model.
type SeatModelState struct {
	Backend      string `json:"backend"`
	Model        string `json:"model"`
	RefusedModel string `json:"refused_model,omitempty"`
	RefusedUntil int64  `json:"refused_until,omitempty"` // unix ms
	Reclaim      bool   `json:"reclaim,omitempty"`
}

// The models of the seats of a Freebuff home (H2), and the one of all Grok seats.
const (
	deepSeekSeat     = "DeepSeek V4.1 Flash"
	deepSeekFastSeat = "DeepSeek V4.1 Flash Fast"
	beamSeat         = "Beam 1.0"
	solarSeat        = "Solar Pro 4"
	grokSeat         = "Grok"
)

// FixedSeatModel is the one model a Freebuff seat works on, which its name tells: fb-4-beam, fb-4-solar, and
// DeepSeek for all others, in the form that its home is set to. Grok seats have one of their own.
func FixedSeatModel(seat string, fast bool) string {
	switch {
	case strings.HasPrefix(seat, "b-grok-"):
		return grokSeat
	case strings.HasSuffix(seat, "-beam"):
		return beamSeat
	case strings.HasSuffix(seat, "-solar"):
		return solarSeat
	case fast:
		return deepSeekFastSeat
	}
	return deepSeekSeat
}

// BannerModelName is the model a banner or menu entry names, with its
// decoration and trailing detail removed.
func BannerModelName(bannerOrEntry string) string {
	s := strings.TrimSpace(bannerOrEntry)
	s = strings.TrimLeft(s, "›│")
	s = strings.TrimSpace(s)
	for _, cut := range []string{" • ", " · ", "/model to change"} {
		if i := strings.Index(s, cut); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// SeatModelFamily is the family a model belongs to, used to match refusals.
func SeatModelFamily(mdl string) string {
	lower := strings.ToLower(BannerModelName(mdl))
	switch {
	case strings.HasPrefix(lower, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(lower, "beam"):
		return "beam"
	case lower == "solar", strings.HasPrefix(lower, "solar pro"):
		return "solar"
	case lower == "grok":
		return "grok"
	}
	return BannerModelName(mdl)
}

// IsApprovedSeatModel says whether a seat may run on a model.
func IsApprovedSeatModel(mdl string) bool {
	lower := strings.ToLower(BannerModelName(mdl))
	switch {
	case lower == "deepseek", lower == "beam", lower == "solar", lower == "grok":
		return true
	case strings.HasPrefix(lower, "deepseek v4.1 flash"):
		return true
	}
	return lower == "beam 1.0" || lower == "solar pro 4"
}

// RefusedRecordModel is the model to record for a refusal: an hours refusal is
// kept for the whole DeepSeek family, any other refusal for the exact model.
func RefusedRecordModel(seatModel, reason string) string {
	m := BannerModelName(seatModel)
	if reason == RefusalHours && strings.HasPrefix(strings.ToLower(m), "deepseek") {
		return "DeepSeek"
	}
	return m
}

// HomeModelMatches says whether a recorded refusal model covers a target model.
func HomeModelMatches(recorded, target string) bool {
	rec := BannerModelName(recorded)
	tgt := BannerModelName(target)
	if rec == "" || tgt == "" {
		return false
	}
	if strings.EqualFold(rec, tgt) {
		return true
	}
	if strings.EqualFold(rec, "DeepSeek") && strings.HasPrefix(strings.ToLower(tgt), "deepseek") {
		return true
	}
	// The non-fast DeepSeek V4.1 Flash forms match each other, not the Fast form.
	const flash = "deepseek v4.1 flash"
	lrec, ltgt := strings.ToLower(rec), strings.ToLower(tgt)
	if strings.HasPrefix(lrec, flash) && strings.HasPrefix(ltgt, flash) &&
		!strings.HasSuffix(lrec, "fast") && !strings.HasSuffix(ltgt, "fast") {
		return true
	}
	return false
}

// SeatHome is the home of a backend: the profile's home, else the seat's
// callsign, else the backend itself. It matches Snapshot.poolSeats.
func SeatHome(seats []Seat, seatProfilesJSON, backend string) string {
	homes := seatHomes(seatProfilesJSON)
	for _, seat := range seats {
		if seat.Backend == backend {
			return homeOfSeat(seat, homes)
		}
	}
	if home := homes[backend]; home != "" {
		return home
	}
	return backend
}

func homeOfSeat(seat Seat, homes map[string]string) string {
	if home := homes[seat.Profile]; home != "" {
		return home
	}
	return seat.Callsign
}

// NoteHomeUsedUp records that a home cannot take a model until until, and drops
// the home's rows that have already expired.
func (s *Store) NoteHomeUsedUp(ctx context.Context, home, model string, until int64, reason string, now time.Time) error {
	m := BannerModelName(model)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO home_used_up (home, model, until, reason, since) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (home, model) DO UPDATE SET until = excluded.until, reason = excluded.reason, since = excluded.since`,
			home, m, until, reason, now.UnixMilli())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM home_used_up WHERE home = ? AND model <> ? AND until <= ?`,
			home, m, now.UnixMilli())
		return err
	})
}

// ListHomeUsedUp lists every recorded refusal, expired or not.
func (s *Store) ListHomeUsedUp(ctx context.Context) ([]HomeUsedUp, error) {
	return s.homeUsedUp(ctx, `SELECT home, model, until, reason, since FROM home_used_up ORDER BY home, model`)
}

// ActiveHomeUsedUp lists the refusals of a home that are still in force.
func (s *Store) ActiveHomeUsedUp(ctx context.Context, home string, now time.Time) ([]HomeUsedUp, error) {
	return s.homeUsedUp(ctx, `SELECT home, model, until, reason, since FROM home_used_up WHERE home = ? AND until > ? ORDER BY until ASC, model ASC`,
		home, now.UnixMilli())
}

func (s *Store) homeUsedUp(ctx context.Context, query string, args ...any) ([]HomeUsedUp, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HomeUsedUp{}
	for rows.Next() {
		var r HomeUsedUp
		if err := rows.Scan(&r.Home, &r.Model, &r.Until, &r.Reason, &r.Since); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClearHomeUsedUp ends a home's refusal for a model early: the seats of the
// home go back to the cleared model. It reports whether a row was removed.
func (s *Store) ClearHomeUsedUp(ctx context.Context, home, model string) (bool, error) {
	removed := false
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		m := BannerModelName(model)
		res, err := tx.ExecContext(ctx, `DELETE FROM home_used_up WHERE home = ? AND lower(model) = lower(?)`, home, m)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		removed = n > 0
		return s.reclaimHomeSeats(ctx, tx, home, m)
	})
	return removed, err
}

// reclaimHomeSeats sends the seats of a home back to the cleared model.
func (s *Store) reclaimHomeSeats(ctx context.Context, tx *sql.Tx, home, model string) error {
	seats, err := loadSeats(ctx, tx)
	if err != nil {
		return err
	}
	var profiles string
	err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'seat_profiles'`).Scan(&profiles)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	homes := seatHomes(profiles)
	for _, seat := range seats {
		if homeOfSeat(seat, homes) != home {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE seat_last_model SET refused_model = '' WHERE backend = ? AND lower(refused_model) = lower(?)`,
			seat.Backend, model); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE seat_last_model SET reclaim = 1 WHERE backend = ?`, seat.Backend); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceHomeUsedUp replaces every recorded refusal, for cluster replication.
func (s *Store) ReplaceHomeUsedUp(ctx context.Context, list []HomeUsedUp) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM home_used_up`); err != nil {
			return err
		}
		for _, r := range list {
			_, err := tx.ExecContext(ctx, `INSERT INTO home_used_up (home, model, until, reason, since) VALUES (?, ?, ?, ?, ?)`,
				r.Home, r.Model, r.Until, r.Reason, r.Since)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// SetSeatLastModel records the model AF put on a seat, so a refusal can later
// return the seat to it.
func (s *Store) SetSeatLastModel(ctx context.Context, backend, model string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO seat_last_model (backend, model, refused_model, refused_until, reclaim) VALUES (?, ?, '', 0, 0)
		ON CONFLICT (backend) DO UPDATE SET model = excluded.model, refused_model = '', refused_until = 0, reclaim = 0`,
		backend, BannerModelName(model))
	return err
}

// NoteSeatRefused records the model a seat refused on, and asks for the seat to
// return to its last model.
func (s *Store) NoteSeatRefused(ctx context.Context, backend, model string, until int64) error {
	m := BannerModelName(model)
	_, err := s.db.ExecContext(ctx, `INSERT INTO seat_last_model (backend, model, refused_model, refused_until, reclaim) VALUES (?, ?, ?, ?, 1)
		ON CONFLICT (backend) DO UPDATE SET
			model = CASE WHEN seat_last_model.model <> '' THEN seat_last_model.model ELSE excluded.model END,
			refused_model = excluded.refused_model, refused_until = excluded.refused_until, reclaim = 1`,
		backend, m, m, until)
	return err
}

// NoteSeatSessionEnded asks for a seat to return to its last model when its
// session stops.
func (s *Store) NoteSeatSessionEnded(ctx context.Context, backend string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO seat_last_model (backend, reclaim) VALUES (?, 1)
		ON CONFLICT (backend) DO UPDATE SET reclaim = 1`, backend)
	return err
}

// SeatModelStates reads the model state of every seat that has one.
func (s *Store) SeatModelStates(ctx context.Context) (map[string]SeatModelState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT backend, model, refused_model, refused_until, reclaim FROM seat_last_model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]SeatModelState{}
	for rows.Next() {
		st, err := scanSeatModelState(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[st.Backend] = st
	}
	return out, rows.Err()
}

// GetSeatModelState reads one seat's model state; a seat without one is empty.
func (s *Store) GetSeatModelState(ctx context.Context, backend string) (SeatModelState, error) {
	row := s.db.QueryRowContext(ctx, `SELECT backend, model, refused_model, refused_until, reclaim FROM seat_last_model WHERE backend = ?`, backend)
	st, err := scanSeatModelState(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return SeatModelState{Backend: backend}, nil
	}
	return st, err
}

func scanSeatModelState(scan func(dest ...any) error) (SeatModelState, error) {
	var st SeatModelState
	var reclaim int
	if err := scan(&st.Backend, &st.Model, &st.RefusedModel, &st.RefusedUntil, &reclaim); err != nil {
		return SeatModelState{}, err
	}
	st.Reclaim = reclaim == 1
	return st, nil
}
