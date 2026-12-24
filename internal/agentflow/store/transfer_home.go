package store

import (
	"context"
	"database/sql"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// ReturningEfforts lists the moves that are over: the other node has built every task, the result is merged
// here, and the project has no other effort open, since it builds one at a time.
func (s *Store) ReturningEfforts(ctx context.Context) ([]Delegation, error) {
	return s.delegations(ctx, `direction='out' AND status='running'
		AND EXISTS(SELECT 1 FROM peer_results r WHERE r.delegation=delegations.id AND r.state='integrated')
		AND NOT EXISTS(SELECT 1 FROM peer_results o WHERE o.effort=delegations.effort AND o.state<>'integrated')
		AND NOT EXISTS(SELECT 1 FROM tasks t JOIN queues q ON q.id=t.queue WHERE q.effort=delegations.effort
			AND t.id NOT IN (SELECT task FROM peer_result_tasks WHERE delegation=delegations.id AND delegated=1))
		AND NOT EXISTS(SELECT 1 FROM efforts e WHERE e.project=delegations.project AND e.id<>delegations.effort
			AND e.execution_peer='' AND e.status NOT IN ('complete','abandoned','ready'))`)
}

// TakeHome ends a move: the effort is this node's own again, with every task passed, and is checked and
// released here like any other. It is safe to repeat.
func (s *Store) TakeHome(ctx context.Context, d Delegation) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE delegations SET status='returned' WHERE id=? AND direction='out' AND status='running'", d.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE efforts SET execution_peer='', status=?, run_state=?, updated=?,
			base_commit=CASE WHEN base_commit='' THEN ? ELSE base_commit END WHERE id=?`,
			model.EffortRunning, model.RunRunning, nowMS(), d.BaseCommit, d.Effort); err != nil {
			return err
		}
		_, err = AppendEvent(tx, "system", "peer.move.finished", "effort", fmt.Sprint(d.Effort), map[string]string{"delegation": d.ID})
		return err
	})
}

// BuiltForAnotherNode says whether an effort was sent here only to be built.
func (s *Store) BuiltForAnotherNode(ctx context.Context, effort int64) (bool, error) {
	var received bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM delegations WHERE effort=? AND direction='in' AND status='running')", effort).Scan(&received)
	return received, err
}

// delegations reads the moves for which where holds; none is an empty list.
func (s *Store) delegations(ctx context.Context, where string, args ...any) ([]Delegation, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+transferCols+" FROM delegations WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delegation{}
	for rows.Next() {
		d, err := readDelegation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
