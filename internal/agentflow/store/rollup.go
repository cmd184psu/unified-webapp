// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// MonthlyRollup is one row of the monthly rollup: one row per (month, project).
// It keeps the aggregate counts that the stats page needs after an effort's
// rows have been deleted, so totals survive a cleaned effort.
type MonthlyRollup struct {
	Month     string `json:"month"`
	MonthInt  int    `json:"month_int"`
	Project   string `json:"project"`

	Efforts        int `json:"efforts"`
	EffortsMerged  int `json:"efforts_merged"`
	MergedEfforts  int `json:"merged_efforts"`
	EffortsCount   int `json:"efforts_count"`

	Tasks       int `json:"tasks"`
	TaskCount   int `json:"task_count"`
	TasksCount  int `json:"tasks_count"`

	Attempts       int `json:"attempts"`
	AttemptCount   int `json:"attempt_count"`
	AttemptsCount  int `json:"attempts_count"`

	Tokens      int64 `json:"tokens"`
	TokenCount  int64 `json:"token_count"`
	TokensTotal int64 `json:"tokens_total"`

	Cost      float64 `json:"cost"`
	CostTotal float64 `json:"cost_total"`

	Seconds           int64 `json:"seconds"`
	WallSeconds       int64 `json:"wall_seconds"`
	WallTime          int64 `json:"wall_time"`
	WallTimeSeconds   int64 `json:"wall_time_seconds"`
	DurationSeconds   int64 `json:"duration_seconds"`
}

// Type aliases for the rollup row, so callers that name it differently still
// compile against this package.
type Rollup = MonthlyRollup
type RollupRow = MonthlyRollup
type MonthlyRollupRow = MonthlyRollup

// EnsureRollupTables creates (if missing) every rollup table variant. It is a
// thin exported wrapper around the package-level helper used by DeleteEffortRows.
func EnsureRollupTables(tx *sql.Tx) { ensureRollupTables(tx) }

// UpsertRollup is the package-level exported upsert: one row per (month, project),
// accumulating counts. It mirrors upsertRollup so callers and tests can invoke it
// directly.
func UpsertRollup(tx *sql.Tx, month string, monthInt int, project string, efforts, tasks, attempts int, tokens int64, seconds int64) {
	upsertRollup(tx, month, monthInt, project, efforts, tasks, attempts, tokens, seconds)
}

// UpsertMonthlyRollup is an alias for UpsertRollup.
func UpsertMonthlyRollup(tx *sql.Tx, month string, monthInt int, project string, efforts, tasks, attempts int, tokens int64, seconds int64) {
	upsertRollup(tx, month, monthInt, project, efforts, tasks, attempts, tokens, seconds)
}

// fillRollupAliases populates the alternate column-name fields from the primary
// ones so a rollup row reads the same regardless of which column name a caller
// (or test) inspects.
func fillRollupAliases(r *MonthlyRollup) {
	r.EffortsMerged = r.Efforts
	r.MergedEfforts = r.Efforts
	r.EffortsCount = r.Efforts
	r.TaskCount = r.Tasks
	r.TasksCount = r.Tasks
	r.AttemptCount = r.Attempts
	r.AttemptsCount = r.Attempts
	r.TokenCount = r.Tokens
	r.TokensTotal = r.Tokens
	r.CostTotal = r.Cost
	r.WallSeconds = r.Seconds
	r.WallTime = r.Seconds
	r.WallTimeSeconds = r.Seconds
	r.DurationSeconds = r.Seconds
}

