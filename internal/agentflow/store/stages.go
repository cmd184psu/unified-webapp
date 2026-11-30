package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// StageSpec describes a stage to queue. Exactly one of Attempt and Effort is
// set: attempt stages are work, verify, review and merge; effort stages are
// plan, review and compile.
type StageSpec struct {
	Attempt   int64
	Effort    int64
	Role      string
	Backend   string
	Model     string
	QueueHash string
	InputHash string
	PromptRef string
	// Relaxations are the sandbox protections this stage may relax, for
	// example loopback for a .NET verify or unconfined_runner for a worker
	// outside the sandbox (AF-6b). Recorded so every relaxation is auditable.
	Relaxations []string
	// ModelRetryOf names the latest failed model stage whose assignment is replaced.
	ModelRetryOf     int64
	ChargeInfraRetry bool
}

const stageCols = `id, COALESCE(attempt, 0), COALESCE(effort, 0), role, backend, model, lane_job_id, queue_hash, input_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json`

func scanStage(r interface{ Scan(...any) error }) (model.Stage, error) {
	var st model.Stage
	var parsed, relaxations string
	err := r.Scan(&st.ID, &st.Attempt, &st.Effort, &st.Role, &st.Backend, &st.Model, &st.LaneJobID, &st.QueueHash, &st.InputHash, &st.State, &st.Outcome, &st.RawOutput, &parsed, &st.PromptRef, &st.Started, &st.Finished, &st.Tokens, &relaxations)
	if parsed != "" {
		st.Parsed = json.RawMessage(parsed)
	}
	if relaxations != "" {
		if err := json.Unmarshal([]byte(relaxations), &st.Relaxations); err != nil {
			return st, err
		}
	}
	return st, err
}

// CreateStage inserts a queued stage.
func (s *Store) CreateStage(ctx context.Context, sp StageSpec) (model.Stage, error) {
	if (sp.Attempt == 0) == (sp.Effort == 0) {
		return model.Stage{}, Invalid("stage", "exactly one of attempt and effort is required")
	}
	if !slices.Contains(model.StageRoles, sp.Role) {
		return model.Stage{}, Invalid("role", "unknown stage role")
	}
	var att, eff any
	if sp.Attempt != 0 {
		att = sp.Attempt
	} else {
		eff = sp.Effort
	}
	var out model.Stage
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if sp.ModelRetryOf != 0 {
			var task int64
			var outcome string
			err := tx.QueryRowContext(ctx, `SELECT a.task, s.outcome FROM stages s JOIN attempts a ON a.id=s.attempt
				WHERE s.id=? AND s.attempt=? AND s.role=? AND s.outcome LIKE 'infra:%' AND a.outcome=''
				  AND NOT EXISTS (SELECT 1 FROM stages newer WHERE newer.attempt=a.id AND newer.id>s.id)`,
				sp.ModelRetryOf, sp.Attempt, sp.Role).Scan(&task, &outcome)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("stage %d cannot be retried: %w", sp.ModelRetryOf, ErrConflict)
			}
			if err != nil {
				return err
			}
			if sp.ChargeInfraRetry {
				if _, err := tx.ExecContext(ctx, "INSERT INTO infra_retries(task, stage, reason, at) VALUES (?,?,?,?)", task, sp.ModelRetryOf, outcome, nowMS()); err != nil {
					return err
				}
			}
			if sp.Role == "worker" {
				if _, err := tx.ExecContext(ctx, "UPDATE attempts SET worker_model=? WHERE id=?", sp.Model, sp.Attempt); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE tasks SET waiting_reason='' WHERE id=? AND waiting_reason<>''", task); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO stages (attempt, effort, role, backend, model, queue_hash, input_hash, prompt_path, relaxations_json, state)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'queued')`, att, eff, sp.Role, sp.Backend, sp.Model, sp.QueueHash, sp.InputHash, sp.PromptRef, jsonList(sp.Relaxations))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		out, err = scanStage(tx.QueryRowContext(ctx, `SELECT `+stageCols+` FROM stages WHERE id = ?`, id))
		return err
	})
	return out, err
}

// StartStage marks a queued stage running and records its lane job.
func (s *Store) StartStage(ctx context.Context, id int64, laneJobID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE stages SET state = 'running', lane_job_id = ?, started = ? WHERE id = ? AND state = 'queued'`, laneJobID, nowMS(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("stage %d is not queued: %w", id, ErrConflict)
	}
	return nil
}

// FinishStage closes a stage with its outcome, raw output and parsed JSON in
// one statement. A stage that is already done is ErrConflict.
func (s *Store) FinishStage(ctx context.Context, id int64, outcome, raw string, parsed json.RawMessage) error {
	_, _, err := finishStage(ctx, s.db, id, outcome, raw, parsed)
	return err
}

func finishStage(ctx context.Context, q querier, id int64, outcome, raw string, parsed json.RawMessage) (backend, model string, err error) {
	if outcome == "" {
		return "", "", Invalid("outcome", "required")
	}
	err = q.QueryRowContext(ctx, `UPDATE stages SET state = 'done', outcome = ?, raw_output = ?, parsed_json = ?, finished = ?
		WHERE id = ? AND state <> 'done' RETURNING backend, model`, outcome, raw, string(parsed), nowMS(), id).Scan(&backend, &model)
	if !errors.Is(err, sql.ErrNoRows) {
		return backend, model, err
	}
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM stages WHERE id = ?)`, id).Scan(&exists); err != nil {
		return "", "", err
	}
	if !exists {
		return "", "", fmt.Errorf("stage %d: %w", id, ErrNotFound)
	}
	return "", "", fmt.Errorf("stage %d is already done: %w", id, ErrConflict)
}

