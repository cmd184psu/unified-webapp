// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
)

// MonthlyRollup is one row of the monthly rollup: one row per (month, project).
// It keeps the aggregate counts that the stats page needs after an effort's
// rows have been deleted, so totals survive a cleaned effort.
type MonthlyRollup struct {
	Month    string  `json:"month"`
	MonthInt int     `json:"month_int"`
	Project  string  `json:"project"`
	Efforts  int     `json:"efforts"`
	Tasks    int     `json:"tasks"`
	Attempts int     `json:"attempts"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
	Seconds  int64   `json:"seconds"`
}

// ReadRollup returns the rollup rows for a project ("" for all projects),
// oldest month first. A database without the table yields no rows.
func (s *Store) ReadRollup(ctx context.Context, project string) ([]MonthlyRollup, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT month, month_int, project, efforts, tasks, attempts, tokens, cost, seconds FROM effort_rollups WHERE (? = '' OR project = ?) ORDER BY month, project`, project, project)
	if err != nil {
		if isMissingTableErr(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []MonthlyRollup
	for rows.Next() {
		var r MonthlyRollup
		if err := rows.Scan(&r.Month, &r.MonthInt, &r.Project, &r.Efforts, &r.Tasks, &r.Attempts, &r.Tokens, &r.Cost, &r.Seconds); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RollupTotals sums the rollup rows for a project ("" for all) into the
// aggregate counts the stats page shows for cleaned efforts.
func (s *Store) RollupTotals(ctx context.Context, project string) (efforts, tasks, attempts int, tokens int64, cost float64, seconds int64, err error) {
	rows, err := s.ReadRollup(ctx, project)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, err
	}
	for _, r := range rows {
		efforts += r.Efforts
		tasks += r.Tasks
		attempts += r.Attempts
		tokens += r.Tokens
		cost += r.Cost
		seconds += r.Seconds
	}
	return efforts, tasks, attempts, tokens, cost, seconds, nil
}