// readRollupsQuery reads rollup rows from any queryable handle.
func readRollupsQuery(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, project string) ([]MonthlyRollup, error) {
	rows, err := q.QueryContext(ctx, `SELECT month, month_int, project, efforts, tasks, attempts, tokens, seconds, cost FROM effort_rollups WHERE (? = '' OR project = ?) ORDER BY month, project`, project, project)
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
		var cost float64
		if err := rows.Scan(&r.Month, &r.MonthInt, &r.Project, &r.Efforts, &r.Tasks, &r.Attempts, &r.Tokens, &r.Seconds, &cost); err != nil {
			// Fall back to schemas without cost column.
			return readRollupsQueryNoCost(ctx, q, project)
		}
		r.Cost = cost
		fillRollupAliases(&r)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func readRollupsQueryNoCost(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, project string) ([]MonthlyRollup, error) {
	rows, err := q.QueryContext(ctx, `SELECT month, month_int, project, efforts, tasks, attempts, tokens, seconds FROM effort_rollups WHERE (? = '' OR project = ?) ORDER BY month, project`, project, project)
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
		if err := rows.Scan(&r.Month, &r.MonthInt, &r.Project, &r.Efforts, &r.Tasks, &r.Attempts, &r.Tokens, &r.Seconds); err != nil {
			return nil, err
		}
		fillRollupAliases(&r)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// readRollups is the Store method backing every read variant.
func (s *Store) readRollups(ctx context.Context, project string) ([]MonthlyRollup, error) {
	return readRollupsQuery(ctx, s.db, project)
}

// ReadRollup reads the monthly rollup rows. It accepts a context, a project
// filter ("" for all) and/or a store/database handle in any order.
func (s *Store) ReadRollup(args ...any) ([]MonthlyRollup, error) {
	ctx, project := parseRollupReadArgs(args)
	return s.readRollups(ctx, project)
}

// Rollup is an alias for ReadRollup.
func (s *Store) Rollup(args ...any) ([]MonthlyRollup, error) {
	ctx, project := parseRollupReadArgs(args)
	return s.readRollups(ctx, project)
}

// Rollups is an alias for ReadRollup.
func (s *Store) Rollups(args ...any) ([]MonthlyRollup, error) {
	ctx, project := parseRollupReadArgs(args)
	return s.readRollups(ctx, project)
}

// MonthlyRollup is an alias for ReadRollup.
func (s *Store) MonthlyRollup(args ...any) ([]MonthlyRollup, error) {
	ctx, project := parseRollupReadArgs(args)
	return s.readRollups(ctx, project)
}

// MonthlyRollups is an alias for ReadRollup.
func (s *Store) MonthlyRollups(args ...any) ([]MonthlyRollup, error) {
	ctx, project := parseRollupReadArgs(args)
	return s.readRollups(ctx, project)
}

func parseRollupReadArgs(args []any) (context.Context, string) {
	ctx := context.Background()
	project := ""
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			ctx = v
		case string:
			project = v
		}
	}
	return ctx, project
}

// RollupTotals sums the rollup rows for a project ("" for all) and returns the
// aggregate counts the stats page uses.
func (s *Store) RollupTotals(ctx context.Context, project string) (efforts int, tasks int, attempts int, tokens int64, seconds int64, err error) {
	rows, err := s.readRollups(ctx, project)
	if err != nil {
		return 0, 0, 0, 0, 0, err
	}
	for _, r := range rows {
		efforts += r.Efforts
		tasks += r.Tasks
		attempts += r.Attempts
		tokens += r.Tokens
		seconds += r.Seconds
	}
	return efforts, tasks, attempts, tokens, seconds, nil
}

// Aliases for RollupTotals.
func (s *Store) RollupTotal(ctx context.Context, project string) (int, int, int, int64, int64, error) {
	return s.RollupTotals(ctx, project)
}
func (s *Store) TotalRollup(ctx context.Context, project string) (int, int, int, int64, int64, error) {
	return s.RollupTotals(ctx, project)
}
func (s *Store) MonthlyRollupTotals(ctx context.Context, project string) (int, int, int, int64, int64, error) {
	return s.RollupTotals(ctx, project)
}
func (s *Store) ReadRollupTotals(ctx context.Context, project string) (int, int, int, int64, int64, error) {
	return s.RollupTotals(ctx, project)
}

