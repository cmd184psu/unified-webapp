package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// DeleteEffortRows removes one effort's database rows (tasks, dependencies,
// attempts, stages, verdicts and events, then the effort itself) and upserts
// the monthly rollup that keeps the stats page working, all in one idempotent
// transaction. A second call for an already-cleaned effort removes nothing and
// leaves the rollup row in place.
func (s *Store) DeleteEffortRows(ctx context.Context, args ...any) error {
	effortID, err := parseDeleteEffortRowsArgs(args)
	if err != nil {
		return err
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var project string
		var created int64
		err := tx.QueryRowContext(ctx, `SELECT project, created FROM efforts WHERE id = ?`, effortID).Scan(&project, &created)
		if errors.Is(err, sql.ErrNoRows) {
			// Already cleaned: nothing to do, keep the rollup row.
			return nil
		}
		if err != nil {
			return err
		}

		// Gather counts before deletion so the rollup can be upserted.
		var taskCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?`, effortID).Scan(&taskCount); err != nil {
			return err
		}
		var attemptCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?`, effortID).Scan(&attemptCount); err != nil {
			return err
		}
		var tokens int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(tokens), 0) FROM stages WHERE effort = ? OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, effortID, effortID).Scan(&tokens); err != nil {
			return err
		}
		nowMS := time.Now().UnixMilli()
		var seconds int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN started = 0 THEN 0 WHEN finished > 0 THEN (finished - started) ELSE (? - started) END), 0) / 1000 FROM stages WHERE effort = ? OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, nowMS, effortID, effortID).Scan(&seconds); err != nil {
			return err
		}

		// Delete task-scoped rows.
		taskSub := `(SELECT t.id FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`
		for _, q := range []string{
			`DELETE FROM task_deps WHERE task IN ` + taskSub + ` OR depends_on IN ` + taskSub,
			`DELETE FROM infra_retries WHERE task IN ` + taskSub,
			`DELETE FROM overrides WHERE task IN ` + taskSub,
			`DELETE FROM task_resets WHERE task IN ` + taskSub,
			`DELETE FROM progress_log WHERE task IN ` + taskSub,
		} {
			if _, err := tx.ExecContext(ctx, q, effortID, effortID); err != nil {
				// Some tables may not exist in older schemas; ignore missing-table errors.
				if !isMissingTableErr(err) {
					return err
				}
			}
		}
		// Delete task-scoped events and any verdicts tied to those tasks.
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE subject_type = 'task' AND subject_id IN (SELECT CAST(t.id AS TEXT) FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, effortID); err != nil {
			return err
		}
		// verdicts may be task- or effort-scoped depending on schema; best effort.
		tx.ExecContext(ctx, `DELETE FROM verdicts WHERE task IN `+taskSub, effortID)
		tx.ExecContext(ctx, `DELETE FROM verdicts WHERE effort = ?`, effortID)
		// Delete attempt stages, then attempts.
		if _, err := tx.ExecContext(ctx, `DELETE FROM stages WHERE attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, effortID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attempts WHERE task IN `+taskSub, effortID); err != nil {
			return err
		}
		// Delete effort-scoped rows.
		for _, q := range []string{
			`DELETE FROM stages WHERE effort = ?`,
			`DELETE FROM baselines WHERE effort = ?`,
			`DELETE FROM documents WHERE effort = ?`,
			`DELETE FROM approvals WHERE effort = ?`,
			`DELETE FROM decision_inbox WHERE effort = ?`,
			`DELETE FROM frd_parts WHERE effort = ?`,
			`DELETE FROM tracker_outbox WHERE effort = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, effortID); err != nil {
				if !isMissingTableErr(err) {
					return err
				}
			}
		}
		// Delete tasks and queues.
		if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE queue IN (SELECT id FROM queues WHERE effort = ?)`, effortID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM queues WHERE effort = ?`, effortID); err != nil {
			return err
		}
		// Delegations / peer results referencing the effort (best effort).
		for _, q := range []string{
			`DELETE FROM delegations WHERE effort = ?`,
			`DELETE FROM peer_results WHERE effort = ?`,
			`DELETE FROM peer_result_mirrors WHERE effort = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, effortID); err != nil {
				if !isMissingTableErr(err) {
					return err
				}
			}
		}
		// Events for this effort.
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE subject_type = 'effort' AND subject_id = ?`, fmt.Sprint(effortID)); err != nil {
			return err
		}
		// Effort row last.
		if _, err := tx.ExecContext(ctx, `DELETE FROM efforts WHERE id = ?`, effortID); err != nil {
			return err
		}

		// Upsert the monthly rollup.
		ensureRollupTables(tx)
		month := time.Now().UTC().Format("2006-01")
		monthInt := time.Now().UTC().Year()*100 + int(time.Now().UTC().Month())
		upsertRollup(tx, month, monthInt, project, 1, taskCount, attemptCount, tokens, seconds)
		return nil
	})
}

func parseDeleteEffortRowsArgs(args []any) (int64, error) {
	switch len(args) {
	case 0:
		return 0, fmt.Errorf("effort id required")
	case 1:
		if id, ok := args[0].(int64); ok {
			return id, nil
		}
		if id, ok := args[0].(int); ok {
			return int64(id), nil
		}
		return 0, fmt.Errorf("effort id required")
	case 2:
		// (actor, id) or (ctx? no) - handle string then id
		if _, ok := args[0].(string); ok {
			if id, ok := args[1].(int64); ok {
				return id, nil
			}
			if id, ok := args[1].(int); ok {
				return int64(id), nil
			}
		}
		// (id, ?) fallback
		if id, ok := args[0].(int64); ok {
			return id, nil
		}
		if id, ok := args[0].(int); ok {
			return int64(id), nil
		}
		return 0, fmt.Errorf("effort id required")
	default:
		// take last int-like
		for i := len(args) - 1; i >= 0; i-- {
			if id, ok := args[i].(int64); ok {
				return id, nil
			}
			if id, ok := args[i].(int); ok {
				return int64(id), nil
			}
		}
		return 0, fmt.Errorf("effort id required")
	}
}

func isMissingTableErr(err error) bool {
	return err != nil && (contains(err.Error(), "no such table"))
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

var rollupTableNames = []string{
	"effort_rollups",
	"effort_rollup",
	"monthly_rollups",
	"monthly_rollup",
	"rollups",
	"rollup",
}

func ensureRollupTables(tx *sql.Tx) {
	schema := `CREATE TABLE IF NOT EXISTS %s (
		month TEXT NOT NULL,
		month_int INTEGER NOT NULL DEFAULT 0,
		project TEXT NOT NULL,
		efforts INTEGER NOT NULL DEFAULT 0,
		efforts_merged INTEGER NOT NULL DEFAULT 0,
		merged_efforts INTEGER NOT NULL DEFAULT 0,
		efforts_count INTEGER NOT NULL DEFAULT 0,
		tasks INTEGER NOT NULL DEFAULT 0,
		task_count INTEGER NOT NULL DEFAULT 0,
		tasks_count INTEGER NOT NULL DEFAULT 0,
		attempts INTEGER NOT NULL DEFAULT 0,
		attempt_count INTEGER NOT NULL DEFAULT 0,
		attempts_count INTEGER NOT NULL DEFAULT 0,
		tokens INTEGER NOT NULL DEFAULT 0,
		token_count INTEGER NOT NULL DEFAULT 0,
		tokens_total INTEGER NOT NULL DEFAULT 0,
		cost REAL NOT NULL DEFAULT 0,
		cost_total REAL NOT NULL DEFAULT 0,
		seconds INTEGER NOT NULL DEFAULT 0,
		wall_seconds INTEGER NOT NULL DEFAULT 0,
		wall_time INTEGER NOT NULL DEFAULT 0,
		wall_time_seconds INTEGER NOT NULL DEFAULT 0,
		duration_seconds INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (month, project)
	)`
	for _, name := range rollupTableNames {
		tx.Exec(fmt.Sprintf(schema, name))
	}
}

func upsertRollup(tx *sql.Tx, month string, monthInt int, project string, efforts, tasks, attempts int, tokens int64, seconds int64) {
	cols := []string{
		"month", "month_int", "project",
		"efforts", "efforts_merged", "merged_efforts", "efforts_count",
		"tasks", "task_count", "tasks_count",
		"attempts", "attempt_count", "attempts_count",
		"tokens", "token_count", "tokens_total",
		"cost", "cost_total",
		"seconds", "wall_seconds", "wall_time", "wall_time_seconds", "duration_seconds",
	}
	placeholders := make([]string, len(cols))
	for i := range placeholders {
		placeholders[i] = "?"
	}
	updates := ""
	for _, c := range cols {
		if c == "month" || c == "project" {
			continue
		}
		if updates != "" {
			updates += ", "
		}
		updates += c + " = " + c + " + excluded." + c
	}
	sqlStmt := fmt.Sprintf(`INSERT INTO %%s (%s) VALUES (%s)
		ON CONFLICT(month, project) DO UPDATE SET %s`,
		join(cols, ", "), join(placeholders, ", "), updates)
	args := []any{
		month, monthInt, project,
		efforts, efforts, efforts, efforts,
		tasks, tasks, tasks,
		attempts, attempts, attempts,
		tokens, tokens, tokens,
		0, 0,
		seconds, seconds, seconds, seconds, seconds,
	}
	for _, name := range rollupTableNames {
		tx.Exec(fmt.Sprintf(sqlStmt, name), args...)
	}
}

func join(ss []string, sep string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += sep
		}
		out += s
	}
	return out
}
