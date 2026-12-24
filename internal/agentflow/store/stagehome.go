// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

type StageHomeCandidate struct {
	ID       int64
	Finished int64
}

// A closed failure can still be repaired or retried, so the newest attempt of a
// task keeps its homes unless it passed. Select finished stages that are cold:
//   - successful stages of passed attempts, or of stopped, complete efforts;
//   - any finished stage, whatever its outcome, of a failed, blocked or
//     abandoned attempt that the task has since superseded with a newer attempt. A home is only read again
//     by its own stage, so nothing resumes from an older attempt.
//
// Reuse this predicate when acquiring the deletion claim.
const stageHomeSelection = `
	FROM stages s
	LEFT JOIN attempts a ON a.id = s.attempt
	LEFT JOIN tasks t ON t.id = a.task
	LEFT JOIN queues q ON q.id = t.queue
	JOIN efforts e ON e.id = COALESCE(s.effort, q.effort)
	WHERE s.state = 'done'
	  AND s.finished > 0 AND s.finished <= ?
	  AND (
	    (s.outcome = 'pass' AND (
	      (s.attempt IS NOT NULL AND s.effort IS NULL
	       AND a.outcome = 'passed' AND a.finished > 0
	       AND NOT EXISTS (SELECT 1 FROM attempts x WHERE x.task = a.task AND (x.n > a.n OR x.outcome = ''))
	       AND NOT EXISTS (SELECT 1 FROM stages x WHERE x.attempt = a.id AND x.state <> 'done'))
	      OR (s.attempt IS NULL AND s.effort IS NOT NULL
	          AND e.status = 'complete' AND e.run_state = 'stopped'
	          AND NOT EXISTS (SELECT 1 FROM stages x WHERE x.effort = e.id AND x.state <> 'done'))))
	    OR (s.attempt IS NOT NULL AND s.effort IS NULL
	        AND a.outcome NOT IN ('', 'passed') AND a.finished > 0
	        AND EXISTS (SELECT 1 FROM attempts x WHERE x.task = a.task AND x.n > a.n))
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

// StageHomeClaim persists the identities checked before the home is renamed.
// The event ID reserves a unique quarantine name for this claim.
type StageHomeClaim struct {
	StageHomeCandidate
	Reason    string
	Directory StageHomeIdentity
	Home      StageHomeIdentity
	Event     int64
	Detached  bool
}

type StageHomeIdentity struct {
	Device uint64
	Inode  uint64
}

const (
	stageHomeJournal = "stage_home_retirement"
	stageHomeActive  = "active"
	stageHomeClaimed = "stage.home_claimed"
	stageHomeMoved   = "stage.home_detached"
	stageHomeClosed  = "stage.home_claim_closed"
)

func readStageHomeClaim(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (StageHomeClaim, error) {
	var claim StageHomeClaim
	var id int64
	var action, raw string
	err := db.QueryRowContext(ctx, `SELECT id, action, detail_json FROM events
		WHERE subject_type = ? AND subject_id = ? ORDER BY id DESC LIMIT 1`, stageHomeJournal, stageHomeActive).
		Scan(&id, &action, &raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && action == stageHomeClosed) {
		return claim, nil
	}
	if err != nil {
		return claim, err
	}
	if action != stageHomeClaimed && action != stageHomeMoved {
		return claim, errors.New("invalid stage home journal action")
	}
	if err := json.Unmarshal([]byte(raw), &claim); err != nil {
		return StageHomeClaim{}, err
	}
	if action == stageHomeClaimed {
		claim.Event = id
	}
	claim.Detached = action == stageHomeMoved
	if claim.ID <= 0 || claim.Finished <= 0 || claim.Event <= 0 || claim.Directory.Inode == 0 || claim.Home.Inode == 0 {
		return StageHomeClaim{}, errors.New("invalid stage home claim")
	}
	return claim, nil
}

func (s *Store) StageHomeClaim(ctx context.Context) (StageHomeClaim, error) {
	return readStageHomeClaim(ctx, s.db)
}

func stageHomeEligible(ctx context.Context, tx *sql.Tx, c StageHomeCandidate, cutoff int64) error {
	var id int64
	return tx.QueryRowContext(ctx, `SELECT s.id`+stageHomeSelection+
		` AND s.id = ? AND s.finished = ?`, cutoff, c.ID, c.Finished).Scan(&id)
}

func (s *Store) ClaimStageHome(ctx context.Context, claim StageHomeClaim, cutoff int64) (StageHomeClaim, error) {
	if claim.ID <= 0 || claim.Finished <= 0 || claim.Directory.Inode == 0 || claim.Home.Inode == 0 ||
		claim.Event != 0 || claim.Detached || claim.Reason == "" {
		return StageHomeClaim{}, errors.New("invalid stage home claim")
	}
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := readStageHomeClaim(ctx, tx)
		if err != nil {
			return err
		}
		if current.Event != 0 {
			return ErrConflict
		}
		if err := stageHomeEligible(ctx, tx, claim.StageHomeCandidate, cutoff); err != nil {
			return err
		}
		claim.Event, err = AppendEvent(tx, "system", stageHomeClaimed, stageHomeJournal, stageHomeActive, claim)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return StageHomeClaim{}, nil
	}
	return claim, err
}

// DetachStageHome checks ownership again under a SQLite write transaction.
// Quarantine is committed before any contents are removed. If interrupted
// during rename, recovery recognizes the already isolated original inode.
func (s *Store) DetachStageHome(ctx context.Context, claim StageHomeClaim, quarantineExists bool,
	move func() error) (bool, error) {
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := readStageHomeClaim(ctx, tx)
		if err != nil {
			return err
		}
		if current != claim || claim.Detached {
			return ErrConflict
		}
		if _, err := AppendEvent(tx, "system", stageHomeMoved, stageHomeJournal, stageHomeActive, claim); err != nil {
			return err
		}
		if !quarantineExists {
			if err := stageHomeEligible(ctx, tx, claim.StageHomeCandidate, claim.Finished); err != nil {
				return err
			}
		}
		return move()
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func appendStageHomeRetired(tx *sql.Tx, c StageHomeCandidate, reason string, removed bool) error {
	_, err := AppendEvent(tx, "system", "stage.home_retired", "stage", strconv.FormatInt(c.ID, 10), map[string]any{
		"reason": reason, "removed": removed, "finished": c.Finished,
	})
	return err
}

// CloseStageHomeClaim closes the same active claim inside the result
// transaction. A recovered removal receives credit only once.
func (s *Store) CloseStageHomeClaim(ctx context.Context, claim StageHomeClaim, retire, removed bool) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		current, err := readStageHomeClaim(ctx, tx)
		if err != nil {
			return err
		}
		if current != claim || (removed && (!retire || !claim.Detached)) {
			return ErrConflict
		}
		if retire {
			if err := appendStageHomeRetired(tx, claim.StageHomeCandidate, claim.Reason, removed); err != nil {
				return err
			}
		}
		_, err = AppendEvent(tx, "system", stageHomeClosed, stageHomeJournal, stageHomeActive, claim)
		return err
	})
}

// RetireMissingStageHome never claims removal credit for an absent home.
func (s *Store) RetireMissingStageHome(ctx context.Context, c StageHomeCandidate, cutoff int64, reason string) error {
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := stageHomeEligible(ctx, tx, c, cutoff); err != nil {
			return err
		}
		return appendStageHomeRetired(tx, c, reason, false)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
