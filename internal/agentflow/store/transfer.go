// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Each outbound row is a durable admission fence. A draining attempt is
// allowed to finish its review/merge chain. New attempts cannot race the
// request, including when the dispatcher has already selected its task.
const transferMigration = `
ALTER TABLE efforts ADD COLUMN execution_peer TEXT NOT NULL DEFAULT '';
DROP INDEX idx_efforts_one_active;
CREATE UNIQUE INDEX idx_efforts_one_active ON efforts(project)
 WHERE execution_peer='' AND status NOT IN ('complete','abandoned','ready');
CREATE TABLE peer_transfer_access(peer TEXT NOT NULL,project TEXT NOT NULL,PRIMARY KEY(peer,project),FOREIGN KEY(peer,project) REFERENCES peer_project_access(peer,project) ON DELETE CASCADE);
CREATE TABLE peer_moves (
 id TEXT PRIMARY KEY, peer TEXT NOT NULL, project TEXT NOT NULL REFERENCES projects(slug) ON DELETE CASCADE,
 effort INTEGER NOT NULL, created INTEGER NOT NULL
);
CREATE TABLE peer_placements (
 project TEXT PRIMARY KEY REFERENCES projects(slug) ON DELETE CASCADE, request TEXT NOT NULL REFERENCES peer_moves(id) ON DELETE CASCADE
);
CREATE TABLE peer_placement_receipts(id TEXT PRIMARY KEY,peer TEXT NOT NULL,project TEXT NOT NULL,accepted INTEGER NOT NULL);
ALTER TABLE peer_moves ADD COLUMN placed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE peer_moves ADD COLUMN previous TEXT NOT NULL DEFAULT '';
CREATE TABLE delegations (
 id TEXT PRIMARY KEY, peer TEXT NOT NULL, project TEXT NOT NULL, effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
 source_effort INTEGER NOT NULL, remote_effort INTEGER NOT NULL DEFAULT 0, base_commit TEXT NOT NULL DEFAULT '',
 direction TEXT NOT NULL CHECK(direction IN ('in','out')), status TEXT NOT NULL,
 request TEXT NOT NULL, predecessor TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '',
 digest TEXT NOT NULL DEFAULT '', payload BLOB, created INTEGER NOT NULL
);
CREATE TABLE peer_checkpoint_keys(delegation TEXT NOT NULL REFERENCES delegations(id) ON DELETE CASCADE, tab TEXT NOT NULL, remote INTEGER NOT NULL, local INTEGER NOT NULL, PRIMARY KEY(delegation,tab,local), UNIQUE(delegation,tab,remote));
CREATE UNIQUE INDEX idx_transfer_out ON delegations(effort) WHERE direction='out' AND status IN ('draining','sending','running');
CREATE INDEX idx_transfer_request ON delegations(request,direction);
CREATE TRIGGER peer_place_new_effort AFTER INSERT ON efforts WHEN NEW.execution_peer='' BEGIN
 INSERT INTO delegations(id,peer,project,effort,source_effort,direction,status,request,created)
 SELECT lower(hex(randomblob(16))),m.peer,NEW.project,NEW.id,NEW.id,'out','draining',m.id,NEW.created
 FROM peer_placements p JOIN peer_moves m ON m.id=p.request WHERE p.project=NEW.project;
END;
CREATE TRIGGER peer_attempt_owner BEFORE INSERT ON attempts WHEN NEW.outcome='' AND EXISTS (
 SELECT 1 FROM tasks t JOIN queues q ON q.id=t.queue JOIN efforts e ON e.id=q.effort WHERE t.id=NEW.task AND (e.execution_peer<>'' OR EXISTS(SELECT 1 FROM delegations d WHERE d.effort=e.id AND d.direction='out' AND d.status IN ('draining','sending','running'))))
 BEGIN SELECT RAISE(ABORT,'effort assigned to peer'); END;
CREATE TRIGGER peer_stage_owner BEFORE INSERT ON stages WHEN NEW.state<>'done' AND EXISTS (
 SELECT 1 FROM delegations d WHERE d.direction='out'
 AND NOT (NEW.effort IS NOT NULL AND d.status='running' AND d.effort=NEW.effort AND NEW.role='merge' AND NEW.prompt_path GLOB ('peer-result:'||d.id||':[0-9]*') AND substr(NEW.prompt_path,46) NOT GLOB '*[^0-9]*')
 AND (d.effort=NEW.effort AND d.status IN ('draining','sending','running')
 OR d.status IN ('sending','running') AND d.effort=(SELECT q.effort FROM attempts a JOIN tasks t ON t.id=a.task JOIN queues q ON q.id=t.queue WHERE a.id=NEW.attempt)))
 BEGIN SELECT RAISE(ABORT,'effort assigned to peer'); END;
`

