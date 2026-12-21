package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// seatNameValid reports whether n can name a seat: letters, digits, dash, underscore and dot,
// no "..". The name is also a backend name, a model name, a session and a queue file name.
func seatNameValid(n string) bool {
	if n == "" || len(n) > 64 || n == "." || strings.Contains(n, "..") {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// RenameSeat gives a seat a new callsign in one transaction. The names the seat carried move
// with it: its backend and the backend's model (when they were named after the seat), its
// session, its profile entry in seat_profiles, every role list that names it, and the
// stage history, rests, strikes and checks recorded under it, so nothing is left under the old
// name. A backend, profile or session with some other name is not touched.
//
// editProfile, when given, may change the moved profile entry (the caller fixes the session,
// queue file and home there); it is only called when the profile moves with the seat.
//
// It is refused (ErrConflict) when the new name is taken by a seat or a backend, when a stage
// is open on the seat's backend, or when a fed seat task names the seat. The caller makes sure
// the seat is stopped.
func (s *Store) RenameSeat(ctx context.Context, actor, oldName, newName string, editProfile func(map[string]any)) error {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if oldName == "" {
		return Invalid("callsign", "callsign is required")
	}
	if !seatNameValid(newName) {
		return Invalid("to", "a seat name is letters, digits, dash, underscore and dot")
	}
	actor = defaultActor(actor)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		seat, err := scanSeat(tx.QueryRowContext(ctx, `SELECT `+seatCols+` FROM seats WHERE callsign = ?`, oldName).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("seat %q: %w", oldName, ErrNotFound)
		}
		if err != nil {
			return err
		}
		if oldName == newName {
			return fmt.Errorf("seat %q already has that name: %w", oldName, ErrConflict)
		}
		moveBackend := seat.Backend == oldName
		moveProfile := seat.Profile == oldName
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seats WHERE callsign = ?`, newName).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q: %w", newName, ErrConflict)
		}
		if moveBackend {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM backends WHERE name = ?`, newName).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("backend %q: %w", newName, ErrConflict)
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stages WHERE backend = ? AND state <> 'done'`, seat.Backend).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q has a stage open: %w", oldName, ErrConflict)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seat_tasks WHERE state = 'fed' AND fed_to = ?`, oldName).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("seat %q has a fed task: %w", oldName, ErrConflict)
		}
		// The backend's foreign keys are deferrable; checking them at commit lets every table move.
		if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`); err != nil {
			return err
		}
		newSeat := seat
		newSeat.Callsign = newName
		if moveBackend {
			newSeat.Backend = newName
		}
		if moveProfile {
			newSeat.Profile = newName
		}
		if seat.Session == oldName {
			newSeat.Session = newName
		}
		if _, err := tx.ExecContext(ctx, `UPDATE seats SET callsign = ?, backend = ?, profile = ?, session = ?, updated = ? WHERE callsign = ?`,
			newSeat.Callsign, newSeat.Backend, newSeat.Profile, newSeat.Session, time.Now().UnixMilli(), oldName); err != nil {
			return err
		}
		moved := []string{"seats"}
		if moveBackend {
			if _, err := tx.ExecContext(ctx, `UPDATE backends SET name = ? WHERE name = ?`, newName, oldName); err != nil {
				return err
			}
			moved = append(moved, "backends")
			tables, err := tablesWithColumn(ctx, tx, "backend")
			if err != nil {
				return err
			}
			for _, t := range tables {
				if t.name == "backends" || t.name == "seats" {
					continue
				}
				if _, err := tx.ExecContext(ctx, `UPDATE "`+t.name+`" SET backend = ? WHERE backend = ?`, newName, oldName); err != nil {
					return fmt.Errorf("rename %s: %w", t.name, err)
				}
				if t.hasModel && moveProfile {
					if _, err := tx.ExecContext(ctx, `UPDATE "`+t.name+`" SET model = ? WHERE backend = ? AND model = ?`, newName, newName, oldName); err != nil {
						return fmt.Errorf("rename %s model: %w", t.name, err)
					}
				}
				moved = append(moved, t.name)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE settings SET key = ? WHERE key = ?`,
				unconfinedVerificationPrefix+newName, unconfinedVerificationPrefix+oldName); err != nil {
				return err
			}
		}
		if moveProfile {
			if err := renameSeatProfile(ctx, tx, oldName, newName, editProfile); err != nil {
				return err
			}
		}
		_, err = AppendEvent(tx, actor, "seat.rename", "seat", newName, map[string]any{"from": oldName, "to": newName, "moved": moved})
		return err
	})
}

type tableColumns struct {
	name     string
	hasModel bool
}

// tablesWithColumn lists the real tables that have a column called col, and whether each also
// has a "model" column. Virtual tables are skipped.
func tablesWithColumn(ctx context.Context, tx *sql.Tx, col string) ([]tableColumns, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name,
		EXISTS (SELECT 1 FROM pragma_table_info(m.name) WHERE name = 'model')
		FROM sqlite_master m
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND m.sql NOT LIKE 'CREATE VIRTUAL%'
		AND EXISTS (SELECT 1 FROM pragma_table_info(m.name) WHERE name = ?)
		ORDER BY m.name`, col)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tableColumns
	for rows.Next() {
		var t tableColumns
		if err := rows.Scan(&t.name, &t.hasModel); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// renameSeatProfile moves the seat_profiles entry oldName to newName, offering the entry to
// editProfile on the way. Numbers are kept exactly as stored.
func renameSeatProfile(ctx context.Context, tx *sql.Tx, oldName, newName string, editProfile func(map[string]any)) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'seat_profiles'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || strings.TrimSpace(raw) == "" {
		return nil
	}
	if err != nil {
		return err
	}
	profiles := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(raw), &profiles); err != nil {
		return fmt.Errorf("seat_profiles is not JSON: %w", err)
	}
	entry, ok := profiles[oldName]
	if !ok {
		return nil
	}
	if editProfile != nil {
		dec := json.NewDecoder(bytes.NewReader(entry))
		dec.UseNumber()
		var p map[string]any
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("seat profile %q is not an object: %w", oldName, err)
		}
		editProfile(p)
		if entry, err = json.Marshal(p); err != nil {
			return err
		}
	}
	delete(profiles, oldName)
	profiles[newName] = entry
	out, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('seat_profiles', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(out))
	return err
}
