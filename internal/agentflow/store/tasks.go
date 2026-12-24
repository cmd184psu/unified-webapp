package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// GetTask returns one stored task or ErrNotFound.
func (s *Store) GetTask(ctx context.Context, id int64) (model.Task, error) {
	var queue int64
	if err := s.db.QueryRowContext(ctx, `SELECT queue FROM tasks WHERE id = ?`, id).Scan(&queue); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Task{}, fmt.Errorf("task %d: %w", id, ErrNotFound)
		}
		return model.Task{}, err
	}
	ts, err := loadTasks(ctx, s.db, queue)
	if err != nil {
		return model.Task{}, err
	}
	for _, t := range ts {
		if t.ID == id {
			return t, nil
		}
	}
	return model.Task{}, fmt.Errorf("task %d: %w", id, ErrNotFound)
}

// ListTasks returns the effort's tasks, or ErrNotFound without a queue.
func (s *Store) ListTasks(ctx context.Context, effort int64) ([]model.Task, error) {
	_, qid, err := loadQueue(ctx, s.db, effort)
	if err != nil {
		return nil, err
	}
	return loadTasks(ctx, s.db, qid)
}

// ListQueueTasks returns the tasks of one queue by queue id, for callers that
// hold a task (which knows its queue) and not the effort.
func (s *Store) ListQueueTasks(ctx context.Context, queue int64) ([]model.Task, error) {
	return loadTasks(ctx, s.db, queue)
}

// SetWaitingReason sets (or with "" clears) the task's mutable waiting reason,
// shown when the dispatcher cannot place it (SV3).
func (s *Store) SetWaitingReason(ctx context.Context, taskID int64, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET waiting_reason = ? WHERE id = ?`, reason, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("task %d: %w", taskID, ErrNotFound)
	}
	return nil
}

// HoldTask sets the waiting reason of a task that is held after an attempt. It does nothing and answers false when
// somebody has had the task tried again since.
func (s *Store) HoldTask(ctx context.Context, taskID, attemptID int64, reason string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET waiting_reason = ? WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM task_resets WHERE task = tasks.id AND after_attempt_id >= ?)`, reason, taskID, attemptID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func requireTask(ctx context.Context, tx *sql.Tx, id int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("task %d: %w", id, ErrNotFound)
	}
	return nil
}

// OverrideTask marks a task passed by a human decision. A second override is
// ErrConflict.
func (s *Store) OverrideTask(ctx context.Context, actor string, taskID int64, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return Invalid("reason", "required")
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireTask(ctx, tx, taskID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM overrides WHERE task = ?`, taskID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("task %d is already overridden: %w", taskID, ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO overrides (task, actor, reason, at) VALUES (?, ?, ?, ?)`, taskID, actor, reason, nowMS()); err != nil {
			return err
		}
		_, err := AppendEvent(tx, actor, "task.override", "task", fmt.Sprint(taskID), map[string]any{"reason": reason})
		return err
	})
}

// ResetTask inserts a task_resets epoch: attempts and infra retries recorded
// so far stop counting toward the task's status, and any attempt still open is
// closed as abandoned so a new one can start. Only a halted task can be reset
// (ErrConflict otherwise). clean asks the engine to remove the worktree.
func (s *Store) ResetTask(ctx context.Context, actor string, taskID int64, clean bool, lim model.Limits) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireTask(ctx, tx, taskID); err != nil {
			return err
		}
		in, err := taskInput(ctx, tx, model.Task{ID: taskID})
		if err != nil {
			return err
		}
		if st := model.DeriveTaskStatus(in, nil, lim); !st.Halted() {
			return fmt.Errorf("task %d is %s, not halted: %w", taskID, st, ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE attempts SET outcome = 'abandoned', finished = ? WHERE task = ? AND outcome = ''`, nowMS(), taskID); err != nil {
			return err
		}
		var att, inf int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM attempts WHERE task = ?`, taskID).Scan(&att); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM infra_retries WHERE task = ?`, taskID).Scan(&inf); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_resets (task, after_attempt_id, after_infra_id, clean, actor, at) VALUES (?, ?, ?, ?, ?, ?)`,
			taskID, att, inf, b2i(clean), actor, nowMS()); err != nil {
			return err
		}
		// An owner reset is the owner's decision to run the task again, so it
		// clears the needs repair reason (D9).
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET needs_repair_reason = '' WHERE id = ?`, taskID); err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "task.reset", "task", fmt.Sprint(taskID), map[string]any{"clean": clean})
		return err
	})
}

// RecordInfraRetry counts one infrastructure retry against the task.
func (s *Store) RecordInfraRetry(ctx context.Context, taskID, stageID int64, reason string) error {
	var stage any
	if stageID != 0 {
		stage = stageID
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO infra_retries (task, stage, reason, at) VALUES (?, ?, ?, ?)`, taskID, stage, reason, nowMS())
	return err
}

