package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"
)

// Only declared fixture values and the sandbox configuration that exposes them
// affect a recheck. Updating another feedback variable or reordering names does not.
func verifierInputsChanged(before, after Project) bool {
	declared := func(p Project) map[string]string {
		env := make(map[string]string, len(p.RequiredFeedbackEnv))
		for _, name := range p.RequiredFeedbackEnv {
			env[name] = p.FeedbackEnv[name]
		}
		return env
	}
	return !maps.Equal(declared(before), declared(after)) || len(after.RequiredFeedbackEnv) > 0 &&
		(before.VerifyInCopy != after.VerifyInCopy || before.Sandbox != sandboxMode(after) || before.DockerImage != after.DockerImage ||
			before.DockerNetwork != dockerNetwork(after) || before.DockerSELinux != after.DockerSELinux || !slices.Equal(before.DockerMounts, after.DockerMounts) || !slices.Equal(before.Toolchains, after.Toolchains))
}

// The failed stage must still be the task's current halt on the approved queue.
// A failed merge discarded its candidate tree. Replaying that tree would need a
// separate merge verification, so only baseline/worker and task verify can recheck.
const haltedInputStages = ` FROM tasks t JOIN queues q ON q.id=t.queue JOIN efforts e ON e.id=q.effort
	JOIN attempts a ON a.id=(SELECT max(id) FROM attempts WHERE task=t.id)
	JOIN stages s ON s.id=(SELECT max(id) FROM stages WHERE attempt=a.id)
	WHERE e.status='running' AND q.status='approved' AND q.hash=s.queue_hash
	AND a.outcome='abandoned' AND s.state='done' AND s.outcome='infra:verify_environment'
	AND s.role IN ('worker','verify') AND NOT EXISTS(SELECT 1 FROM overrides WHERE task=t.id)
	AND NOT EXISTS(SELECT 1 FROM task_resets WHERE task=t.id AND after_attempt_id>=a.id)`

// Enqueue one durable check per existing environment halt in the same transaction
// as the edit. The audit rows contain IDs only.
func requestInputRechecks(ctx context.Context, tx *sql.Tx, actor, project string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO events(ts,actor,action,subject_type,subject_id)
		SELECT ?,?,'requested','verify_input_recheck',CAST(s.id AS TEXT)`+haltedInputStages+` AND e.project=?`, nowMS(), actor, project)
	return err
}

type InputRecheck struct {
	Request, Stage, Attempt, Effort int64
	Project, Role                   string
}

const currentInputRequest = ` AND r.id=(SELECT max(id) FROM events WHERE subject_type=r.subject_type AND subject_id=r.subject_id)`

func (s *Store) PendingInputRechecks(ctx context.Context) ([]InputRecheck, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.subject_id,s.attempt,q.effort,e.project,s.role
		FROM events r JOIN stages s ON s.id=CAST(r.subject_id AS INTEGER) JOIN attempts a ON a.id=s.attempt
		JOIN tasks t ON t.id=a.task JOIN queues q ON q.id=t.queue JOIN efforts e ON e.id=q.effort
		WHERE r.subject_type='verify_input_recheck' AND r.action='requested'`+currentInputRequest+`
		AND EXISTS (SELECT 1`+haltedInputStages+` AND s.id=CAST(r.subject_id AS INTEGER))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InputRecheck
	for rows.Next() {
		var r InputRecheck
		if err := rows.Scan(&r.Request, &r.Stage, &r.Attempt, &r.Effort, &r.Project, &r.Role); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) FinishInputRecheck(ctx context.Context, r InputRecheck, passed bool) error {
	action := "unavailable"
	if passed {
		action = "restored"
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO events(ts,actor,action,subject_type,subject_id)
			SELECT ?,'system',?,r.subject_type,r.subject_id FROM events r WHERE r.id=?`+currentInputRequest, nowMS(), action, r.Request)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 && passed {
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET waiting_reason='' WHERE id=(SELECT task FROM attempts WHERE id=?)
				AND waiting_reason=(SELECT raw_output FROM stages WHERE id=?) AND ?=(SELECT max(id) FROM attempts WHERE task=tasks.id)`, r.Attempt, r.Stage, r.Attempt)
		}
		return err
	})
}