// PEER-2 identity: Effort is always local, SourceEffort always belongs
// to the sender of this handoff, RemoteEffort is the recipient's local ID.
type Delegation struct {
	ID           string `json:"id"`
	Peer         string `json:"peer"`
	Project      string `json:"project"`
	Effort       int64  `json:"effort"`
	SourceEffort int64  `json:"source_effort"`
	RemoteEffort int64  `json:"remote_effort"`
	BaseCommit   string `json:"base_commit"`
	Direction    string `json:"direction"`
	Status       string `json:"status"`
	Request      string `json:"request_id"`
	Predecessor  string `json:"predecessor,omitempty"`
	Detail       string `json:"blocker,omitempty"`
}

const transferCols = "id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,predecessor,detail"

func readDelegation(r interface{ Scan(...any) error }) (Delegation, error) {
	var d Delegation
	err := r.Scan(&d.ID, &d.Peer, &d.Project, &d.Effort, &d.SourceEffort, &d.RemoteEffort, &d.BaseCommit, &d.Direction, &d.Status, &d.Request, &d.Predecessor, &d.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}
func (s *Store) GetDelegation(ctx context.Context, id string) (Delegation, error) {
	return readDelegation(s.db.QueryRowContext(ctx, "SELECT "+transferCols+" FROM delegations WHERE id=?", id))
}
func (s *Store) TransferRows(ctx context.Context, request string) ([]Delegation, error) {
	query := "SELECT " + transferCols + " FROM delegations WHERE direction='out' AND request=? ORDER BY effort"
	var args = []any{request}
	if request == "" {
		query = "SELECT " + transferCols + " FROM delegations WHERE direction='out' AND status IN ('draining','sending') ORDER BY created,id"
		args = nil
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delegation{}
	for rows.Next() {
		d, err := readDelegation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
func (s *Store) TransferFenced(ctx context.Context, effort int64) (bool, error) {
	var b bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM delegations WHERE effort=? AND direction='out' AND status IN ('draining','sending','running'))", effort).Scan(&b)
	return b, err
}

// BeginMove installs all fences and the future placement in one transaction.
// A retried request cannot change its scope or reapply an older placement.
func (s *Store) BeginMove(ctx context.Context, actor, id, peer, project string, effort int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var p, j string
		var e int64
		err := tx.QueryRowContext(ctx, "SELECT peer,project,effort FROM peer_moves WHERE id=?", id).Scan(&p, &j, &e)
		if err == nil {
			if p != peer || j != project || e != effort {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO peer_moves(id,peer,project,effort,created) VALUES(?,?,?,?,?)", id, peer, project, effort, nowMS()); err != nil {
			return err
		}
		if effort != 0 {
			ef, err := requireEffort(ctx, tx, effort)
			if err != nil {
				return err
			}
			if ef.Project != project {
				return ErrNotFound
			}
			if ef.Status == "complete" || ef.Status == "abandoned" {
				return ErrConflict
			}
		}
		var unavailable bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM efforts e JOIN delegations d ON d.effort=e.id WHERE e.project=? AND (?=0 OR e.id=?) AND e.status NOT IN ('complete','abandoned') AND d.direction='out' AND d.status IN ('draining','sending','running') AND (d.peer<>? OR ?<>0))`, project, effort, effort, peer, effort).Scan(&unavailable)
		if err != nil {
			return err
		}
		if unavailable {
			return ErrConflict
		}
		if effort == 0 {
			var already bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM peer_placements WHERE project=?)", project).Scan(&already); err != nil {
				return err
			}
			if already {
				return ErrConflict
			}
			var pending bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM peer_moves WHERE project=? AND effort=0 AND placed=0 AND id<>?)", project, id).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrConflict
			}
			if _, err = tx.ExecContext(ctx, "UPDATE peer_moves SET previous=COALESCE((SELECT id FROM peer_placement_receipts WHERE project=? AND accepted=1 ORDER BY rowid DESC LIMIT 1),'') WHERE id=?", project, id); err != nil {
				return err
			}

			if _, err = tx.ExecContext(ctx, "INSERT INTO peer_placements VALUES(?,?) ON CONFLICT(project) DO UPDATE SET request=excluded.request", project, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO delegations(id,peer,project,effort,source_effort,direction,status,request,predecessor,created)
   SELECT lower(hex(randomblob(16))),?,e.project,e.id,e.id,'out','draining',?,
   COALESCE((SELECT d.id FROM delegations d WHERE d.effort=e.id AND d.direction='in' AND d.status='running' AND d.peer=? ORDER BY d.created DESC LIMIT 1),''),?
   FROM efforts e WHERE e.project=? AND (?=0 OR e.id=?) AND e.status NOT IN ('complete','abandoned')
   AND NOT EXISTS(SELECT 1 FROM delegations d WHERE d.effort=e.id AND d.direction='out' AND d.status IN ('draining','sending','running'))`, peer, id, peer, nowMS(), project, effort, effort)
		if err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "peer.move", "project", project, map[string]any{"request": id, "peer": peer, "effort": effort})
		return err
	})
}
func (s *Store) TransferIdle(ctx context.Context, effort int64) (bool, error) {
	var busy bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts a JOIN tasks t ON t.id=a.task JOIN queues q ON q.id=t.queue WHERE q.effort=? AND a.outcome='') OR EXISTS(SELECT 1 FROM stages WHERE effort=? AND state<>'done')`, effort, effort).Scan(&busy)
	return !busy, err
}
func (s *Store) TransferPayload(ctx context.Context, id string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRowContext(ctx, "SELECT payload FROM delegations WHERE id=? AND status='sending' AND direction='out'", id).Scan(&b)
	return b, err
}
func (s *Store) ConfirmTransfer(ctx context.Context, d Delegation, remote int64) error {
	if remote <= 0 {
		return Invalid("remote_effort", "positive effort required")
	}
	_, err := s.db.ExecContext(ctx, "UPDATE delegations SET status='running',remote_effort=?,detail='',payload=NULL WHERE id=? AND direction='out' AND status='sending'", remote, d.ID)
	return err
}
func (s *Store) TransferBlocker(ctx context.Context, id, code string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE delegations SET detail=? WHERE id=? AND status IN ('draining','sending')", code, id)
	return err
}

type ProjectPlacement struct {
	ID, Project, Previous string
	Peer                  string `json:"-"`
}

func (s *Store) PendingPlacements(ctx context.Context) ([]ProjectPlacement, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,project,previous,peer FROM peer_moves WHERE effort=0 AND placed=0 ORDER BY created")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectPlacement
	for rows.Next() {
		var p ProjectPlacement
		if err = rows.Scan(&p.ID, &p.Project, &p.Previous, &p.Peer); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) RecordPlacement(ctx context.Context, p ProjectPlacement) error {
	accepted := false
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var peer, project string
		err := tx.QueryRowContext(ctx, "SELECT peer,project,accepted FROM peer_placement_receipts WHERE id=?", p.ID).Scan(&peer, &project, &accepted)
		if err == nil {
			if peer != p.Peer || project != p.Project {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var current string
		err = tx.QueryRowContext(ctx, "SELECT request FROM peer_placements WHERE project=?", p.Project).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		accepted = current == p.Previous
		if accepted && current != "" {
			var safe bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_moves WHERE id=? AND peer=? AND placed=1) AND NOT EXISTS(SELECT 1 FROM delegations WHERE request=? AND status IN ('draining','sending'))`, current, p.Peer, current).Scan(&safe)
			if err != nil {
				return err
			}
			accepted = safe
		}
		if !accepted {
			_, err = tx.ExecContext(ctx, "INSERT INTO peer_placement_receipts VALUES(?,?,?,0)", p.ID, p.Peer, p.Project)
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM peer_placements WHERE project=?", p.Project); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO peer_placement_receipts VALUES(?,?,?,1)", p.ID, p.Peer, p.Project)
		return err
	})
	if err == nil && !accepted {
		return ErrConflict
	}
	return err
}