// AppendProgress adds a progress-log entry for a task (attemptID 0: none).
func (s *Store) AppendProgress(ctx context.Context, taskID, attemptID int64, entry string) error {
	var att any
	if attemptID != 0 {
		att = attemptID
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO progress_log (task, attempt, entry, at) VALUES (?, ?, ?, ?)`, taskID, att, entry, nowMS())
	return err
}

// ListProgress returns the task's last limit entries, oldest first.
func (s *Store) ListProgress(ctx context.Context, taskID int64, limit int) ([]string, error) {
	return s.listProgress(ctx, taskID, limit, false)
}

// ListCurrentProgress returns recent progress for the current reset epoch.
// Task-level entries have no attempt and survive an attempt reset.
func (s *Store) ListCurrentProgress(ctx context.Context, taskID int64, limit int) ([]string, error) {
	return s.listProgress(ctx, taskID, limit, true)
}

func (s *Store) listProgress(ctx context.Context, taskID int64, limit int, currentOnly bool) ([]string, error) {
	query := `SELECT id, entry FROM progress_log WHERE task = ?1`
	if currentOnly {
		query += ` AND (attempt IS NULL OR attempt > (
			SELECT COALESCE(MAX(after_attempt_id), 0) FROM task_resets WHERE task = ?1))`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT entry FROM (`+query+` ORDER BY id DESC LIMIT ?2) ORDER BY id`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecentProgressByTask returns the newest perTask progress entries of every
// task in the effort for each task's current reset epoch, oldest first, keyed by task key. The attention path uses
// it so its bounded notes scan is one query for the whole effort instead of one
// per task, and reads at most perTask rows per task.
func (s *Store) RecentProgressByTask(ctx context.Context, effort int64, perTask int) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT task_key, entry FROM (
			SELECT t.task_key, p.entry, ROW_NUMBER() OVER (PARTITION BY p.task ORDER BY p.id DESC) AS rn
			FROM progress_log p JOIN tasks t ON t.id = p.task JOIN queues q ON q.id = t.queue
			WHERE q.effort = ?
			  AND (p.attempt IS NULL OR p.attempt > COALESCE((SELECT MAX(after_attempt_id) FROM task_resets WHERE task = p.task), 0))
		) WHERE rn <= ? ORDER BY task_key, rn DESC`, effort, perTask)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var key, entry string
		if err := rows.Scan(&key, &entry); err != nil {
			return nil, err
		}
		out[key] = append(out[key], entry)
	}
	return out, rows.Err()
}

// SaveBaseline records the verify baseline captured for an effort.
func (s *Store) SaveBaseline(ctx context.Context, effort int64, commit, reportJSON string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO baselines (effort, commit_sha, report_json, at) VALUES (?, ?, ?, ?)`, effort, commit, reportJSON, nowMS())
	return err
}

// LatestBaseline returns the newest baseline's commit and report, or ErrNotFound.
func (s *Store) LatestBaseline(ctx context.Context, effort int64) (commit, reportJSON string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT commit_sha, report_json FROM baselines WHERE effort = ? ORDER BY id DESC LIMIT 1`, effort).Scan(&commit, &reportJSON)
	if errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("baseline of effort %d: %w", effort, ErrNotFound)
	}
	return
}

// taskInput gathers, for one task, what model.DeriveTaskStatus needs. Only
// t.ID, t.Key and t.DependsOn are used.
func taskInput(ctx context.Context, q querier, t model.Task) (model.TaskInput, error) {
	in := model.TaskInput{Key: t.Key, Deps: t.DependsOn}
	var err error
	if in.Attempts, err = listAttempts(ctx, q, t.ID); err != nil {
		return in, err
	}
	if in.Stages, err = taskStages(ctx, q, t.ID); err != nil {
		return in, err
	}
	if len(in.Stages) > 0 {
		last := in.Stages[len(in.Stages)-1]
		if last.Outcome == model.StageVerifyEnvironment {
			err = q.QueryRowContext(ctx, `SELECT COALESCE((SELECT CASE WHEN action='restored' THEN ? ELSE 0 END FROM events WHERE subject_type='verify_input_recheck' AND subject_id=CAST(? AS TEXT) ORDER BY id DESC LIMIT 1),0)`, last.ID, last.ID).Scan(&in.RestoredVerifierStage)
			if err != nil {
				return in, err
			}
		}
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM overrides WHERE task = ?`, t.ID).Scan(&n); err != nil {
		return in, err
	}
	in.Overridden = n > 0
	if in.Resets, err = taskResets(ctx, q, t.ID); err != nil {
		return in, err
	}
	if in.InfraIDs, err = infraIDs(ctx, q, t.ID); err != nil {
		return in, err
	}
	if err := q.QueryRowContext(ctx, `SELECT needs_repair_reason FROM tasks WHERE id = ?`, t.ID).Scan(&in.NeedsRepair); err != nil {
		return in, err
	}
	in.PeerWaiting, in.PeerIntegrated, err = peerTaskResult(ctx, q, t.ID)
	return in, err
}