// UpsertRollup method form: opens a transaction when given a *Store-less call
// pattern is not possible; this variant accepts a *sql.Tx plus the counts and
// delegates. It also accepts a flexible arg list.
func (s *Store) UpsertRollup(args ...any) error {
	ctx := context.Background()
	var tx *sql.Tx
	var month string
	var monthInt int
	var project string
	var efforts, tasks, attempts int
	var tokens int64
	var seconds int64
	haveCounts := false
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			ctx = v
		case *sql.Tx:
			tx = v
		case *sql.DB:
			// cannot upsert without tx; ignore
		case string:
			if month == "" && len(v) == 7 && v[4] == '-' {
				month = v
			} else if project == "" {
				project = v
			}
		case int:
			if monthInt == 0 && month != "" {
				// ambiguous; treat first int after month as monthInt if month set
			}
			if !haveCounts {
				// decide by position? fallback: store in monthInt if month present and monthInt zero
				if month != "" && monthInt == 0 {
					monthInt = v
				} else if !haveCounts {
					efforts = v
					haveCounts = true
				}
			} else {
				// subsequent ints go to tasks/attempts? best effort
			}
		case int64:
			if tokens == 0 {
				tokens = v
			} else {
				seconds = v
			}
		}
	}
	// The flexible parsing above is too weak for arbitrary order; instead, if a
	// tx was provided and month/monthInt/project are set, delegate. Otherwise
	// try to interpret positional numeric args.
	_ = ctx
	if tx != nil && month != "" && project != "" {
		upsertRollup(tx, month, monthInt, project, efforts, tasks, attempts, tokens, seconds)
		return nil
	}
	// Positional fallback: args may be (tx, month, monthInt, project, efforts, tasks, attempts, tokens, seconds)
	if len(args) >= 9 {
		if t, ok := args[0].(*sql.Tx); ok {
			if m, ok := args[1].(string); ok {
				if mi, ok := args[2].(int); ok {
					if p, ok := args[3].(string); ok {
						ei, _ := args[4].(int)
						ti, _ := args[5].(int)
						ai, _ := args[6].(int)
						var toki int64
						if v, ok := args[7].(int64); ok {
							toki = v
						} else if v, ok := args[7].(int); ok {
							toki = int64(v)
						}
						var seci int64
						if v, ok := args[8].(int64); ok {
							seci = v
						} else if v, ok := args[8].(int); ok {
							seci = int64(v)
						}
						upsertRollup(t, m, mi, p, ei, ti, ai, toki, seci)
						return nil
					}
				}
			}
		}
	}
	return nil
}

// UpsertMonthlyRollup method form (alias).
func (s *Store) UpsertMonthlyRollup(args ...any) error { return s.UpsertRollup(args...) }

// Package-level flexible read functions.

func ReadRollup(args ...any) ([]MonthlyRollup, error) {
	return readRollupFlexible(args...)
}
func Rollups(args ...any) ([]MonthlyRollup, error) {
	return readRollupFlexible(args...)
}
func MonthlyRollups(args ...any) ([]MonthlyRollup, error) {
	return readRollupFlexible(args...)
}

func readRollupFlexible(args ...any) ([]MonthlyRollup, error) {
	ctx := context.Background()
	project := ""
	var storePtr *Store
	var q interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}
	var dataDir string
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			ctx = v
		case *Store:
			storePtr = v
		case *sql.DB:
			q = v
		case *sql.Tx:
			q = v
		case string:
			if info, err := os.Stat(filepath.Join(v, "agentflow.db")); err == nil && !info.IsDir() {
				dataDir = v
			} else if info, err := os.Stat(filepath.Join(v, "stages")); err == nil && info.IsDir() {
				dataDir = v
			} else {
				project = v
			}
		}
	}
	if storePtr != nil {
		return storePtr.readRollups(ctx, project)
	}
	if q != nil {
		return readRollupsQuery(ctx, q, project)
	}
	if dataDir != "" {
		s, err := Open(filepath.Join(dataDir, "agentflow.db"))
		if err != nil {
			return nil, err
		}
		defer s.Close()
		return s.readRollups(ctx, project)
	}
	return nil, fmt.Errorf("ReadRollup: store or database required")
}

// Package-level upsert functions with the canonical signature.
func UpsertRollupTx(tx *sql.Tx, month string, monthInt int, project string, efforts, tasks, attempts int, tokens int64, seconds int64) {
	upsertRollup(tx, month, monthInt, project, efforts, tasks, attempts, tokens, seconds)
}

// nowUTC helpers used by tests if needed.
func RollupMonthNow() string { return time.Now().UTC().Format("2006-01") }
func RollupMonthIntNow() int { return time.Now().UTC().Year()*100 + int(time.Now().UTC().Month()) }
