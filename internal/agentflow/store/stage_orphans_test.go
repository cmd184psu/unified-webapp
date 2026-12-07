// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStageFoldersWithoutRow(t *testing.T) {
	t.Run("folder with row", func(t *testing.T) {
		s, _ := openTemp(t)
		newProject(t, s, "proj")
		e := newEffort(t, s, "proj")
		stagesDir := filepath.Join(s.DataDir(), "stages")
		if err := os.MkdirAll(filepath.Join(stagesDir, "1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO stages (id, effort, role, state) VALUES (1, ?, 'worker', 'queued')`, e.ID); err != nil {
			t.Fatal(err)
		}
		got, err := s.StageFoldersWithoutRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Fatalf("got %v, want none", got)
		}
	})

	t.Run("folder without row", func(t *testing.T) {
		s, _ := openTemp(t)
		stagesDir := filepath.Join(s.DataDir(), "stages")
		if err := os.MkdirAll(filepath.Join(stagesDir, "2"), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := s.StageFoldersWithoutRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != "2" {
			t.Fatalf("got %v, want [2]", got)
		}
	})

	t.Run("unreadable row", func(t *testing.T) {
		s, _ := openTemp(t)
		newProject(t, s, "proj")
		e := newEffort(t, s, "proj")
		stagesDir := filepath.Join(s.DataDir(), "stages")
		if err := os.MkdirAll(filepath.Join(stagesDir, "3"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO stages (id, effort, role, state, relaxations_json) VALUES (3, ?, 'worker', 'queued', '{bad')`, e.ID); err != nil {
			t.Fatal(err)
		}
		got, err := s.StageFoldersWithoutRow(ctx)
		if err == nil {
			t.Fatalf("expected error, got %v", got)
		}
	})
}
