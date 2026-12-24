// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The wire schema is an allowlist. Keys are relative to this checkpoint;
// no sender-supplied number is ever used as a destination database key.
type TransferCheckpoint struct {
	Version int
	Origins map[string]map[string]int64
	Tables  map[string][][]*string
}
type transferTable struct{ name, columns, where string }

// checkpointVersion goes up whenever portableTables changes: both nodes must read the same columns.
const checkpointVersion = 2

const taskScope = "SELECT t.id FROM tasks t JOIN queues q ON q.id=t.queue WHERE q.effort=?"
const attemptScope = "SELECT id FROM attempts WHERE task IN (" + taskScope + ")"

var portableTables = []transferTable{
	{"efforts", "id,title,status,run_state,deliberate,budget_tokens,budget_seconds,priority,start_condition,created,updated,review_dry_spell", "id=?"},
	{"documents", "effort,kind,revision,json,created_by,created", "effort=?"},
	{"approvals", "effort,kind,revision,approved_by,at", "effort=?"},
	{"queues", "id,effort,revision,hash,status,approved_by,approved_at", "effort=?"},
	{"tasks", "id,queue,task_key,phase,title,prompt,acceptance_json,files_touched_json,waiting_reason,toolchains_json,cluster,part,risk,risk_reason,needs_repair_reason,reference,kind,read_json", "queue IN (SELECT id FROM queues WHERE effort=?)"},
	{"task_deps", "task,depends_on", "task IN (" + taskScope + ")"},
	{"attempts", "id,task,n,kind,outcome,fingerprint,worker_model,reviewer_model,started,finished", "task IN (" + taskScope + ")"},
	{"stages", "id,attempt,effort,role,backend,model,queue_hash,state,outcome,tokens,started,finished", "(effort=? OR attempt IN (" + attemptScope + ")) AND NOT (role='merge' AND prompt_path LIKE 'peer-result:%')"},
	{"infra_retries", "id,task,stage,reason,at", "task IN (" + taskScope + ")"},
	{"overrides", "task,actor,reason,at", "task IN (" + taskScope + ")"},
	{"task_resets", "id,task,after_attempt_id,after_infra_id,clean,actor,at", "task IN (" + taskScope + ")"},
	{"progress_log", "id,task,attempt,entry,at", "task IN (" + taskScope + ")"},
	{"decision_inbox", "id,effort,task,ruling_id,proposed_by,proposed_text,status,created", "effort=?"},
	{"baselines", "id,effort,commit_sha,report_json,at", "effort=?"},
	{"frd_parts", "effort,n,title,summary,json,tokens,started_effort", "effort=?"},
	{"frd_questions", "id,effort,frd_revision,reword_after,source,kind,problem,lines_json,changes_json,state,answer,answered_by,created,answered", "effort=?"},
}
var transferForeign = map[string]string{"effort": "efforts", "queue": "queues", "task": "tasks", "depends_on": "tasks", "attempt": "attempts", "stage": "stages", "after_attempt_id": "attempts", "after_infra_id": "infra_retries"}
var transferKey = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")