// Enforce immutability below every write path after an effort leaves this
// node. A return transaction switches the row to receiving before importing.
func transferSchema() string {
	var sql strings.Builder
	sql.WriteString(transferMigration)
	sql.WriteString(`CREATE TRIGGER peer_effort_readonly BEFORE UPDATE ON efforts WHEN OLD.execution_peer NOT IN ('','receiving') AND NEW.execution_peer=OLD.execution_peer BEGIN SELECT RAISE(ABORT,'effort assigned to peer');END;`)
	for _, tab := range []string{"documents", "approvals", "queues", "frd_parts", "baselines", "decision_inbox"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			row := "NEW"
			if op == "DELETE" {
				row = "OLD"
			}
			sql.WriteString("CREATE TRIGGER peer_guard_" + tab + "_" + op + " BEFORE " + op + " ON " + tab + " WHEN EXISTS(SELECT 1 FROM efforts WHERE id=" + row + ".effort AND execution_peer NOT IN ('','receiving')) BEGIN SELECT RAISE(ABORT,'effort assigned to peer');END;")
		}
	}
	sql.WriteString(`CREATE TRIGGER peer_task_readonly BEFORE UPDATE ON tasks WHEN EXISTS(SELECT 1 FROM efforts e JOIN queues q ON q.effort=e.id WHERE q.id=OLD.queue AND e.execution_peer NOT IN ('','receiving')) BEGIN SELECT RAISE(ABORT,'effort assigned to peer');END;`)
	for _, tab := range []string{"overrides", "task_resets", "progress_log", "infra_retries"} {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			row := "NEW"
			if op == "DELETE" {
				row = "OLD"
			}
			sql.WriteString("CREATE TRIGGER peer_guard_" + tab + "_" + op + " BEFORE " + op + " ON " + tab + " WHEN EXISTS(SELECT 1 FROM tasks t JOIN queues q ON q.id=t.queue JOIN efforts e ON e.id=q.effort WHERE t.id=" + row + ".task AND e.execution_peer NOT IN ('','receiving')) BEGIN SELECT RAISE(ABORT,'effort assigned to peer');END;")
		}
	}
	return sql.String()
}

