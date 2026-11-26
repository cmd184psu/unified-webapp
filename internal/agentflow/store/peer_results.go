package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// This body is separate from the transfer and project-grant migrations.
const peerResultsSQL = `
CREATE TABLE peer_results (
  delegation TEXT PRIMARY KEY,
  peer TEXT NOT NULL,
  project TEXT NOT NULL,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  remote_effort INTEGER NOT NULL CHECK (remote_effort > 0),
  base_commit TEXT NOT NULL,
  queue_hash TEXT NOT NULL,
  commit_id TEXT NOT NULL DEFAULT '',
  bundle_hash TEXT NOT NULL DEFAULT '',
  evidence_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN
    ('waiting', 'finished', 'reviewed', 'received', 'integrated', 'blocked')),
  blocker TEXT NOT NULL DEFAULT '',
  integrated_commit TEXT NOT NULL DEFAULT '',
  generation INTEGER NOT NULL DEFAULT 1,
  updated INTEGER NOT NULL
);
CREATE INDEX idx_peer_results_pending ON peer_results(updated, delegation) WHERE state = 'received';
CREATE INDEX idx_peer_results_effort ON peer_results(effort, delegation);
CREATE INDEX idx_peer_result_stage ON stages(effort, prompt_path, id) WHERE role='merge';
CREATE UNIQUE INDEX idx_peer_result_open_stage ON stages(effort, prompt_path)
  WHERE role='merge' AND state!='done' AND prompt_path GLOB 'peer-result:*';
CREATE TABLE peer_result_tasks (
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  delegation TEXT NOT NULL REFERENCES peer_results(delegation) ON DELETE CASCADE,
  delegated INTEGER NOT NULL CHECK (delegated IN (0, 1)),
  PRIMARY KEY (task, delegation)
);
CREATE UNIQUE INDEX idx_peer_task_owner ON peer_result_tasks(task) WHERE delegated = 1;
CREATE INDEX idx_peer_result_tasks_receipt ON peer_result_tasks(delegation);
CREATE TABLE peer_result_mirrors (
  delegation TEXT PRIMARY KEY,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  state TEXT NOT NULL,
  blocker TEXT NOT NULL,
  commit_id TEXT NOT NULL,
  observed INTEGER NOT NULL
);
CREATE INDEX idx_peer_result_mirrors_effort ON peer_result_mirrors(effort, observed);
`

const (
	PeerResultWaiting    = "waiting"
	PeerResultFinished   = "finished"
	PeerResultReviewed   = "reviewed"
	PeerResultReceived   = "received"
	PeerResultIntegrated = "integrated"
	PeerResultBlocked    = "blocked"

	PeerResultEvidence = "missing_evidence"
	PeerResultConflict = "integration_conflict"
	PeerResultVerify   = "verification_rejected"
	PeerResultPolicy   = "project_policy"
)

// PeerResultBinding is established by the authenticated transfer, taking the
// local project and effort IDs from its persisted outbound delegation.
type PeerResultBinding struct {
	Delegation   string `json:"delegation"`
	Peer         string `json:"peer"`
	Project      string `json:"project"`
	Effort       int64  `json:"source_effort"`
	RemoteEffort int64  `json:"remote_effort"`
	BaseCommit   string `json:"base_commit"`
	QueueHash    string `json:"queue_hash"`
}

type PeerResultEvidenceID struct {
	Commit       string `json:"commit"`
	BundleHash   string `json:"bundle_sha256"`
	EvidenceHash string `json:"evidence_sha256"`
}

type PeerResult struct {
	PeerResultBinding
	PeerResultEvidenceID
	State            string `json:"state"`
	Blocker          string `json:"blocker,omitempty"`
	IntegratedCommit string `json:"integration_commit,omitempty"`
	Generation       int    `json:"-"`
}

