// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// TestStageHomeOrphansRemovedAsGuardedPlanAction checks the D6 orphan sweep:
// a stage folder with no stages row is removed on the pass, while a folder
// that belongs to a running stage is kept.
func TestStageHomeOrphansRemovedAsGuardedPlanAction(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	dataDir := h.eng.deps.DataDir
	stagesDir := filepath.Join(dataDir, "stages")

	// Orphan: a folder with no stages row.
	orphan := filepath.Join(stagesDir, "99999")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}

	// Running folder: a stage row that is not done.
	f := h.dispProject("orphans", "any", indep(1))
	a, err := h.st.StartAttempt(ctx, f.tasks[0].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.StartStage(ctx, st.ID, "job-1"); err != nil {
		t.Fatal(err)
	}
	runningFolder := filepath.Join(stagesDir, strconv.FormatInt(st.ID, 10))
	if err := os.MkdirAll(runningFolder, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := h.eng.PruneStageHomesNow(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan folder survived: %v", err)
	}
	if _, err := os.Stat(runningFolder); err != nil {
		t.Fatalf("running folder was removed: %v", err)
	}
}

// A failing guard leaves both folders exactly as they were: the sweep deletes
// only through guarded remove_path plan actions, so an action whose guard
// refuses (the path is refused outright, or the stage is still running)
// removes nothing.
func TestStageHomeOrphanFailingGuardKeepsFolders(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	dataDir := h.eng.deps.DataDir
	stagesDir := filepath.Join(dataDir, "stages")

	orphan := filepath.Join(stagesDir, "88888")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}

	// A folder that belongs to a running stage.
	f := h.dispProject("orphan-guard", "any", indep(1))
	a, err := h.st.StartAttempt(ctx, f.tasks[0].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.StartStage(ctx, st.ID, "job-2"); err != nil {
		t.Fatal(err)
	}
	runningFolder := filepath.Join(stagesDir, strconv.FormatInt(st.ID, 10))
	if err := os.MkdirAll(runningFolder, 0o755); err != nil {
		t.Fatal(err)
	}

	// The first guard refuses outright; the second is the sweep's running check
	// and refuses because the stage is still running.
	plan := CleanPlan{Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: orphan, Guard: func(context.Context) bool { return false }},
		{Kind: CleanRemovePath, Path: runningFolder, Guard: func(context.Context) bool {
			row, err := h.st.GetStage(ctx, st.ID)
			return err == nil && row.State == model.StageDone
		}},
	}}
	res, err := h.eng.runCleanPlanResult(ctx, dataDir, plan)
	if err != nil {
		t.Fatal(err)
	}
	if res.BytesFreed != 0 {
		t.Fatalf("a failing guard freed %d bytes", res.BytesFreed)
	}
	for _, p := range []string{orphan, runningFolder} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s removed despite a failing guard: %v", p, err)
		}
	}
}
