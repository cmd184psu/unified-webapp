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
