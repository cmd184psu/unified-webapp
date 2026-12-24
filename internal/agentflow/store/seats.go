package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const seatCols = `callsign, node, provider, command_json, workdir, backend, profile, session, desired_state, created, updated`

func normalizeSeat(s *Seat) error {
	s.Callsign = strings.TrimSpace(s.Callsign)
	if s.Callsign == "" {
		return Invalid("callsign", "callsign is required")
	}
	s.Node = strings.TrimSpace(s.Node)
	if s.Node == "" {
		s.Node = "local"
	}
	s.Provider = strings.TrimSpace(s.Provider)
	if s.Provider == "" {
		return Invalid("provider", "provider is required")
	}
	if s.Command == nil {
		s.Command = []string{}
	}
	s.Workdir = strings.TrimSpace(s.Workdir)
	if s.Workdir == "" {
		return Invalid("workdir", "workdir is required")
	}
	s.Backend = strings.TrimSpace(s.Backend)
	if s.Backend == "" {
		return Invalid("backend", "backend is required")
	}
	s.Profile = strings.TrimSpace(s.Profile)
	s.Session = strings.TrimSpace(s.Session)
	if s.Session == "" {
		return Invalid("session", "session is required")
	}
	s.DesiredState = strings.TrimSpace(s.DesiredState)
	if s.DesiredState == "" {
		s.DesiredState = "stopped"
	}
	switch s.DesiredState {
	case "running", "stopped":
	default:
		return Invalid("desired_state", "desired_state must be running or stopped")
	}
	return nil
}

func scanSeat(scan func(dest ...any) error) (Seat, error) {
	var s Seat
	var cmd string
	var created, updated int64
	if err := scan(&s.Callsign, &s.Node, &s.Provider, &cmd, &s.Workdir, &s.Backend, &s.Profile, &s.Session, &s.DesiredState, &created, &updated); err != nil {
		return Seat{}, err
	}
	s.Command = unmarshalStrings(cmd)
	s.Created = time.UnixMilli(created)
	s.Updated = time.UnixMilli(updated)
	return s, nil
}

// CreateSeat inserts a new seat. A duplicate callsign is ErrConflict.
func (s *Store) CreateSeat(ctx context.Context, actor string, seat Seat) error {
	if err := normalizeSeat(&seat); err != nil {
		return err
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seats WHERE callsign = ?`, seat.Callsign).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q: %w", seat.Callsign, ErrConflict)
		}
		now := time.Now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO seats (callsign, node, provider, command_json, workdir, backend, profile, session, desired_state, created, updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			seat.Callsign, seat.Node, seat.Provider, marshalStrings(seat.Command), seat.Workdir, seat.Backend, seat.Profile, seat.Session, seat.DesiredState, now, now); err != nil {
			return err
		}
		_, err := AppendEvent(tx, defaultActor(actor), "seat.create", "seat", seat.Callsign, map[string]any{"callsign": seat.Callsign})
		return err
	})
}

// GetSeat returns one seat or ErrNotFound.
func (s *Store) GetSeat(ctx context.Context, callsign string) (Seat, error) {
	st, err := scanSeat(s.db.QueryRowContext(ctx, `SELECT `+seatCols+` FROM seats WHERE callsign = ?`, callsign).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Seat{}, fmt.Errorf("seat %q: %w", callsign, ErrNotFound)
	}
	return st, err
}

// ListSeats returns every seat, ordered by callsign.
func (s *Store) ListSeats(ctx context.Context) ([]Seat, error) {
	return loadSeats(ctx, s.db)
}

func loadSeats(ctx context.Context, q querier) ([]Seat, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+seatCols+` FROM seats ORDER BY callsign`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Seat
	for rows.Next() {
		st, err := scanSeat(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	if out == nil {
		out = []Seat{}
	}
	return out, rows.Err()
}

// UpdateSeat replaces a seat's fields (callsign identifies it). Unknown
// callsign is ErrNotFound.
func (s *Store) UpdateSeat(ctx context.Context, actor string, seat Seat) error {
	if err := normalizeSeat(&seat); err != nil {
		return err
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		res, err := tx.ExecContext(ctx, `UPDATE seats SET node = ?, provider = ?, command_json = ?, workdir = ?, backend = ?, profile = ?, session = ?, desired_state = ?, updated = ? WHERE callsign = ?`,
			seat.Node, seat.Provider, marshalStrings(seat.Command), seat.Workdir, seat.Backend, seat.Profile, seat.Session, seat.DesiredState, now, seat.Callsign)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("seat %q: %w", seat.Callsign, ErrNotFound)
		}
		_, err = AppendEvent(tx, defaultActor(actor), "seat.update", "seat", seat.Callsign, map[string]any{"callsign": seat.Callsign})
		return err
	})
}

// DeleteSeat removes a seat. It is refused (ErrConflict) when an open stage
// uses the seat's backend or a fed seat task names that seat. Unknown callsign
// is ErrNotFound.
func (s *Store) DeleteSeat(ctx context.Context, actor, callsign string) error {
	seat, err := s.GetSeat(ctx, callsign)
	if err != nil {
		return err
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stages WHERE backend = ? AND state <> 'done'`, seat.Backend).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q: %w", callsign, ErrConflict)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seat_tasks WHERE state = 'fed' AND fed_to = ?`, callsign).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q: %w", callsign, ErrConflict)
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM seats WHERE callsign = ?`, callsign)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("seat %q: %w", callsign, ErrNotFound)
		}
		_, err = AppendEvent(tx, defaultActor(actor), "seat.delete", "seat", callsign, map[string]any{"deleted": true})
		return err
	})
}