// Unmerged repair work lives in a machine-local worktree. The origin keeps
// ownership until it is integrated or the operator requests a clean retry.
func (s *Store) TransferPortable(ctx context.Context, effort int64) error {
	return transferPortable(ctx, s.db, effort)
}
func transferPortable(ctx context.Context, q querier, effort int64) error {
	var pending bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM efforts WHERE id=? AND status IN ('planning','compiling')) OR COALESCE((SELECT action='frd.draft' FROM events WHERE subject_type='effort' AND subject_id=CAST(? AS TEXT) AND action IN ('frd.draft','frd.draft.done','frd.draft.failed') ORDER BY id DESC LIMIT 1),0)`, effort, effort).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return errors.New("finish the current drafting, planning or compilation session before moving")
	}
	var repair, child bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attempts a WHERE a.task IN (`+taskScope+`) AND a.outcome IN ('failed','blocked','policy_violation') AND a.worktree<>'' AND NOT EXISTS(SELECT 1 FROM attempts later WHERE later.task=a.task AND later.n>a.n) AND NOT EXISTS(SELECT 1 FROM task_resets r WHERE r.task=a.task AND r.clean=1 AND r.after_attempt_id>=a.id)), EXISTS(SELECT 1 FROM frd_parts WHERE effort=? AND started_effort<>0)`, effort, effort).Scan(&repair, &child)
	if err != nil {
		return err
	}
	if repair {
		return errors.New("finish the repair worktree or request a clean retry before moving")
	}
	if child {
		return errors.New("resolve linked child efforts before moving")
	}
	return nil
}