func taskResets(ctx context.Context, q querier, task int64) ([]model.Reset, error) {
	rows, err := q.QueryContext(ctx, `SELECT after_attempt_id, after_infra_id FROM task_resets WHERE task = ? ORDER BY id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Reset
	for rows.Next() {
		var r model.Reset
		if err := rows.Scan(&r.AfterAttemptID, &r.AfterInfraID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func infraIDs(ctx context.Context, q querier, task int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM infra_retries WHERE task = ? ORDER BY id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// TaskInputs gathers the derivation inputs for every task of the effort's
// queue from one consistent snapshot. The reads are set-based (a fixed number
// of queries per effort) rather than one set per task: the per-task loops put
// GET /api/attention over its 2 s budget at production size.
func (s *Store) TaskInputs(ctx context.Context, effort int64) ([]model.TaskInput, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, qid, err := loadQueue(ctx, tx, effort)
	if err != nil {
		return nil, err
	}
	tasks, err := loadTasks(ctx, tx, qid)
	if err != nil {
		return nil, err
	}
	out := make([]model.TaskInput, len(tasks))
	byID := map[int64]int{}
	for i, t := range tasks {
		out[i] = model.TaskInput{Key: t.Key, Deps: t.DependsOn, NeedsRepair: t.NeedsRepairReason}
		byID[t.ID] = i
	}

	attempts, err := tx.QueryContext(ctx, `SELECT `+attemptCols+` FROM attempts
		WHERE task IN (SELECT id FROM tasks WHERE queue = ?) ORDER BY task, n, id`, qid)
	if err != nil {
		return nil, err
	}
	attemptTask := map[int64]int64{}
	for attempts.Next() {
		a, err := scanAttempt(attempts)
		if err != nil {
			attempts.Close()
			return nil, err
		}
		i, ok := byID[a.Task]
		if !ok {
			continue
		}
		out[i].Attempts = append(out[i].Attempts, a)
		attemptTask[a.ID] = a.Task
	}
	if err := closeRows(attempts); err != nil {
		return nil, err
	}

	stages, err := tx.QueryContext(ctx, `SELECT `+stageCols+` FROM stages
		WHERE attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task WHERE t.queue = ?) ORDER BY id`, qid)
	if err != nil {
		return nil, err
	}
	for stages.Next() {
		st, err := scanStage(stages)
		if err != nil {
			stages.Close()
			return nil, err
		}
		if task, ok := attemptTask[st.Attempt]; ok {
			out[byID[task]].Stages = append(out[byID[task]].Stages, st)
		}
	}
	if err := closeRows(stages); err != nil {
		return nil, err
	}

	overrides, err := tx.QueryContext(ctx, `SELECT task FROM overrides WHERE task IN (SELECT id FROM tasks WHERE queue = ?)`, qid)
	if err != nil {
		return nil, err
	}
	for overrides.Next() {
		var id int64
		if err := overrides.Scan(&id); err != nil {
			overrides.Close()
			return nil, err
		}
		if i, ok := byID[id]; ok {
			out[i].Overridden = true
		}
	}
	if err := closeRows(overrides); err != nil {
		return nil, err
	}

	resets, err := tx.QueryContext(ctx, `SELECT task, after_attempt_id, after_infra_id FROM task_resets
		WHERE task IN (SELECT id FROM tasks WHERE queue = ?) ORDER BY id`, qid)
	if err != nil {
		return nil, err
	}
	for resets.Next() {
		var id int64
		var r model.Reset
		if err := resets.Scan(&id, &r.AfterAttemptID, &r.AfterInfraID); err != nil {
			resets.Close()
			return nil, err
		}
		if i, ok := byID[id]; ok {
			out[i].Resets = append(out[i].Resets, r)
		}
	}
	if err := closeRows(resets); err != nil {
		return nil, err
	}

	infra, err := tx.QueryContext(ctx, `SELECT task, id FROM infra_retries
		WHERE task IN (SELECT id FROM tasks WHERE queue = ?) ORDER BY id`, qid)
	if err != nil {
		return nil, err
	}
	for infra.Next() {
		var task, id int64
		if err := infra.Scan(&task, &id); err != nil {
			infra.Close()
			return nil, err
		}
		if i, ok := byID[task]; ok {
			out[i].InfraIDs = append(out[i].InfraIDs, id)
		}
	}
	if err := closeRows(infra); err != nil {
		return nil, err
	}

	peers, err := tx.QueryContext(ctx, `SELECT l.task,
			MAX(CASE WHEN r.state <> 'integrated' THEN 1 ELSE 0 END),
			MAX(CASE WHEN l.delegated = 1 AND r.state = 'integrated' THEN 1 ELSE 0 END)
		FROM peer_result_tasks l JOIN peer_results r ON r.delegation = l.delegation
		WHERE l.task IN (SELECT id FROM tasks WHERE queue = ?) GROUP BY l.task`, qid)
	if err != nil {
		return nil, err
	}
	for peers.Next() {
		var id int64
		var waiting, integrated int
		if err := peers.Scan(&id, &waiting, &integrated); err != nil {
			peers.Close()
			return nil, err
		}
		if i, ok := byID[id]; ok {
			out[i].PeerWaiting = waiting != 0
			out[i].PeerIntegrated = integrated != 0
		}
	}
	if err := closeRows(peers); err != nil {
		return nil, err
	}

	var envTasks []int64
	for i := range out {
		if n := len(out[i].Stages); n > 0 && out[i].Stages[n-1].Outcome == model.StageVerifyEnvironment {
			envTasks = append(envTasks, out[i].Stages[n-1].ID)
		}
	}
	if len(envTasks) > 0 {
		args := make([]any, len(envTasks))
		for i, id := range envTasks {
			args[i] = id
		}
		placeholders := strings.Repeat("?, ", len(envTasks))
		placeholders = placeholders[:len(placeholders)-2]
		events, err := tx.QueryContext(ctx, `SELECT subject_id, action FROM events
			WHERE subject_type = 'verify_input_recheck' AND subject_id IN (`+placeholders+`) ORDER BY id`, args...)
		if err != nil {
			return nil, err
		}
		lastAction := map[string]string{}
		for events.Next() {
			var subject, action string
			if err := events.Scan(&subject, &action); err != nil {
				events.Close()
				return nil, err
			}
			lastAction[subject] = action
		}
		if err := closeRows(events); err != nil {
			return nil, err
		}
		for i := range out {
			if n := len(out[i].Stages); n > 0 && out[i].Stages[n-1].Outcome == model.StageVerifyEnvironment {
				id := out[i].Stages[n-1].ID
				if lastAction[fmt.Sprint(id)] == "restored" {
					out[i].RestoredVerifierStage = id
				}
			}
		}
	}
	return out, nil
}

// EffortAttempts lists every attempt of the effort's tasks, keyed by task id
// and ordered by attempt number. It is the batched read attention uses instead
// of one ListAttempts call per task.
func (s *Store) EffortAttempts(ctx context.Context, effort int64) (map[int64][]model.Attempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+attemptCols+` FROM attempts
		WHERE task IN (SELECT t.id FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?)
		ORDER BY task, n, id`, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]model.Attempt{}
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		out[a.Task] = append(out[a.Task], a)
	}
	return out, rows.Err()
}

// EffortAttemptStages lists the stages of every attempt of the effort's tasks,
// keyed by attempt id and ordered by stage id. It is the batched read attention
// uses instead of one ListAttemptStages call per attempt.
func (s *Store) EffortAttemptStages(ctx context.Context, effort int64) (map[int64][]model.Stage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+stageCols+` FROM stages
		WHERE attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)
		ORDER BY id`, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]model.Stage{}
	for rows.Next() {
		st, err := scanStage(rows)
		if err != nil {
			return nil, err
		}
		out[st.Attempt] = append(out[st.Attempt], st)
	}
	return out, rows.Err()
}

// TaskStatuses derives every task's status for the effort. Nothing is stored.
func (s *Store) TaskStatuses(ctx context.Context, effort int64, lim model.Limits) (map[string]model.Status, error) {
	in, err := s.TaskInputs(ctx, effort)
	if err != nil {
		return nil, err
	}
	return model.DeriveAll(in, lim), nil
}

// AllowTaskFiles adds files to a task's files_touched (AF-13: the owner allows files a worker
// asked for). Like an acceptance follow-up task, it changes the approved queue in place: the
// queue's hash, and so every stage already queued, stays valid.
func (s *Store) AllowTaskFiles(ctx context.Context, actor string, task int64, files []string) error {
	for _, f := range files {
		if f == "" || strings.HasPrefix(f, "/") || f == ".." || strings.HasPrefix(f, "../") {
			return Invalid("files", fmt.Sprintf("%q is not a path relative to the repository root", f))
		}
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var key string
		if err := tx.QueryRowContext(ctx, `SELECT task_key FROM tasks WHERE id = ?`, task).Scan(&key); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("task %d: %w", task, ErrNotFound)
		} else if err != nil {
			return err
		}
		added, err := addFiles(ctx, tx, task, files)
		if err != nil {
			return fmt.Errorf("task %s files_touched: %w", key, err)
		}
		if closing, err := closingOf(ctx, tx, task); err != nil {
			return err
		} else if closing != 0 {
			if _, err := addFiles(ctx, tx, closing, files); err != nil {
				return err
			}
		}
		_, err = AppendEvent(tx, actor, "task.files_allowed", "task", fmt.Sprint(task), map[string]any{"task": key, "files": added})
		return err
	})
}

// AmendTaskPrompt appends text to a task's prompt, which its worker and reviewer read (AF-13:
// a resolver's clarification or an out-of-scope finding). Like AllowTaskFiles it changes the
// approved queue in place.
func (s *Store) AmendTaskPrompt(ctx context.Context, actor string, task int64, text string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE tasks SET prompt = prompt || ? WHERE id = ?`, "\n\n"+strings.TrimSpace(text), task)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("task %d: %w", task, ErrNotFound)
		}
		_, err = AppendEvent(tx, actor, "task.prompt_amended", "task", fmt.Sprint(task), map[string]any{"text": text})
		return err
	})
}

