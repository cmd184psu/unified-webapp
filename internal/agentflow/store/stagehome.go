// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

type StageHomeCandidate struct {
	ID       int64
	Finished int64
}

// A closed failure can still be repaired or retried. Select only stages with
// successful results on passed attempts, or successful stages of stopped,
// complete efforts. Reuse this predicate when acquiring the deletion claim.
const stageHomeSelection = `
	FROM stages s
	LEFT JOIN attempts a ON a.id = s.attempt
	LEFT JOIN tasks t ON t.id = a.task
	LEFT JOIN queues q ON q.id = t.queue
	JOIN efforts e ON e.id = COALESCE(s.effort, q.effort)
	WHERE s.state = 'done' AND s.outcome = 'pass'
	  AND s.finished > 0 AND s.finished <= ?
	  AND (
	    (s.attempt IS NOT NULL AND s.effort IS NULL
	     AND a.outcome = 'passed' AND a.finished > 0
	     AND NOT EXISTS (SELECT 1 FROM attempts x WHERE x.task = a.task AND (x.n > a.n OR x.outcome = ''))
	     AND NOT EXISTS (SELECT 1 FROM stages x WHERE x.attempt = a.id AND x.state <> 'done'))
	    OR (s.attempt IS NULL AND s.effort IS NOT NULL
	        AND e.status = 'complete' AND e.run_state = 'stopped'
	        AND NOT EXISTS (SELECT 1 FROM stages x WHERE x.effort = e.id AND x.state <> 'done'))
	  )
	  AND NOT EXISTS (
	    SELECT 1 FROM events ev WHERE ev.subject_type = 'stage'
	      AND ev.subject_id = CAST(s.id AS TEXT) AND ev.action = 'stage.home_retired'
	  )`

// StageHomeCandidates bounds the ordered read before returning any candidates.
func (s *Store) StageHomeCandidates(ctx context.Context, cutoff int64, after StageHomeCandidate, limit int) ([]StageHomeCandidate, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.finished`+stageHomeSelection+
		` AND (s.finished, s.id) > (?, ?) ORDER BY s.finished, s.id LIMIT ?`, cutoff, after.Finished, after.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []StageHomeCandidate
	for rows.Next() {
		var c StageHomeCandidate
		if err := rows.Scan(&c.ID, &c.Finished); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return candidates, nil
}

// RetireStageHome pins both the stage and its completion timestamp. The store
// serializes ownership changes through the bounded removal callback. A missing
// home is retired without credit, including after interruption before commit.
func (s *Store) RetireStageHome(ctx context.Context, c StageHomeCandidate, cutoff int64, reason string,
	remove func() (bool, error)) (removed bool, err error) {
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT s.id`+stageHomeSelection+
			` AND s.id = ? AND s.finished = ?`, cutoff, c.ID, c.Finished).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		var err error
		removed, err = remove()
		if err != nil {
			return err
		}
		_, err = AppendEvent(tx, "system", "stage.home_retired", "stage", strconv.FormatInt(id, 10), map[string]any{
			"reason": reason, "removed": removed, "finished": c.Finished,
		})
		return err
	})
	return removed && err == nil, err
}