func (s *Store) RejectPlacement(ctx context.Context, id string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM peer_placements WHERE request=? AND EXISTS(SELECT 1 FROM peer_moves WHERE id=? AND placed=0)", id, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE delegations SET status='cancelled',detail='conflicting project move; choose placement again' WHERE request=? AND status='draining' AND EXISTS(SELECT 1 FROM peer_moves WHERE id=? AND placed=0)", id, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE peer_moves SET placed=-1 WHERE id=? AND placed=0", id)
		return err
	})
}
func (s *Store) KeepDrainingEffort(ctx context.Context, peer, project, request string, effort int64) error {
	res, err := s.db.ExecContext(ctx, "UPDATE delegations SET status='cancelled',detail='kept on source by operator' WHERE peer=? AND project=? AND request=? AND effort=? AND direction='out' AND status IN ('draining','cancelled')", peer, project, request, effort)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

func (s *Store) PeerTransferAllowed(ctx context.Context, peer, project string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_transfer_access a JOIN peers p ON p.name=a.peer WHERE p.enabled=1 AND a.peer=? AND a.project=?)`, peer, project).Scan(&ok)
	return ok, err
}
func (s *Store) SetPeerTransferAccess(ctx context.Context, actor, peer, project string, allow bool) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		query := "DELETE FROM peer_transfer_access WHERE peer=? AND project=?"
		if allow {
			query = "INSERT INTO peer_transfer_access(peer,project) VALUES(?,?) ON CONFLICT DO NOTHING"
		}
		if _, err := tx.ExecContext(ctx, query, peer, project); err != nil {
			return ErrConflict
		}
		_, err := AppendEvent(tx, actor, "peer.transfer.access", "project", project, map[string]any{"peer": peer, "allowed": allow})
		return err
	})
}

// FinishMovedEffort closes the origin side of a move once the peer's result is
// integrated: the delegation is released, the effort is taken back from the
// peer and marked complete, so it can be viewed, archived and deleted like any
// other finished effort. It does nothing until the result is integrated and is
// safe to repeat.
func (s *Store) FinishMovedEffort(ctx context.Context, delegation string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var effort int64
		err := tx.QueryRowContext(ctx, `SELECT d.effort FROM delegations d JOIN peer_results r ON r.delegation=d.id
			WHERE d.id=? AND d.direction='out' AND d.status='running' AND r.state='integrated'
			AND NOT EXISTS(SELECT 1 FROM peer_results o WHERE o.effort=d.effort AND o.state<>'integrated')
			AND NOT EXISTS(SELECT 1 FROM tasks t JOIN queues q ON q.id=t.queue WHERE q.effort=d.effort
				AND t.id NOT IN (SELECT task FROM peer_result_tasks WHERE delegation=d.id AND delegated=1))`, delegation).Scan(&effort)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE delegations SET status='returned' WHERE id=?", delegation); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE efforts SET execution_peer='', status='complete', run_state='stopped', updated=? WHERE id=?", nowMS(), effort); err != nil {
			return err
		}
		_, err = AppendEvent(tx, "system", "peer.move.finished", "effort", fmt.Sprint(effort), map[string]string{"delegation": delegation})
		return err
	})
}

// A cancelled move keeps this detail until the peer has been told, so the
// notice survives a restart and an offline peer.
const cancelNotice = "cancel-notice"

// CancelMove takes a moved-out effort back from its peer. The owner decides: the
// delegation is cancelled, the peer lock is released and the effort is an
// ordinary local effort again (it can run, complete or be abandoned). The peer
// is told afterwards (CancelNotices); an offline peer is told when it returns.
func (s *Store) CancelMove(ctx context.Context, actor string, effort int64, abandon bool) (Delegation, error) {
	var d Delegation
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = readDelegation(tx.QueryRowContext(ctx, "SELECT "+transferCols+
			" FROM delegations WHERE effort=? AND direction='out' AND status IN ('draining','sending','running')", effort))
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		detail := ""
		if d.Status != "draining" {
			detail = cancelNotice // the peer may already hold it
		}
		if _, err = tx.ExecContext(ctx, "UPDATE delegations SET status='cancelled',detail=? WHERE id=?", detail, d.ID); err != nil {
			return err
		}
		// Releasing and abandoning in one statement keeps the project's one-active-effort rule:
		// an effort that is released but still active would clash with another local effort.
		q := "UPDATE efforts SET execution_peer='',updated=? WHERE id=?"
		if abandon {
			q = "UPDATE efforts SET execution_peer='',status='abandoned',run_state='stopped',updated=? WHERE id=?"
		}
		if _, err = tx.ExecContext(ctx, q, nowMS(), effort); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed: efforts.project") {
				return fmt.Errorf("the project already has an active effort here; cancel with abandon, or finish that one first: %w", ErrConflict)
			}
			return err
		}
		d.Status, d.Detail = "cancelled", detail
		_, err = AppendEvent(tx, actor, "peer.move.cancelled", "effort", fmt.Sprint(effort), map[string]string{"delegation": d.ID, "peer": d.Peer})
		return err
	})
	return d, err
}

// CancelNotices lists cancelled moves whose peer has not yet been told.
func (s *Store) CancelNotices(ctx context.Context) ([]Delegation, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+transferCols+" FROM delegations WHERE direction='out' AND status='cancelled' AND detail=? ORDER BY created LIMIT 50", cancelNotice)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delegation
	for rows.Next() {
		d, err := readDelegation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CancelNoticeSent records that the peer has been told.
func (s *Store) CancelNoticeSent(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE delegations SET detail='' WHERE id=? AND status='cancelled'", id)
	return err
}

// CancelIncoming is the peer side: the owner cancelled a move this node holds.
// It marks the incoming delegation cancelled and returns the local effort to
// abandon (0 when this node never had it). Repeating it is harmless.
func (s *Store) CancelIncoming(ctx context.Context, peer, id string) (int64, error) {
	var effort int64
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT effort FROM delegations WHERE id=? AND direction='in' AND peer=?", id, peer).Scan(&effort)
		if errors.Is(err, sql.ErrNoRows) {
			effort = 0
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE delegations SET status='cancelled' WHERE id=? AND status<>'cancelled'", id)
		return err
	})
	return effort, err
}
