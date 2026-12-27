package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func nowMS() int64 { return time.Now().UnixMilli() }

const effortCols = `id, project, title, status, run_state, integration_branch, base_commit, yolo, deliberate, budget_tokens, budget_seconds, priority, start_condition, created, updated, cleanup_after_merge, auto_start, review_dry_spell`

func scanEffort(r interface{ Scan(...any) error }) (model.Effort, error) {
	var e model.Effort
	var yolo, delib, autoStart int
	var drySpell string
	err := r.Scan(&e.ID, &e.Project, &e.Title, &e.Status, &e.RunState, &e.IntegrationBranch, &e.BaseCommit, &yolo, &delib, &e.BudgetTokens, &e.BudgetSeconds, &e.Priority, &e.StartCondition, &e.Created, &e.Updated, &e.CleanupAfterMerge, &autoStart, &drySpell)
	e.YOLO, e.Deliberate, e.AutoStart = yolo == 1, delib == 1, autoStart == 1
	e.ReviewDrySpell = drySpell
	return e, err
}

func requireEffort(ctx context.Context, q querier, id int64) (model.Effort, error) {
	e, err := scanEffort(q.QueryRowContext(ctx, `SELECT `+effortCols+` FROM efforts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("effort %d: %w", id, ErrNotFound)
	}
	return e, err
}

// activeEffort returns the project's active effort id, or 0 (PJ4).
func activeEffort(ctx context.Context, q querier, project string, except int64) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM efforts WHERE project = ? AND id <> ?
		AND execution_peer='' AND status NOT IN ('complete', 'abandoned','ready')`, project, except).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// CreateEffort starts a draft effort on a project. A project may have at most
// one active effort (PJ4); a second is ErrConflict.
func (s *Store) CreateEffort(ctx context.Context, actor, project, title string, deliberate bool) (model.Effort, error) {
	return s.createEffort(ctx, actor, project, title, deliberate, false)
}

// CreateEffortInTurn starts a draft effort when the project has none open. Otherwise the new effort is
// "ready": it waits until those before it are finished.
func (s *Store) CreateEffortInTurn(ctx context.Context, actor, project, title string, deliberate bool) (model.Effort, error) {
	return s.createEffort(ctx, actor, project, title, deliberate, true)
}

func (s *Store) createEffort(ctx context.Context, actor, project, title string, deliberate, mayWait bool) (model.Effort, error) {
	if strings.TrimSpace(title) == "" {
		return model.Effort{}, Invalid("title", "required")
	}
	var out model.Effort
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		before, err := effortBefore(ctx, tx, project, mayWait)
		if err != nil {
			return err
		}
		if before != 0 && !mayWait {
			return fmt.Errorf("project %q already has active effort %d: %w", project, before, ErrConflict)
		}
		status := model.EffortDraft
		if before != 0 {
			status = model.EffortReady
		}
		now := nowMS()
		res, err := tx.ExecContext(ctx, `INSERT INTO efforts (project, title, status, deliberate, created, updated)
			VALUES (?, ?, ?, ?, ?, ?)`, project, title, status, b2i(deliberate), now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if _, err := AppendEvent(tx, actor, "effort.create", "effort", fmt.Sprint(id), map[string]any{"project": project, "status": status}); err != nil {
			return err
		}
		out, err = requireEffort(ctx, tx, id)
		return err
	})
	return out, err
}

// effortBefore is an effort that a new one has to wait for, or 0: the active one, or with waiting ones
// counted, one that waits for its turn and so has no tasks yet.
func effortBefore(ctx context.Context, q querier, project string, waiting bool) (int64, error) {
	id, err := activeEffort(ctx, q, project, 0)
	if err != nil || id != 0 || !waiting {
		return id, err
	}
	err = q.QueryRowContext(ctx, `SELECT id FROM efforts WHERE project = ? AND status = 'ready'
		AND NOT EXISTS (SELECT 1 FROM queues WHERE queues.effort = efforts.id) ORDER BY id LIMIT 1`, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// GetEffort returns one effort or ErrNotFound.
func (s *Store) GetEffort(ctx context.Context, id int64) (model.Effort, error) {
	return requireEffort(ctx, s.db, id)
}

// GetEffortProject returns the project slug for an effort.
func (s *Store) GetEffortProject(ctx context.Context, id int64) (string, error) {
	var p string
	err := s.db.QueryRowContext(ctx, `SELECT project FROM efforts WHERE id = ?`, id).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("effort %d: %w", id, ErrNotFound)
	}
	return p, err
}

// ActiveEffort returns the project's active effort or ErrNotFound.
func (s *Store) ActiveEffort(ctx context.Context, project string) (model.Effort, error) {
	id, err := activeEffort(ctx, s.db, project, 0)
	if err != nil {
		return model.Effort{}, err
	}
	if id == 0 {
		return model.Effort{}, fmt.Errorf("project %q has no active effort: %w", project, ErrNotFound)
	}
	return requireEffort(ctx, s.db, id)
}

// ListReadyEfforts returns every parked effort across projects, highest
// priority first and then oldest first, so the backlog and auto-start see the
// same order (AF-15).
func (s *Store) ListReadyEfforts(ctx context.Context) ([]model.Effort, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+effortCols+` FROM efforts WHERE execution_peer='' AND status='ready' AND NOT EXISTS(SELECT 1 FROM delegations d WHERE d.effort=efforts.id AND d.direction='out' AND d.status='draining')
		ORDER BY priority DESC, created ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Effort
	for rows.Next() {
		e, err := scanEffort(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListRunningEfforts returns efforts marked running across projects.
func (s *Store) ListRunningEfforts(ctx context.Context) ([]model.Effort, error) {
	return s.listEfforts(ctx, `WHERE status = ?`, model.EffortRunning)
}

// CountEffortsByStatus counts efforts in one status; project is empty for all.
func (s *Store) CountEffortsByStatus(ctx context.Context, project, status string) (int, error) {
	q := `SELECT COUNT(*) FROM efforts WHERE execution_peer='' AND status = ?`
	args := []any{status}
	if project != "" {
		q += ` AND project = ?`
		args = append(args, project)
	}
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// ListEfforts returns a project's efforts, newest first.
func (s *Store) ListEfforts(ctx context.Context, project string) ([]model.Effort, error) {
	return s.listEfforts(ctx, `WHERE project = ? ORDER BY id DESC`, project)
}

// EffortsHere returns the efforts of a project that this node works on itself, newest first: not those that
// were sent to another node or are on their way there.
func (s *Store) EffortsHere(ctx context.Context, project string) ([]model.Effort, error) {
	return s.listEfforts(ctx, `WHERE project = ? AND NOT EXISTS (SELECT 1 FROM delegations d WHERE d.effort = efforts.id
		AND d.direction = 'out' AND d.status IN ('draining', 'sending', 'running')) ORDER BY id DESC`, project)
}

// ActiveEfforts returns the efforts of a project that are not complete, abandoned or ready, in id order:
// not those that were sent to another node or are on their way there.
func (s *Store) ActiveEfforts(ctx context.Context, project string) ([]model.Effort, error) {
	return s.listEfforts(ctx, `WHERE project = ? AND status NOT IN ('complete', 'abandoned', 'ready')
		AND NOT EXISTS (SELECT 1 FROM delegations d WHERE d.effort = efforts.id
		AND d.direction = 'out' AND d.status IN ('draining', 'sending', 'running')) ORDER BY id ASC`, project)
}

func (s *Store) listEfforts(ctx context.Context, where string, args ...any) ([]model.Effort, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+effortCols+` FROM efforts `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Effort
	for rows.Next() {
		e, err := scanEffort(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EffortPatch is a partial effort update; nil fields are left alone.
type EffortPatch struct {
	Status            *string
	RunState          *string
	IntegrationBranch *string
	BaseCommit        *string
	YOLO              *bool
	Deliberate        *bool
	BudgetTokens      *int64
	BudgetSeconds     *int64
	Priority          *int64
	StartCondition    *string
	// CleanupAfterMerge sets the effort's cleanup_after_merge column (on/off/empty).
	// An empty string clears it so the effort inherits the project or global value.
	CleanupAfterMerge *string
	// AutoStart sets the effort's auto_start flag.
	AutoStart *bool
	// ReviewDrySpell sets the effort's review_dry_spell column (the family that
	// blocks review, empty when there is none).
	ReviewDrySpell *string
}

// UpdateEffort applies patch. Status and run state must be known values, and a
// finished effort (complete or abandoned) cannot change status again.
func (s *Store) UpdateEffort(ctx context.Context, actor string, id int64, p EffortPatch) (model.Effort, error) {
	if p.Status != nil && !slices.Contains(model.EffortStatuses, *p.Status) {
		return model.Effort{}, Invalid("status", "unknown effort status")
	}
	if p.RunState != nil && !slices.Contains(model.RunStates, *p.RunState) {
		return model.Effort{}, Invalid("run_state", "unknown run state")
	}
	if p.BudgetTokens != nil && *p.BudgetTokens < 0 {
		return model.Effort{}, Invalid("budget_tokens", "must be 0 (no limit) or more")
	}
	if p.BudgetSeconds != nil && *p.BudgetSeconds < 0 {
		return model.Effort{}, Invalid("budget_seconds", "must be 0 (no limit) or more")
	}
	if p.CleanupAfterMerge != nil {
		switch strings.ToLower(strings.TrimSpace(*p.CleanupAfterMerge)) {
		case "", "on", "true", "1", "yes", "off", "false", "0", "no":
		default:
			return model.Effort{}, Invalid("cleanup_after_merge", "must be on or off")
		}
	}
	var out model.Effort
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		e, err := requireEffort(ctx, tx, id)
		if err != nil {
			return err
		}
		var cleanupAfterMerge string
		if err := tx.QueryRowContext(ctx, `SELECT cleanup_after_merge, review_dry_spell FROM efforts WHERE id = ?`, id).Scan(&cleanupAfterMerge, &e.ReviewDrySpell); err != nil {
			return err
		}
		if p.CleanupAfterMerge != nil {
			cleanupAfterMerge = strings.ToLower(strings.TrimSpace(*p.CleanupAfterMerge))
		}
		if p.ReviewDrySpell != nil {
			e.ReviewDrySpell = strings.TrimSpace(*p.ReviewDrySpell)
		}
		if p.Status != nil && *p.Status != e.Status {
			if !model.IsActiveEffortStatus(e.Status) {
				return fmt.Errorf("effort %d is %s: %w", id, e.Status, ErrConflict)
			}
			e.Status = *p.Status
		}
		if p.RunState != nil {
			e.RunState = *p.RunState
		}
		if p.IntegrationBranch != nil {
			e.IntegrationBranch = *p.IntegrationBranch
		}
		if p.BaseCommit != nil {
			e.BaseCommit = *p.BaseCommit
		}
		if p.YOLO != nil {
			e.YOLO = *p.YOLO
		}
		if p.Deliberate != nil {
			e.Deliberate = *p.Deliberate
		}
		if p.BudgetTokens != nil {
			e.BudgetTokens = *p.BudgetTokens
		}
		if p.BudgetSeconds != nil {
			e.BudgetSeconds = *p.BudgetSeconds
		}
		if p.Priority != nil {
			e.Priority = *p.Priority
		}
		if p.StartCondition != nil {
			e.StartCondition = strings.TrimSpace(*p.StartCondition)
		}
		if p.AutoStart != nil {
			e.AutoStart = *p.AutoStart
		}
		if _, err := tx.ExecContext(ctx, `UPDATE efforts SET status = ?, run_state = ?, integration_branch = ?, base_commit = ?, yolo = ?, deliberate = ?, budget_tokens = ?, budget_seconds = ?, priority = ?, start_condition = ?, cleanup_after_merge = ?, auto_start = ?, review_dry_spell = ?, updated = ? WHERE id = ?`,
			e.Status, e.RunState, e.IntegrationBranch, e.BaseCommit, b2i(e.YOLO), b2i(e.Deliberate), e.BudgetTokens, e.BudgetSeconds, e.Priority, e.StartCondition, cleanupAfterMerge, b2i(e.AutoStart), e.ReviewDrySpell, nowMS(), id); err != nil {
			return err
		}
		if _, err := AppendEvent(tx, actor, "effort.update", "effort", fmt.Sprint(id), map[string]any{"status": e.Status, "run_state": e.RunState, "yolo": e.YOLO,
			"deliberate": e.Deliberate, "budget_tokens": e.BudgetTokens, "budget_seconds": e.BudgetSeconds, "priority": e.Priority, "start_condition": e.StartCondition}); err != nil {
			return err
		}
		out, err = requireEffort(ctx, tx, id)
		return err
	})
	return out, err
}

// UpdateEffortStatusIf sets the effort's status to next only while it is
// still expected, so a writer holding a stale read cannot overwrite a newer
// transition. It reports whether the write happened.
func (s *Store) UpdateEffortStatusIf(ctx context.Context, actor string, id int64, expected, next string) (bool, error) {
	if !slices.Contains(model.EffortStatuses, next) {
		return false, Invalid("status", "unknown effort status")
	}
	changed := false
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE efforts SET status = ?, updated = ? WHERE id = ? AND status = ?`, next, nowMS(), id, expected)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil
		}
		changed = true
		e, err := requireEffort(ctx, tx, id)
		if err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "effort.update", "effort", fmt.Sprint(id), map[string]any{"status": e.Status, "run_state": e.RunState, "yolo": e.YOLO})
		return err
	})
	return changed, err
}
