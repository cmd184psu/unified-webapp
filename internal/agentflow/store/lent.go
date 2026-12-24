package store

import (
	"context"
	"errors"
)

// LentBuild is how an effort went to another node, if one builds it or is about to.
func (s *Store) LentBuild(ctx context.Context, effort int64) (Delegation, bool, error) {
	d, err := readDelegation(s.db.QueryRowContext(ctx, "SELECT "+transferCols+
		" FROM delegations WHERE effort=? AND direction='out' AND status IN ('draining','sending','running')", effort))
	if errors.Is(err, ErrNotFound) {
		return d, false, nil
	}
	return d, err == nil, err
}

// goneHome is true of an effort that came from another node and has gone back to it.
const goneHome = `EXISTS (SELECT 1 FROM delegations o JOIN delegations i ON i.id = o.predecessor AND i.peer = o.peer
	WHERE o.effort = efforts.id AND o.direction = 'out' AND o.status = 'running')`

// EffortsGoneHome are the efforts of other nodes that were built here for a while and are back at home.
func (s *Store) EffortsGoneHome(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM efforts WHERE "+goneHome)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	gone := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		gone[id] = true
	}
	return gone, rows.Err()
}