func snapshotTransfer(ctx context.Context, tx *sql.Tx, effort int64) (TransferCheckpoint, error) {
	cp := TransferCheckpoint{Version: checkpointVersion, Tables: make(map[string][][]*string)}
	for _, t := range portableTables {
		args := []any{effort}
		if strings.Count(t.where, "?") == 2 {
			args = append(args, effort)
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+t.columns+" FROM "+t.name+" WHERE "+t.where+" ORDER BY rowid", args...)
		if err != nil {
			return cp, err
		}
		var records [][]*string
		for rows.Next() {
			row := make([]*string, strings.Count(t.columns, ",")+1)
			dest := make([]any, len(row))
			for i := range row {
				dest[i] = &row[i]
			}
			if err = rows.Scan(dest...); err != nil {
				rows.Close()
				return cp, err
			}
			records = append(records, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return cp, err
		}
		cp.Tables[t.name] = records
	}
	return cp, nil
}

// FreezeTransfer combines the final quiescence check and durable outbox write.
func (s *Store) FreezeTransfer(ctx context.Context, d Delegation, base string, encode func(TransferCheckpoint) ([]byte, string, error)) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT status FROM delegations WHERE id=? AND direction='out'", d.ID).Scan(&state); err != nil {
			return err
		}
		if state != "draining" {
			return nil
		}
		if err := transferPortable(ctx, tx, d.Effort); err != nil {
			return err
		}
		cp, err := snapshotTransfer(ctx, tx, d.Effort)
		if err != nil {
			return err
		}
		if d.Predecessor != "" {
			cp.Origins = map[string]map[string]int64{}
			rows, err := tx.QueryContext(ctx, "SELECT tab,local,remote FROM peer_checkpoint_keys WHERE delegation=?", d.Predecessor)
			if err != nil {
				return err
			}
			for rows.Next() {
				var tab, key string
				var origin int64
				if err = rows.Scan(&tab, &key, &origin); err != nil {
					rows.Close()
					return err
				}
				if cp.Origins[tab] == nil {
					cp.Origins[tab] = map[string]int64{}
				}
				cp.Origins[tab][key] = origin
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		if err = cp.Validate(d.SourceEffort); err != nil {
			return err
		}
		body, digest, err := encode(cp)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE delegations SET status='sending',base_commit=?,digest=?,payload=?,detail='' WHERE id=?", base, digest, body, d.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE delegations SET status='forwarded' WHERE direction='in' AND status='running' AND effort=?", d.Effort); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE efforts SET execution_peer=? WHERE id=?", d.Peer, d.Effort)
		return err
	})
}
func (c TransferCheckpoint) Validate(source int64) error {
	if c.Version != checkpointVersion || len(c.Tables) != len(portableTables) || len(c.Tables["efforts"]) != 1 {
		return ErrConflict
	}
	for _, t := range portableTables {
		rows, ok := c.Tables[t.name]
		if !ok {
			return ErrConflict
		}
		for _, row := range rows {
			cols := strings.Split(t.columns, ",")
			if len(row) != len(cols) {
				return ErrConflict
			}
			for i, col := range cols {
				if row[i] == nil {
					if col == "stage" || col == "attempt" || col == "effort" && t.name == "stages" {
						continue
					}
					return ErrConflict
				}
				v := *row[i]
				switch {
				case t.name == "efforts" && col == "id" && v != strconv.FormatInt(source, 10), t.name == "attempts" && col == "outcome" && v == "", t.name == "stages" && col == "state" && v != "done", col == "started_effort" && v != "0":
					return ErrConflict
				case t.name == "efforts" && col == "status" && (v == "planning" || v == "compiling" || v == "complete" || v == "abandoned"):
					return ErrConflict
				case col == "task_key" && !transferKey.MatchString(v):
					return ErrConflict
				case col == "files_touched_json":
					var files []string
					if json.Unmarshal([]byte(v), &files) != nil {
						return ErrConflict
					}
					for _, f := range files {
						if strings.HasPrefix(f, "/") || strings.Contains(f, "\\") || strings.Contains("/"+f+"/", "/../") {
							return ErrConflict
						}
					}
				}
			}
		}
	}
	return nil
}

