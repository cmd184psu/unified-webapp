package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// CandidateAppendResult names the changed, already configured, and ineligible roles.
type CandidateAppendResult struct {
	Added   []string `json:"added"`
	Present []string `json:"present"`
	Skipped []string `json:"skipped"`
}

// AppendRoleCandidate appends one fallback to the selected roles atomically.
// With a project slug, inherited global lists are copied only where a new
// entry is needed; an already inherited candidate leaves inheritance intact.
func (s *Store) AppendRoleCandidate(ctx context.Context, actor, project string, ref CandidateRef, selected []string, paidOptIn bool) (CandidateAppendResult, error) {
	result := CandidateAppendResult{Added: []string{}, Present: []string{}, Skipped: []string{}}
	if len(selected) == 0 {
		return result, Invalid("roles", "select at least one role")
	}
	for i, role := range selected {
		if !validRole(role) || slices.Contains(selected[:i], role) {
			return result, Invalid("roles", "unknown or duplicate role: "+role)
		}
	}
	scope := "global"
	if project != "" {
		scope = "project"
	}
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var retired, paid, hosted, tooBig bool
		var tier int
		var tools, apiType string
		err := tx.QueryRowContext(ctx, `
            SELECT b.retired, (b.paid OR m.paid), b.hosted, m.too_big, m.tier, m.tools, b.api_type
            FROM backend_models m JOIN backends b ON b.name = m.backend
            WHERE m.backend = ? AND m.model = ?`, ref.Backend, ref.Model).
			Scan(&retired, &paid, &hosted, &tooBig, &tier, &tools, &apiType)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return Invalid("model", "unknown backend model")
		case err != nil:
			return err
		case retired:
			return Invalid("backend", "backend is retired")
		case tools == "no":
			return Invalid("model", "model does not support tool calls")
		case tooBig:
			return Invalid("model", "model exceeds the host memory budget")
		case paid && !paidOptIn:
			return Invalid("paid_opt_in", "explicit opt-in is required for a paid model")
		}
		if project != "" {
			var modelScope string
			err := tx.QueryRowContext(ctx, `SELECT model_scope FROM projects WHERE slug=?`, project).Scan(&modelScope)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("project %q: %w", project, ErrNotFound)
			}
			if err != nil {
				return err
			}
			if modelScope == "local" && hosted {
				return Invalid("backend", "project only accepts local backends")
			}
		}
		coordinatorAllowed := model.CoordinatorModelAllowed(apiType, ref.Model)
		for _, role := range selected {
			if (tier == 3 && model.IsPlanningRole(role)) || (role == "coordinator" && !coordinatorAllowed) {
				result.Skipped = append(result.Skipped, role)
				continue
			}
			added, err := appendRoleCandidate(ctx, tx, scope, project, role, ref)
			if err != nil {
				return err
			}
			if added {
				result.Added = append(result.Added, role)
			} else {
				result.Present = append(result.Present, role)
			}
		}
		if len(result.Added) == 0 {
			return nil
		}
		_, err = AppendEvent(tx, actor, "candidates.append", "role_candidates", scope+":"+project, map[string]any{"backend": ref.Backend, "model": ref.Model, "roles": result.Added})
		return err
	})
	if err != nil {
		return CandidateAppendResult{}, err
	}
	return result, nil
}

func appendRoleCandidate(ctx context.Context, tx *sql.Tx, scope, project, role string, ref CandidateRef) (bool, error) {
	// Read positions from stored lists (including temporarily retired fallbacks).
	const positions = `
        SELECT COALESCE(MAX(position), -1), COUNT(CASE WHEN backend = ? AND model = ? THEN 1 END)
        FROM role_candidates WHERE scope = ? AND project_id = ? AND role = ?`
	var last, matches int
	if err := tx.QueryRowContext(ctx, positions, ref.Backend, ref.Model, scope, project, role).Scan(&last, &matches); err != nil {
		return false, err
	}
	if last < 0 && scope == "project" {
		if err := tx.QueryRowContext(ctx, positions, ref.Backend, ref.Model, "global", "", role).Scan(&last, &matches); err != nil {
			return false, err
		}
		if matches > 0 {
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO role_candidates(scope, project_id, role, position, backend, model)
            SELECT 'project', ?, role, position, backend, model FROM role_candidates
            WHERE scope = 'global' AND project_id = '' AND role = ?`, project, role); err != nil {
			return false, err
		}
	}
	if matches > 0 {
		return false, nil
	}
	_, err := tx.ExecContext(ctx, `
        INSERT INTO role_candidates(scope, project_id, role, position, backend, model)
        VALUES (?, ?, ?, ?, ?, ?)`, scope, project, role, last+1, ref.Backend, ref.Model)
	return err == nil, err
}
