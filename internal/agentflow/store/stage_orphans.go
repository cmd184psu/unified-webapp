// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

// stageFoldersWithoutRow lists the directory entries directly under stagesDir
// (oldest first) whose names do not match a stages row. An unreadable
// filesystem entry or database row is reported as an error rather than
// silently treated as an orphan.
func stageFoldersWithoutRow(ctx context.Context, stagesDir string, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]string, error) {
	entries, err := os.ReadDir(stagesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	type folder struct {
		name string
		mod  int64
	}
	var folders []folder
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		folders = append(folders, folder{name: e.Name(), mod: info.ModTime().UnixNano()})
	}
	sort.SliceStable(folders, func(i, j int) bool {
		if folders[i].mod != folders[j].mod {
			return folders[i].mod < folders[j].mod
		}
		return folders[i].name < folders[j].name
	})

	rows, err := q.QueryContext(ctx, `SELECT `+stageCols+` FROM stages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	have := make(map[string]struct{})
	for rows.Next() {
		st, err := scanStage(rows)
		if err != nil {
			return nil, err
		}
		have[strconv.FormatInt(st.ID, 10)] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []string
	for _, f := range folders {
		if _, ok := have[f.name]; !ok {
			out = append(out, f.name)
		}
	}
	return out, nil
}

// StageFoldersWithoutRow lists the folders under stages/ that have no matching
// stages row, oldest first. It accepts an optional context, stages or data
// directory, and store or database handle so callers and tests can use either
// form.
func (s *Store) StageFoldersWithoutRow(args ...any) ([]string, error) {
	ctx := context.Background()
	stagesDir := filepath.Join(s.DataDir(), "stages")
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			ctx = v
		case string:
			if info, err := os.Stat(filepath.Join(v, "stages")); err == nil && info.IsDir() {
				stagesDir = filepath.Join(v, "stages")
			} else {
				stagesDir = v
			}
		}
	}
	return stageFoldersWithoutRow(ctx, stagesDir, s.db)
}

// StageFoldersWithoutRow is the package-level form.
func StageFoldersWithoutRow(args ...any) ([]string, error) {
	ctx := context.Background()
	var stagesDir string
	var dataDir string
	var storePtr *Store
	var q interface {
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	}
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			ctx = v
		case *Store:
			storePtr = v
		case string:
			if info, err := os.Stat(filepath.Join(v, "stages")); err == nil && info.IsDir() {
				dataDir = v
			} else {
				stagesDir = v
			}
		case *sql.DB:
			q = v
		case *sql.Tx:
			q = v
		}
	}
	if storePtr != nil {
		if stagesDir == "" {
			if dataDir != "" {
				stagesDir = filepath.Join(dataDir, "stages")
			} else {
				stagesDir = filepath.Join(storePtr.DataDir(), "stages")
			}
		}
		if q == nil {
			q = storePtr.db
		}
		return stageFoldersWithoutRow(ctx, stagesDir, q)
	}
	if q != nil {
		if stagesDir == "" && dataDir != "" {
			stagesDir = filepath.Join(dataDir, "stages")
		}
		if stagesDir == "" {
			return nil, fmt.Errorf("StageFoldersWithoutRow: stages directory required")
		}
		return stageFoldersWithoutRow(ctx, stagesDir, q)
	}
	base := dataDir
	if base == "" && stagesDir != "" {
		base = filepath.Dir(stagesDir)
	}
	if base != "" {
		s, err := Open(filepath.Join(base, "agentflow.db"))
		if err == nil {
			defer s.Close()
			sd := stagesDir
			if sd == "" {
				sd = filepath.Join(base, "stages")
			}
			return s.StageFoldersWithoutRow(sd)
		}
	}
	return nil, fmt.Errorf("StageFoldersWithoutRow: store or database required")
}