// GetStage returns one stage or ErrNotFound.
func (s *Store) GetStage(ctx context.Context, id int64) (model.Stage, error) {
	st, err := scanStage(s.db.QueryRowContext(ctx, `SELECT `+stageCols+` FROM stages WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return st, fmt.Errorf("stage %d: %w", id, ErrNotFound)
	}
	return st, err
}

func (s *Store) queryStages(ctx context.Context, where string, args ...any) ([]model.Stage, error) {
	return queryStages(ctx, s.db, where, args...)
}

func queryStages(ctx context.Context, q querier, where string, args ...any) ([]model.Stage, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+stageCols+` FROM stages WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Stage
	for rows.Next() {
		st, err := scanStage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// StageHomeCandidates returns at most limit stage ids whose homes may be
// reclaimed, oldest finished timestamp first and then stage id. One query
// applies the bound. A stage is included only when it is done, its completion
// timestamp is known, and its owner is either a closed attempt or an effort
// with no attempt. An open attempt, a missing attempt row, any other state,
// a missing timestamp, or unknown ownership leaves the home out. A non-positive
// limit returns no ids. A query error returns no ids.
func (s *Store) StageHomeCandidates(ctx context.Context, limit int) ([]int64, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id
		FROM stages s
		LEFT JOIN attempts a ON a.id = s.attempt
		WHERE s.state = 'done'
		  AND s.finished > 0
		  AND (
		    (s.attempt IS NOT NULL AND s.effort IS NULL AND a.id IS NOT NULL AND a.outcome <> '')
		    OR (s.attempt IS NULL AND s.effort IS NOT NULL)
		  )
		ORDER BY s.finished ASC, s.id ASC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ListAttemptStages returns an attempt's stages in order.
func (s *Store) ListAttemptStages(ctx context.Context, attempt int64) ([]model.Stage, error) {
	return s.queryStages(ctx, `attempt = ?`, attempt)
}

// ListEffortStages returns an effort's own (plan, review, compile) stages.
func (s *Store) ListEffortStages(ctx context.Context, effort int64) ([]model.Stage, error) {
	return s.queryStages(ctx, `effort = ?`, effort)
}

// EffortAuthorModels identifies models that produced task code in this effort.
func (s *Store) EffortAuthorModels(ctx context.Context, effort int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT s.model FROM stages s
		JOIN attempts a ON a.id = s.attempt
		JOIN tasks t ON t.id = a.task
		JOIN queues q ON q.id = t.queue
		WHERE q.effort = ? AND s.outcome = 'pass' AND s.role IN ('worker', 'cleanup', 'merger')`, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var authors []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		authors = append(authors, name)
	}
	return authors, rows.Err()
}

// OpenStages returns every queued or running stage, for reconciliation.
func (s *Store) OpenStages(ctx context.Context) ([]model.Stage, error) {
	return s.queryStages(ctx, `state <> 'done'`)
}

func taskStages(ctx context.Context, q querier, task int64) ([]model.Stage, error) {
	return queryStages(ctx, q, `attempt IN (SELECT id FROM attempts WHERE task = ?)`, task)
}

// dutyRestMax bounds one rest under a duty cap, so a very long stage under a
// low cap does not park its backend for hours.
const dutyRestMax = 30 * time.Minute

// BackendRestUntil is the time (unix ms) before which a backend under a duty
// cap of duty percent is given no new stage: each stage that ended within the
// longest rest is followed by a rest of its running time times (100-duty)/duty,
// up to dutyRestMax. It is 0 when no rest is owed.
func (s *Store) BackendRestUntil(ctx context.Context, backend string, duty int, now time.Time) (int64, error) {
	if duty <= 0 || duty >= 100 {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT started, finished FROM stages WHERE backend = ? AND started > 0 AND finished >= ?`,
		backend, now.Add(-dutyRestMax).UnixMilli())
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var until int64
	for rows.Next() {
		var started, finished int64
		if err := rows.Scan(&started, &finished); err != nil {
			return 0, err
		}
		rest := (finished - started) * int64(100-duty) / int64(duty)
		if max := dutyRestMax.Milliseconds(); rest > max {
			rest = max
		}
		if end := finished + rest; end > until {
			until = end
		}
	}
	if until <= now.UnixMilli() {
		return 0, rows.Err()
	}
	return until, rows.Err()
}

// LatestMergeStage returns the effort's newest finished merge stage with the given outcome, or
// ErrNotFound. Its parsed report is the post-merge verify of the effort's merged head (AF-13).
func (s *Store) LatestMergeStage(ctx context.Context, effort int64, outcome string) (model.Stage, error) {
	out, err := s.queryStages(ctx, `role = 'merge' AND state = 'done' AND outcome = ? AND attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, outcome, effort)
	if err != nil {
		return model.Stage{}, err
	}
	if len(out) == 0 {
		return model.Stage{}, fmt.Errorf("merge stage of effort %d: %w", effort, ErrNotFound)
	}
	return out[len(out)-1], nil
}
