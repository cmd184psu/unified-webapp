package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// StageProject is the slug of the project a stage belongs to: through its own effort, or, for a stage of a task attempt,
// through the attempt's task, queue and effort. ErrNotFound when the stage, or a link of that chain, does not exist.
func (s *Store) StageProject(ctx context.Context, stage int64) (string, error) {
	var project string
	err := s.db.QueryRowContext(ctx, `
		SELECT e.project
		FROM stages st
		LEFT JOIN attempts a ON a.id = st.attempt
		LEFT JOIN tasks t ON t.id = a.task
		LEFT JOIN queues q ON q.id = t.queue
		JOIN efforts e ON e.id = CASE WHEN st.effort != 0 THEN st.effort ELSE q.effort END
		WHERE st.id = ?`, stage).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("stage %d: %w", stage, ErrNotFound)
	}
	return project, err
}
