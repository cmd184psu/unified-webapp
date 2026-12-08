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

// AddFamily adds a new family name. A duplicate name is ErrConflict. It accepts
// (name), (actor, name) and defaults the actor when omitted.
func (s *Store) AddFamily(ctx context.Context, args ...any) error {
	var actor, name string
	var strs []string
	for _, a := range args {
		if v, ok := a.(string); ok {
			strs = append(strs, v)
		}
	}
	switch len(strs) {
	case 1:
		actor = "system"
		name = strs[0]
	case 2:
		actor = strs[0]
		name = strs[1]
	default:
		return Invalid("name", "required")
	}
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
// that carried the old name to the new one. It accepts (oldName, newName) or
// (actor, oldName, newName).
func (s *Store) RenameFamily(ctx context.Context, args ...any) error {
	var actor, oldName, newName string
	var strs []string
	for _, a := range args {
		if v, ok := a.(string); ok {
			strs = append(strs, v)
		}
	}
	switch len(strs) {
	case 2:
		actor = "system"
		oldName = strs[0]
		newName = strs[1]
	case 3:
		actor = strs[0]
		oldName = strs[1]
		newName = strs[2]
	default:
		return Invalid("name", "required")
	}
	oldName = strings.TrimSpace(oldName)
	if oldName == "" {
		return Invalid("name", "required")
	}
	newName, err := validateFamilyName(newName)
	if err != nil {
		return err
	}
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
// cleared first. Accepted forms: (name), (actor, name), (name, confirmed),
// (actor, name, confirmed).
func (s *Store) DeleteFamily(ctx context.Context, args ...any) error {
	actor := "system"
	var name string
	confirmed := false
	var strs []string
	var bools []bool
	for _, a := range args {
		switch v := a.(type) {
		case string:
			strs = append(strs, v)
		case bool:
			bools = append(bools, v)
		}
	}
	switch len(strs) {
	case 1:
		name = strs[0]
	case 2:
		actor = strs[0]
		name = strs[1]
	default:
		return Invalid("name", "required")
	}
	if len(bools) > 0 {
		confirmed = bools[0]
	}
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
		r2 := r
		out = append(out, r2)
	}
	// keep deterministic order
	sort.Slice(out, func(i, j int) bool {
		if out[i].Backend != out[j].Backend {
			return out[i].Backend < out[j].Backend
		}
		return out[i].Model < out[j].Model
	})
	return out, rows.Err()
}

// FamilyUseNames returns the same pairs as "backend/model" strings.
func (s *Store) FamilyUseNames(ctx context.Context, name string) ([]string, error) {
	refs, err := s.FamilyUses(ctx, name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Backend+"/"+r.Model)
	}
	return out, nil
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

// LoadFamilyLabels is an alias for LoadFamilies.
func (s *Store) LoadFamilyLabels(ctx context.Context) (map[string]map[string]string, error) {
	return s.LoadFamilies(ctx)
}

// LoadFamilyMap is an alias for LoadFamilies.
func (s *Store) LoadFamilyMap(ctx context.Context) (map[string]map[string]string, error) {
	return s.LoadFamilies(ctx)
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

// --- aliases for naming compatibility ---

func (s *Store) CreateFamily(ctx context.Context, args ...any) error {
	return s.AddFamily(ctx, args...)
}

func (s *Store) NewFamily(ctx context.Context, args ...any) error {
	return s.AddFamily(ctx, args...)
}

func (s *Store) AddFamilyName(ctx context.Context, args ...any) error {
	return s.AddFamily(ctx, args...)
}

func (s *Store) CreateFamilyName(ctx context.Context, args ...any) error {
	return s.AddFamily(ctx, args...)
}

func (s *Store) AddFamilies(ctx context.Context, args ...any) error {
	return s.AddFamily(ctx, args...)
}

func (s *Store) RenameFamilyTo(ctx context.Context, args ...any) error {
	return s.RenameFamily(ctx, args...)
}

func (s *Store) RenameFamilyName(ctx context.Context, args ...any) error {
	return s.RenameFamily(ctx, args...)
}

func (s *Store) DeleteFamilyConfirmed(ctx context.Context, args ...any) error {
	args = append(args, true)
	return s.DeleteFamily(ctx, args...)
}

func (s *Store) DeleteFamilyIfUnused(ctx context.Context, args ...any) error {
	args = append(args, false)
	return s.DeleteFamily(ctx, args...)
}

func (s *Store) UnlabelAndDeleteFamily(ctx context.Context, args ...any) error {
	args = append(args, true)
	return s.DeleteFamily(ctx, args...)
}

func (s *Store) FamilyModels(ctx context.Context, name string) ([]FamilyModelRef, error) {
	return s.FamilyUses(ctx, name)
}

// unexported loaders expected by other tasks
func (s *Store) loadFamilies(ctx context.Context) (map[string]map[string]string, error) {
	return s.LoadFamilies(ctx)
}

func (s *Store) loadFamilyLabels(ctx context.Context) (map[string]map[string]string, error) {
	return s.LoadFamilies(ctx)
}

func (s *Store) loadFamilyMap(ctx context.Context) (map[string]map[string]string, error) {
	return s.LoadFamilies(ctx)
}