var (
	peerResultID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	fullCommit   = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	fullSHA256   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ValidPeerResultID(id string) bool { return peerResultID.MatchString(id) }
func ValidPeerCommit(id string) bool   { return fullCommit.MatchString(id) }
func ValidPeerDigest(id string) bool   { return fullSHA256.MatchString(id) }

const peerResultColumns = `delegation, peer, project, effort, remote_effort, base_commit, queue_hash,
	commit_id, bundle_hash, evidence_hash, state, blocker, integrated_commit, generation`

func scanPeerResult(row interface{ Scan(...any) error }) (PeerResult, error) {
	var r PeerResult
	err := row.Scan(&r.Delegation, &r.Peer, &r.Project, &r.Effort, &r.RemoteEffort, &r.BaseCommit, &r.QueueHash,
		&r.Commit, &r.BundleHash, &r.EvidenceHash, &r.State, &r.Blocker, &r.IntegratedCommit, &r.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

func peerResult(ctx context.Context, q querier, id string) (PeerResult, error) {
	return scanPeerResult(q.QueryRowContext(ctx, "SELECT "+peerResultColumns+" FROM peer_results WHERE delegation = ?", id))
}

func (s *Store) GetPeerResult(ctx context.Context, id string) (PeerResult, error) {
	return peerResult(ctx, s.db, id)
}

// BindPeerResult stores the identity and task links together. A replay must
// match the original identity and links. Dependents are local task IDs.
func (s *Store) BindPeerResult(ctx context.Context, b PeerResultBinding, delegated, dependents []int64, at time.Time) error {
	if !ValidPeerResultID(b.Delegation) || !ValidPeerCommit(b.BaseCommit) || !ValidPeerDigest(b.QueueHash) ||
		b.Peer == "" || b.Project == "" || b.Effort <= 0 || b.RemoteEffort <= 0 || len(delegated) == 0 {
		return Invalid("peer_result", "incomplete delegation identity")
	}
	links := make(map[int64]bool, len(delegated)+len(dependents))
	for _, group := range []struct {
		tasks     []int64
		delegated bool
	}{{delegated, true}, {dependents, false}} {
		for _, id := range group.tasks {
			if _, exists := links[id]; id <= 0 || exists {
				return Invalid("peer_result", "invalid or duplicate task link")
			}
			links[id] = group.delegated
		}
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := peerResult(ctx, tx, b.Delegation)
		if err == nil {
			if r.PeerResultBinding != b {
				return ErrConflict
			}
			return matchPeerResultLinks(ctx, tx, b.Delegation, links)
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		ef, err := requireEffort(ctx, tx, b.Effort)
		if err != nil {
			return err
		}
		q, _, err := loadQueue(ctx, tx, b.Effort)
		if err != nil {
			return err
		}
		if ef.Project != b.Project || q.Status != "approved" || q.Hash != b.QueueHash {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO peer_results
			(delegation, peer, project, effort, remote_effort, base_commit, queue_hash, updated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, b.Delegation, b.Peer, b.Project, b.Effort,
			b.RemoteEffort, b.BaseCommit, b.QueueHash, at.UnixMilli()); err != nil {
			return err
		}
		for task, assigned := range links {
			var effort int64
			var active bool
			err := tx.QueryRowContext(ctx, `SELECT q.effort, EXISTS
				(SELECT 1 FROM attempts a WHERE a.task=t.id AND (a.outcome='' OR a.outcome='passed'))
				FROM tasks t JOIN queues q ON q.id=t.queue WHERE t.id=?`, task).Scan(&effort, &active)
			if err != nil {
				return err
			}
			if active || (assigned && effort != b.Effort) {
				return ErrConflict
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO peer_result_tasks (task, delegation, delegated) VALUES (?, ?, ?)", task, b.Delegation, assigned); err != nil {
				return err
			}
		}
		return nil
	})
}

func matchPeerResultLinks(ctx context.Context, tx *sql.Tx, id string, links map[int64]bool) error {
	rows, err := tx.QueryContext(ctx, "SELECT task, delegated FROM peer_result_tasks WHERE delegation=?", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var task int64
		var delegated bool
		if err := rows.Scan(&task, &delegated); err != nil {
			return err
		}
		if assigned, ok := links[task]; !ok || assigned != delegated {
			return ErrConflict
		}
		count++
	}
	if count != len(links) {
		return ErrConflict
	}
	return rows.Err()
}

// RecordPeerResult advances a receipt without regressing an observed state.
// The reviewed identity is immutable. Received means the exact objects and
// evidence are durably available in local quarantine.
func (s *Store) RecordPeerResult(ctx context.Context, b PeerResultBinding, ev PeerResultEvidenceID, state string, at time.Time) error {
	if state != PeerResultFinished && state != PeerResultReviewed && state != PeerResultReceived {
		return Invalid("peer_result", "invalid receipt state")
	}
	if state != PeerResultFinished && (!ValidPeerCommit(ev.Commit) || !ValidPeerDigest(ev.BundleHash) || !ValidPeerDigest(ev.EvidenceHash)) {
		return Invalid("peer_result", "incomplete reviewed evidence")
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := peerResult(ctx, tx, b.Delegation)
		if err != nil {
			return err
		}
		if r.PeerResultBinding != b || (r.Commit != "" && state != PeerResultFinished && r.PeerResultEvidenceID != ev) {
			return ErrConflict
		}
		if r.State == PeerResultBlocked && r.Blocker == PeerResultEvidence && state == PeerResultReviewed {
			if r.Commit != "" {
				return nil
			}
			_, err = tx.ExecContext(ctx, "UPDATE peer_results SET commit_id=?, bundle_hash=?, evidence_hash=? WHERE delegation=?",
				ev.Commit, ev.BundleHash, ev.EvidenceHash, b.Delegation)
			return err
		}
		if r.State == PeerResultIntegrated || r.State == PeerResultReceived ||
			(r.State == PeerResultBlocked && (r.Blocker != PeerResultEvidence || state == PeerResultFinished)) ||
			(r.State == PeerResultReviewed && state != PeerResultReceived) ||
			(r.State == PeerResultFinished && state == PeerResultFinished) {
			return nil
		}
		if state == PeerResultFinished {
			ev = PeerResultEvidenceID{}
		}
		_, err = tx.ExecContext(ctx, `UPDATE peer_results SET commit_id=?, bundle_hash=?, evidence_hash=?,
			state=?, blocker='', updated=? WHERE delegation=?`, ev.Commit, ev.BundleHash, ev.EvidenceHash, state, at.UnixMilli(), b.Delegation)
		return err
	})
}

func (s *Store) PendingPeerResults(ctx context.Context, limit int) ([]PeerResult, error) {
	if limit < 1 || limit > 100 {
		return nil, Invalid("limit", "expected 1 to 100")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+peerResultColumns+
		" FROM peer_results WHERE state='received' ORDER BY updated, delegation LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []PeerResult
	for rows.Next() {
		r, err := scanPeerResult(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

func (s *Store) BlockPeerResult(ctx context.Context, id, reason string, at time.Time) error {
	switch reason {
	case PeerResultEvidence, PeerResultConflict, PeerResultVerify, PeerResultPolicy:
	default:
		return Invalid("blocker", "unknown result blocker")
	}
	return s.finishPeerResult(ctx, id, PeerResultBlocked, reason, "", at)
}

func (s *Store) CompletePeerResult(ctx context.Context, id, integrated string, at time.Time) error {
	if !ValidPeerCommit(integrated) {
		return Invalid("commit", "expected a full integration commit")
	}
	return s.finishPeerResult(ctx, id, PeerResultIntegrated, "", integrated, at)
}

func (s *Store) finishPeerResult(ctx context.Context, id, state, reason, integrated string, at time.Time) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := peerResult(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.State == state && r.Blocker == reason && r.IntegratedCommit == integrated {
			return nil
		}
		canBlock := state == PeerResultBlocked && (reason == PeerResultEvidence || reason == PeerResultPolicy) &&
			(r.State == PeerResultWaiting || r.State == PeerResultFinished || r.State == PeerResultReviewed ||
				r.State == PeerResultBlocked && r.Blocker == PeerResultEvidence)
		if r.State != PeerResultReceived && !canBlock {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE peer_results SET state=?, blocker=?, integrated_commit=?, updated=?
			WHERE delegation=?`, state, reason, integrated, at.UnixMilli(), id); err != nil {
			return err
		}
		_, err = AppendEvent(tx, "system", "peer.result."+state, "effort", fmt.Sprint(r.Effort),
			map[string]string{"delegation": id, "blocker": reason, "remote_commit": r.Commit, "integration_commit": integrated})
		return err
	})
}

// RetryPeerResult reuses the immutable receipt after an owner resolves the
// blocker. Integration is still required before dependents can proceed.
func (s *Store) RetryPeerResult(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE peer_results SET state='received', blocker='', generation=generation+1, updated=?
		WHERE delegation=? AND state='blocked' AND blocker!='missing_evidence' AND commit_id!=''`, at.UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrConflict, err)
	}
	return nil
}

func (s *Store) PeerResultAssignedTasks(ctx context.Context, id string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task FROM peer_result_tasks
		WHERE delegation=? AND delegated=1 ORDER BY task`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []int64
	for rows.Next() {
		var task int64
		if err := rows.Scan(&task); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// peerTaskResult is used by status derivation and again inside worker admission.
func peerTaskResult(ctx context.Context, q querier, task int64) (waiting, integrated bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM peer_result_tasks l JOIN peer_results r ON r.delegation=l.delegation
		  WHERE l.task=? AND r.state!='integrated'),
		EXISTS(SELECT 1 FROM peer_result_tasks l JOIN peer_results r ON r.delegation=l.delegation
		  WHERE l.task=? AND l.delegated=1 AND r.state='integrated')`, task, task).Scan(&waiting, &integrated)
	return
}

// PeerResultDelegation is the result lane's read-only projection of the
// persisted transfer row. The request never chooses the local effort.
type PeerResultDelegation struct {
	ID, Peer, Project, Direction, Status, BaseCommit string
	Effort, SourceEffort, RemoteEffort               int64
}

func (s *Store) PeerResultDelegation(ctx context.Context, id string) (PeerResultDelegation, error) {
	if !ValidPeerResultID(id) {
		return PeerResultDelegation{}, ErrNotFound
	}
	var d PeerResultDelegation
	err := s.db.QueryRowContext(ctx, `SELECT id,peer,project,direction,status,base_commit,effort,source_effort,remote_effort
		FROM delegations WHERE id=?`, id).
		Scan(&d.ID, &d.Peer, &d.Project, &d.Direction, &d.Status, &d.BaseCommit, &d.Effort, &d.SourceEffort, &d.RemoteEffort)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

// PeerResultGrant uses the visibility lane grant. An isolated build without
// that lane fails closed.
func (s *Store) PeerResultGrant(ctx context.Context, peer, project string) (bool, error) {
	set, err := s.GetSettings(ctx)
	if err != nil || !set.PeersEnabled {
		return false, err
	}
	grants, ok := any(s).(interface {
		PeerProjectAllowed(context.Context, string, string) (bool, error)
	})
	if !ok {
		return false, nil
	}
	return grants.PeerProjectAllowed(ctx, peer, project)
}

func (s *Store) PeerResultAuthorized(ctx context.Context, b PeerResultBinding) (bool, error) {
	allowed, err := s.PeerResultGrant(ctx, b.Peer, b.Project)
	if err != nil || !allowed {
		return false, err
	}
	d, err := s.PeerResultDelegation(ctx, b.Delegation)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return d.Direction == "out" && d.Status == "running" && d.Peer == b.Peer && d.Project == b.Project &&
		d.Effort == b.Effort && d.SourceEffort == b.Effort && d.RemoteEffort == b.RemoteEffort && d.BaseCommit == b.BaseCommit, err
}

func (s *Store) LatestPeerResultStage(ctx context.Context, effort int64, promptRef string) (model.Stage, error) {
	st, err := scanStage(s.db.QueryRowContext(ctx, "SELECT "+stageCols+
		" FROM stages WHERE effort=? AND role='merge' AND prompt_path=? ORDER BY id DESC LIMIT 1", effort, promptRef))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return st, err
}

// PeerResultDelegations pages active bindings in either local direction.
// The cursor avoids a disconnected peer monopolizing the poll budget.
func (s *Store) PeerResultDelegations(ctx context.Context, direction, after string, limit int) ([]PeerResultDelegation, error) {
	if (direction != "out" && direction != "in") || limit < 1 || limit > 100 {
		return nil, Invalid("peer_results", "invalid poll page")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,d.peer,d.project,d.direction,d.status,d.base_commit,d.effort,d.source_effort,d.remote_effort
		FROM delegations d LEFT JOIN peer_results r ON r.delegation=d.id
		WHERE d.direction=? AND d.status='running' AND d.id>?
		  AND (d.direction='in' OR r.state IS NULL OR r.state IN ('waiting','finished','reviewed')
		       OR (r.state='blocked' AND r.blocker='missing_evidence'))
		ORDER BY d.id LIMIT ?`, direction, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeerResultDelegation
	for rows.Next() {
		var d PeerResultDelegation
		if err := rows.Scan(&d.ID, &d.Peer, &d.Project, &d.Direction, &d.Status, &d.BaseCommit, &d.Effort, &d.SourceEffort, &d.RemoteEffort); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PeerResultPollReady is true only after the other two lanes are available.
func (s *Store) PeerResultPollReady() bool {
	_, ok := any(s).(interface {
		PeerProjectAllowed(context.Context, string, string) (bool, error)
	})
	return ok
}

type PeerResultView struct {
	State   string `json:"state"`
	Blocker string `json:"blocker,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

func (s *Store) MirrorPeerResult(ctx context.Context, d PeerResultDelegation, view PeerResultView, at time.Time) error {
	switch view.State {
	case PeerResultWaiting, PeerResultFinished, PeerResultReviewed, PeerResultReceived, PeerResultBlocked, PeerResultIntegrated:
	default:
		return Invalid("peer_result", "unknown result state")
	}
	switch view.Blocker {
	case PeerResultEvidence, PeerResultConflict, PeerResultVerify, PeerResultPolicy:
		if view.State != PeerResultBlocked {
			return Invalid("peer_result", "unexpected blocker")
		}
	case "":
		if view.State == PeerResultBlocked {
			return Invalid("peer_result", "missing blocker")
		}
	default:
		return Invalid("peer_result", "unknown blocker")
	}
	if (view.State == PeerResultIntegrated && !ValidPeerCommit(view.Commit)) ||
		(view.State != PeerResultIntegrated && view.Commit != "") {
		return Invalid("peer_result", "invalid integration commit")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO peer_result_mirrors
		(delegation, effort, state, blocker, commit_id, observed) VALUES (?,?,?,?,?,?)
		ON CONFLICT(delegation) DO UPDATE SET state=excluded.state, blocker=excluded.blocker,
			commit_id=excluded.commit_id, observed=excluded.observed
		WHERE peer_result_mirrors.state!='integrated' OR (excluded.state='integrated'
			AND peer_result_mirrors.commit_id=excluded.commit_id)`, d.ID, d.Effort, view.State, view.Blocker, view.Commit, at.UnixMilli())
	return err
}

// EffortPeerResult is the bounded display projection for either role.
func (s *Store) EffortPeerResult(ctx context.Context, effort int64) (PeerResultView, error) {
	var v PeerResultView
	err := s.db.QueryRowContext(ctx, `SELECT state, blocker, commit_id FROM (
		SELECT state, blocker, integrated_commit AS commit_id, updated AS touched FROM peer_results WHERE effort=?
		UNION ALL SELECT state, blocker, commit_id, observed AS touched FROM peer_result_mirrors WHERE effort=?
	) ORDER BY touched DESC LIMIT 1`, effort, effort).Scan(&v.State, &v.Blocker, &v.Commit)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

type PeerResultBlocker struct {
	Project string
	Effort  int64
	Code    string
	At      int64
}

// PeerResultBlockers is bounded and combines each result with its local or
// mirrored owner decision. A completed shadow can still have a blocker.
func (s *Store) PeerResultBlockers(ctx context.Context) ([]PeerResultBlocker, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project,effort,blocker,at FROM (
		SELECT project, effort, blocker, updated AS at FROM peer_results WHERE state='blocked'
		UNION ALL
		SELECT e.project, m.effort, m.blocker, m.observed AS at FROM peer_result_mirrors m
			JOIN efforts e ON e.id=m.effort WHERE m.state='blocked'
			AND NOT EXISTS(SELECT 1 FROM peer_results r WHERE r.delegation=m.delegation)
	) ORDER BY at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeerResultBlocker
	for rows.Next() {
		var b PeerResultBlocker
		if err := rows.Scan(&b.Project, &b.Effort, &b.Code, &b.At); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) LostPeerResultStages(ctx context.Context, effort int64, promptRef string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM stages WHERE effort=? AND role='merge' AND prompt_path=? AND outcome='infra:lost'",
		effort, promptRef).Scan(&n)
	return n, err
}

// SetPeerResultIntegration records a missing local integration target without
// releasing the transfer fence. An existing base or branch is immutable here.
func (s *Store) SetPeerResultIntegration(ctx context.Context, b PeerResultBinding, branch, base string) error {
	if branch == "" || !ValidPeerCommit(base) {
		return ErrConflict
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := peerResult(ctx, tx, b.Delegation)
		if err != nil {
			return err
		}
		if r.PeerResultBinding != b || r.State != PeerResultReceived {
			return ErrConflict
		}
		ef, err := requireEffort(ctx, tx, b.Effort)
		if err != nil {
			return err
		}
		if ef.Project != b.Project || (ef.IntegrationBranch != "" && ef.IntegrationBranch != branch) ||
			(ef.BaseCommit != "" && ef.BaseCommit != base) || (ef.BaseCommit == "" && b.BaseCommit != base) {
			return ErrConflict
		}
		res, err := tx.ExecContext(ctx, `UPDATE efforts SET integration_branch=?,base_commit=?,updated=?
			WHERE id=? AND EXISTS(SELECT 1 FROM delegations d WHERE d.id=? AND d.direction='out'
				AND d.status='running' AND d.effort=efforts.id AND d.peer=? AND d.remote_effort=?)`,
			branch, base, nowMS(), b.Effort, b.Delegation, b.Peer, b.RemoteEffort)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return errors.Join(ErrConflict, err)
		}
		return nil
	})
}

// LinkPeerResultDependency installs a local wait before the task can start.
// Repeating the same operator request leaves the link and audit unchanged.
func (s *Store) LinkPeerResultDependency(ctx context.Context, actor, id string, taskID int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := peerResult(ctx, tx, id)
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_result_tasks
			WHERE delegation=? AND task=? AND delegated=0)`, id, taskID).Scan(&exists); err != nil || exists {
			return err
		}
		var taskEffort int64
		var alreadyStarted bool
		err = tx.QueryRowContext(ctx, `SELECT q.effort,
			EXISTS(SELECT 1 FROM attempts a WHERE a.task=t.id AND (a.outcome='' OR a.outcome='passed'))
			OR EXISTS(SELECT 1 FROM overrides o WHERE o.task=t.id)
			OR EXISTS(SELECT 1 FROM peer_result_tasks l WHERE l.task=t.id AND l.delegated=1)
			FROM tasks t JOIN queues q ON q.id=t.queue WHERE t.id=?`, taskID).Scan(&taskEffort, &alreadyStarted)
		if err != nil {
			return err
		}
		if taskEffort == r.Effort || alreadyStarted {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO peer_result_tasks(task,delegation,delegated) VALUES (?,?,0)", taskID, id); err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "peer.result.dependency", "task", fmt.Sprint(taskID), map[string]string{"delegation": id})
		return err
	})
}