// RewriteTaskPrompt replaces what a task says to do (T5). What it must achieve, its files and its place in
// the queue stay. The old text is kept in the event.
func (s *Store) RewriteTaskPrompt(ctx context.Context, actor string, task int64, text string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var old string
		if err := tx.QueryRowContext(ctx, `SELECT prompt FROM tasks WHERE id = ?`, task).Scan(&old); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("task %d: %w", task, ErrNotFound)
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET prompt = ? WHERE id = ?`, strings.TrimSpace(text), task); err != nil {
			return err
		}
		_, err := AppendEvent(tx, actor, "task.prompt_rewritten", "task", fmt.Sprint(task), map[string]any{"old": old})
		return err
	})
}

// AddTaskDeps makes a task wait for others of its queue (T2: it needs a file one of them writes). Like
// AllowTaskFiles it changes the approved queue in place. A wait that would close a circle is ErrConflict.
func (s *Store) AddTaskDeps(ctx context.Context, actor string, task int64, keys []string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var queue int64
		if err := tx.QueryRowContext(ctx, `SELECT queue FROM tasks WHERE id = ?`, task).Scan(&queue); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("task %d: %w", task, ErrNotFound)
		} else if err != nil {
			return err
		}
		for _, key := range keys {
			if err := addTaskDep(ctx, tx, queue, task, key); err != nil {
				return err
			}
		}
		_, err := AppendEvent(tx, actor, "task.waits_for", "task", fmt.Sprint(task), map[string]any{"tasks": keys})
		return err
	})
}

func addTaskDep(ctx context.Context, tx *sql.Tx, queue, task int64, key string) error {
	var dep int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE queue = ? AND task_key = ?`, queue, key).Scan(&dep); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("task %s: %w", key, ErrNotFound)
	} else if err != nil {
		return err
	}
	var circle int
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE above(id) AS (
		SELECT ? UNION SELECT d.depends_on FROM task_deps d JOIN above a ON d.task = a.id
	) SELECT COUNT(*) FROM above WHERE id = ?`, dep, task).Scan(&circle)
	if err != nil {
		return err
	}
	if circle > 0 {
		return fmt.Errorf("task %d cannot wait for %s, which waits for it: %w", task, key, ErrConflict)
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO task_deps (task, depends_on) VALUES (?, ?)`, task, dep)
	return err
}
