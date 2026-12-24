package store

import (
	"context"
	"slices"
	"time"
)

// How long work usually takes, from the newest finished runs, for the time left a page shows (U11).

const typicalRuns = 50

// TypicalStage is the middle duration of the newest stages of a role that ended well, or 0 when there are
// none. A side job (a stage with a prompt mark, such as wording an answer) is short and is kept apart from
// the role's main work.
func (s *Store) TypicalStage(ctx context.Context, role, promptRef string) (time.Duration, error) {
	return s.middleDuration(ctx, `SELECT finished - started FROM stages
		WHERE role = ? AND state = 'done' AND outcome = 'pass' AND started > 0 AND finished > started
			AND (prompt_path = '') = (? = '')
		ORDER BY id DESC LIMIT ?`, role, promptRef, typicalRuns)
}

// TypicalTask is the middle time from a task's first attempt to the end of the one that passed. An effort's
// own tasks are asked for with its id; 0 means every effort's.
func (s *Store) TypicalTask(ctx context.Context, effort int64) (time.Duration, error) {
	return s.middleDuration(ctx, `SELECT MAX(a.finished) - MIN(a.started) FROM attempts a
		JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue
		WHERE ?1 = 0 OR q.effort = ?1
		GROUP BY a.task HAVING MAX(a.outcome = 'passed') = 1 AND MIN(a.started) > 0 AND MAX(a.finished) > MIN(a.started)
		ORDER BY a.task DESC LIMIT ?2`, effort, typicalRuns)
}

func (s *Store) middleDuration(ctx context.Context, query string, args ...any) (time.Duration, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var all []int64
	for rows.Next() {
		var ms int64
		if err := rows.Scan(&ms); err != nil {
			return 0, err
		}
		all = append(all, ms)
	}
	if err := rows.Err(); err != nil || len(all) == 0 {
		return 0, err
	}
	slices.Sort(all)
	return time.Duration(all[len(all)/2]) * time.Millisecond, nil
}

// EffortSpan is when an effort's first attempt started and when its last work or check ended (Unix ms), 0 for none.
func (s *Store) EffortSpan(ctx context.Context, effort int64) (started, finished int64, err error) {
	var checked int64
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(NULLIF(a.started, 0)), 0), COALESCE(MAX(a.finished), 0),
		(SELECT COALESCE(MAX(finished), 0) FROM stages WHERE effort = ?1) FROM attempts a
		JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?1`, effort).Scan(&started, &finished, &checked)
	return started, max(finished, checked), err
}