func (s *Store) AcceptTransfer(ctx context.Context, d Delegation, digest, branch string, cp TransferCheckpoint, attach func() error) (int64, error) {
	if err := cp.Validate(d.SourceEffort); err != nil {
		return 0, err
	}
	var local int64
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var granted bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_transfer_access a JOIN peers p ON p.name=a.peer WHERE p.enabled=1 AND a.peer=? AND a.project=?)`, d.Peer, d.Project).Scan(&granted); err != nil {
			return err
		}
		if !granted {
			return ErrConflict
		}
		var peer, p, dir, hash string
		err := tx.QueryRowContext(ctx, "SELECT peer,project,direction,digest,effort FROM delegations WHERE id=?", d.ID).Scan(&peer, &p, &dir, &hash, &local)
		if err == nil {
			if peer != d.Peer || p != d.Project || dir != "in" || hash != digest {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if d.Predecessor != "" {
			err = tx.QueryRowContext(ctx, "SELECT effort FROM delegations WHERE id=? AND peer=? AND project=? AND direction='out' AND status='running' AND remote_effort=?", d.Predecessor, d.Peer, d.Project, d.SourceEffort).Scan(&local)
			if err != nil {
				return ErrConflict
			}
			// Local result verification evidence stays on its owner. Its active
			// native stage must finish before the execution owner can change.
			var busy bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM stages WHERE effort=? AND state<>'done')", local).Scan(&busy); err != nil {
				return err
			}
			if busy {
				return ErrConflict
			}
			if _, err = tx.ExecContext(ctx, "UPDATE delegations SET status='returned' WHERE id=?", d.Predecessor); err != nil {
				return err
			}

		}
		prior := map[string]map[int64]bool{}
		if local != 0 {
			cp0, err := snapshotTransfer(ctx, tx, local)
			if err != nil {
				return err
			}
			for _, t := range portableTables {
				prior[t.name] = map[int64]bool{}
				if strings.HasPrefix(t.columns, "id,") {
					for _, row := range cp0.Tables[t.name] {
						n, _ := strconv.ParseInt(*row[0], 10, 64)
						prior[t.name][n] = true
					}
				}
			}
		}
		ids := map[string]map[string]int64{}
		for _, t := range portableTables {
			ids[t.name] = map[string]int64{}
			for _, row := range cp.Tables[t.name] {
				var cols []string
				var args []any
				var old string
				for i, col := range strings.Split(t.columns, ",") {
					v := row[i]
					if col == "id" {
						old = *v
						continue
					}
					var arg any
					if v != nil {
						arg = *v
						if parent, ok := transferForeign[col]; ok {
							mapped, found := ids[parent][*v]
							if !found && !(strings.HasPrefix(col, "after_") && *v == "0") {
								return ErrConflict
							}
							arg = mapped
						}
					}
					cols = append(cols, col)
					args = append(args, arg)
				}
				if t.name == "efforts" {
					cols = append(cols, "project", "integration_branch", "base_commit", "execution_peer")
					args = append(args, d.Project, branch, d.BaseCommit, "receiving")
				}
				if t.name == "efforts" && local != 0 {
					assign := make([]string, len(cols))
					for i, c := range cols {
						assign[i] = c + "=?"
					}
					_, err = tx.ExecContext(ctx, "UPDATE efforts SET "+strings.Join(assign, ",")+" WHERE id=?", append(args, local)...)
					if err != nil {
						return err
					}
					ids[t.name][old] = local
					continue
				}
				marks := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
				var n int64
				origin := cp.Origins[t.name][old]
				if origin > 0 {
					if d.Predecessor == "" || !prior[t.name][origin] {
						return ErrConflict
					}
					assign := make([]string, len(cols))
					for i, c := range cols {
						assign[i] = c + "=?"
					}
					if _, err = tx.ExecContext(ctx, "UPDATE "+t.name+" SET "+strings.Join(assign, ",")+" WHERE id=?", append(args, origin)...); err != nil {
						return err
					}
					n = origin
					delete(prior[t.name], origin)
				} else {
					query := "INSERT INTO " + t.name + " (" + strings.Join(cols, ",") + ") VALUES (" + marks + ")"
					if d.Predecessor != "" && old == "" {
						updates := make([]string, len(cols))
						for i, c := range cols {
							updates[i] = c + "=excluded." + c
						}
						query += " ON CONFLICT DO UPDATE SET " + strings.Join(updates, ",")
					}
					res, err := tx.ExecContext(ctx, query, args...)
					if err != nil {
						return fmt.Errorf("import %s: %w", t.name, err)
					}
					n, err = res.LastInsertId()
					if err != nil {
						return err
					}
				}
				if old != "" {
					if _, exists := ids[t.name][old]; exists {
						return ErrConflict
					}
					ids[t.name][old] = n
					if t.name == "efforts" {
						local = n
					}
				}
			}
		}
		for _, t := range portableTables {
			args := []any{local}
			if strings.Count(t.where, "?") == 2 {
				args = append(args, local)
			}
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.name+" WHERE "+t.where, args...).Scan(&count); err != nil {
				return err
			}
			if count != len(cp.Tables[t.name]) {
				return ErrConflict
			}
		}
		if len(cp.Tables["queues"]) > 0 {
			q, _, err := loadQueue(ctx, tx, local)
			if err != nil {
				return err
			}
			if model.ValidateTasks(q.Tasks) != nil || model.QueueHash(q.Tasks) != q.Hash {
				return ErrConflict
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE efforts SET execution_peer='' WHERE id=?", local); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO delegations(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,predecessor,digest,created)
 VALUES(?,?,?,?,?,?,?,'in','running',?,?,?,?)`, d.ID, d.Peer, d.Project, local, d.SourceEffort, local, d.BaseCommit, d.Request, d.Predecessor, digest, nowMS())
		if err != nil {
			return err
		}
		for tab, m := range ids {
			for remote, local := range m {
				if _, err = tx.ExecContext(ctx, "INSERT INTO peer_checkpoint_keys VALUES(?,?,?,?)", d.ID, tab, remote, local); err != nil {
					return err
				}
			}
		}
		if attach != nil {
			return attach()
		}
		return nil
	})
	return local, err
}
