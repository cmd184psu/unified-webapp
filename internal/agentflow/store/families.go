package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Family is one entry in the owner's list of model family names (D2). The
// name is the primary key; Created and Updated are Unix milliseconds stored
// as time.Time.
type Family struct {
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// FamilyModelRef names one backend model that currently carries a family label.
type FamilyModelRef struct {
	Backend string `json:"backend"`
	Model   string `json:"model"`
}

// defaultActor keeps audit events working when a caller omits the actor.
func defaultActor(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "system"
	}
	return actor
}

func validateFamilyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", Invalid("name", "required")
	}
	if strings.ContainsAny(name, "\x00\r\n") {
		return "", Invalid("name", "must be a single line without control characters")
	}
	return name, nil
}

// ListFamilies returns the family rows in the list, sorted by name.
func (s *Store) ListFamilies(ctx context.Context) ([]Family, error) {
	return s.ListFamilyRows(ctx)
}

// ListFamilyNames returns just the family names, sorted.
func (s *Store) ListFamilyNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM families ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ListFamilyRows returns the full family rows, sorted by name.
func (s *Store) ListFamilyRows(ctx context.Context) ([]Family, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, created, updated FROM families ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Family
	for rows.Next() {
		var f Family
		var created, updated int64
		if err := rows.Scan(&f.Name, &created, &updated); err != nil {
			return nil, err
		}
		f.Created = time.UnixMilli(created)
		f.Updated = time.UnixMilli(updated)
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddFamily adds a new family name. A duplicate name is ErrConflict.
func (s *Store) AddFamily(ctx context.Context, actor, name string) error {
	name, err := validateFamilyName(name)
	if err != nil {
		return err
	}
	actor = defaultActor(actor)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM families WHERE name = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("family %q: %w", name, ErrConflict)
		}
		now := time.Now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO families (name, created, updated) VALUES (?, ?, ?)`, name, now, now); err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "family.add", "family", name, map[string]any{"name": name})
		return err
	})
}

// RenameFamily renames a family and moves every backend_models.family label
// that carried the old name to the new one.
func (s *Store) RenameFamily(ctx context.Context, actor, oldName, newName string) error {
	oldName = strings.TrimSpace(oldName)
	if oldName == "" {
		return Invalid("name", "required")
	}
	nm, err := validateFamilyName(newName)
	if err != nil {
		return err
	}
	newName = nm
	if oldName == newName {
		return nil
	}
	actor = defaultActor(actor)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var created int64
		err := tx.QueryRowContext(ctx, `SELECT created FROM families WHERE name = ?`, oldName).Scan(&created)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("family %q: %w", oldName, ErrNotFound)
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM families WHERE name = ?`, newName).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("family %q: %w", newName, ErrConflict)
		}
		now := time.Now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `UPDATE families SET name = ?, updated = ? WHERE name = ?`, newName, now, oldName); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE backend_models SET family = ? WHERE family = ?`, newName, oldName); err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "family.rename", "family", newName, map[string]any{"from": oldName, "to": newName})
		return err
	})
}

// DeleteFamily removes a family. While a model still carries the label it is
// refused (ErrConflict) unless confirmed, in which case those labels are
// cleared first.
func (s *Store) DeleteFamily(ctx context.Context, actor, name string, confirmed bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return Invalid("name", "required")
	}
	actor = defaultActor(actor)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM families WHERE name = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("family %q: %w", name, ErrNotFound)
		}
		var inUse int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM backend_models WHERE family = ?`, name).Scan(&inUse); err != nil {
			return err
		}
		if inUse > 0 && !confirmed {
			return fmt.Errorf("family %q is in use by %d models: %w", name, inUse, ErrConflict)
		}
		if inUse > 0 && confirmed {
			if _, err := tx.ExecContext(ctx, `UPDATE backend_models SET family = '' WHERE family = ?`, name); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM families WHERE name = ?`, name); err != nil {
			return err
		}
		_, err := AppendEvent(tx, actor, "family.delete", "family", name, map[string]any{"deleted": true, "unlabeled": inUse})
		return err
	})
}

// FamilyUses lists the backend/model pairs still carrying the family label.
func (s *Store) FamilyUses(ctx context.Context, name string) ([]FamilyModelRef, error) {
	name = strings.TrimSpace(name)
	rows, err := s.db.QueryContext(ctx, `SELECT backend, model FROM backend_models WHERE family = ? ORDER BY backend, model`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FamilyModelRef
	for rows.Next() {
		var r FamilyModelRef
		if err := rows.Scan(&r.Backend, &r.Model); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Backend != out[j].Backend {
			return out[i].Backend < out[j].Backend
		}
		return out[i].Model < out[j].Model
	})
	return out, rows.Err()
}

// LoadFamilies returns the family label map keyed by backend and then model.
func (s *Store) LoadFamilies(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT backend, model, family FROM backend_models`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]string{}
	for rows.Next() {
		var backend, model, family string
		if err := rows.Scan(&backend, &model, &family); err != nil {
			return nil, err
		}
		if out[backend] == nil {
			out[backend] = map[string]string{}
		}
		out[backend][model] = family
	}
	return out, rows.Err()
}

// LoadFamilyLabelsFlat returns the same labels keyed by "backend\x00model".
func (s *Store) LoadFamilyLabelsFlat(ctx context.Context) (map[string]string, error) {
	nested, err := s.LoadFamilies(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for backend, models := range nested {
		for model, family := range models {
			out[backend+"\x00"+model] = family
		}
	}
	return out, nil
}
