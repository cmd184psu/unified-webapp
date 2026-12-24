package store

import (
	"context"
	"database/sql"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

const migration57PeerVisibilitySQL = `
CREATE TABLE peer_project_access (
  peer TEXT NOT NULL REFERENCES peers(name) ON DELETE CASCADE,
  project TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
  PRIMARY KEY (peer, project)
);
`

// The nodes of a cluster are all the owner's: one that is paired and switched on may see and take every project
// (M1, M8). It needs no grant for each.
const pairedWithProject = `SELECT EXISTS (SELECT 1 FROM peers p, projects q WHERE p.name = ? AND p.enabled = 1 AND q.slug = ?)`

// PeerProjectAllowed says whether a paired node may see a project and work on it.
func (s *Store) PeerProjectAllowed(ctx context.Context, peer, project string) (bool, error) {
	var allowed bool
	err := s.db.QueryRowContext(ctx, pairedWithProject, peer, project).Scan(&allowed)
	return allowed, err
}

func (s *Store) PeerProjects(ctx context.Context, peer string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT q.slug FROM peers p, projects q
		WHERE p.name = ? AND p.enabled = 1 ORDER BY q.slug`, peer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []string{}
	for rows.Next() {
		var project string
		if err := rows.Scan(&project); err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	return projects, rows.Err()
}

func (s *Store) SetPeerProjectAccess(ctx context.Context, actor, peer, project string, allowed bool) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM peers WHERE name = ?)`, peer).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("peer: %w", ErrNotFound)
		}
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		query := `DELETE FROM peer_project_access WHERE peer = ? AND project = ?`
		if allowed {
			query = `INSERT OR IGNORE INTO peer_project_access (peer, project) VALUES (?, ?)`
		}
		res, err := tx.ExecContext(ctx, query, peer, project)
		if err != nil {
			return err
		}
		if count, err := res.RowsAffected(); err != nil || count == 0 {
			return err
		}
		_, err = AppendEvent(tx, actor, "peer.project_access", "peer", peer, map[string]any{
			"project": project, "allowed": allowed,
		})
		return err
	})
}

// PeerBoardEfforts lists efforts for an authorized project's board.
func (s *Store) PeerBoardEfforts(ctx context.Context, project string) ([]model.Effort, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+effortCols+` FROM efforts
		WHERE project = ? ORDER BY id DESC`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Effort
	for rows.Next() {
		effort, err := scanEffort(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, effort)
	}
	return out, rows.Err()
}

func (s *Store) PeerWaitingTasks(ctx context.Context, effort int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.task_key FROM tasks t JOIN queues q ON q.id = t.queue
		WHERE q.effort = ? AND t.waiting_reason <> '' ORDER BY t.task_key LIMIT 20`, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
