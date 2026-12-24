// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// NeedsRepairTask is a task in the needs-repair state together with the worktree
// state check failure recorded for it (FR6, D9).
type NeedsRepairTask struct {
	Task   model.Task
	Reason string
}

// SetNeedsRepair records the reason a task is in the needs-repair state (D9,
// migration 74). The reason stays on the task until ClearNeedsRepair is called
// or a later retry clean succeeds.
func (s *Store) SetNeedsRepair(ctx context.Context, taskID int64, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET needs_repair_reason = ? WHERE id = ?`, reason, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("task %d: %w", taskID, ErrNotFound)
	}
	return nil
}

// NeedsRepairTasks returns the tasks whose needs-repair reason is set, each with
// its stored reason so callers can show why the task is parked. When an effort
// id is given the result is limited to that effort.
func (s *Store) NeedsRepairTasks(ctx context.Context, effort ...int64) ([]NeedsRepairTask, error) {
	query := `SELECT t.id, t.needs_repair_reason FROM tasks t JOIN queues q ON q.id = t.queue WHERE t.needs_repair_reason <> ''`
	var args []any
	if len(effort) > 0 && effort[0] != 0 {
		query += ` AND q.effort = ?`
		args = append(args, effort[0])
	}
	query += ` ORDER BY t.id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type ref struct {
		id     int64
		reason string
	}
	var refs []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.id, &r.reason); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]NeedsRepairTask, 0, len(refs))
	for _, r := range refs {
		tk, err := s.GetTask(ctx, r.id)
		if err != nil {
			return nil, err
		}
		out = append(out, NeedsRepairTask{Task: tk, Reason: r.reason})
	}
	return out, nil
}

// ClearNeedsRepair clears the needs-repair reason so the task can run again
// (AC8).
func (s *Store) ClearNeedsRepair(ctx context.Context, taskID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET needs_repair_reason = '' WHERE id = ?`, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("task %d: %w", taskID, ErrNotFound)
	}
	return nil
}
