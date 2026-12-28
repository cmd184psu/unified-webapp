package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A group of files is closed by one task, whose key is the group's name. It waits for every part of the group
// and names all of their files, also those that were added while the group was built.

// joinClosing makes the closing tasks of a queue wait for new parts and take over their files.
func joinClosing(ctx context.Context, tx *sql.Tx, queue int64, defs []model.TaskDef) error {
	for _, d := range defs {
		if d.Cluster == "" || d.ClosesCluster() {
			continue
		}
		closing, err := closingTask(ctx, tx, queue, d.Cluster)
		if err != nil || closing == 0 {
			return err
		}
		if err := addTaskDep(ctx, tx, queue, closing, d.Key); err != nil {
			return err
		}
		if _, err := addFiles(ctx, tx, closing, d.FilesTouched); err != nil {
			return err
		}
	}
	return nil
}

// closingTask is the id of the task that closes a group, or 0 when the queue has none.
func closingTask(ctx context.Context, tx *sql.Tx, queue int64, cluster string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE queue = ? AND task_key = ? AND part IN (?, ?)`, queue, cluster, model.PartClose, model.PartCheck).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// closingOf is the closing task of the group a task is a part of, or 0.
func closingOf(ctx context.Context, tx *sql.Tx, task int64) (int64, error) {
	var queue int64
	var cluster, part string
	if err := tx.QueryRowContext(ctx, `SELECT queue, cluster, part FROM tasks WHERE id = ?`, task).Scan(&queue, &cluster, &part); err != nil {
		return 0, err
	}
	if cluster == "" || part == model.PartClose || part == model.PartCheck {
		return 0, nil
	}
	return closingTask(ctx, tx, queue, cluster)
}

// addFiles adds files to the ones a task may change and returns those that are new.
func addFiles(ctx context.Context, tx *sql.Tx, task int64, files []string) ([]string, error) {
	var js string
	if err := tx.QueryRowContext(ctx, `SELECT files_touched_json FROM tasks WHERE id = ?`, task).Scan(&js); err != nil {
		return nil, err
	}
	var cur, added []string
	if err := json.Unmarshal([]byte(js), &cur); err != nil {
		return nil, err
	}
	for _, f := range files {
		if !slices.Contains(cur, f) {
			cur, added = append(cur, f), append(added, f)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE tasks SET files_touched_json = ? WHERE id = ?`, jsonList(cur), task)
	return added, err
}
