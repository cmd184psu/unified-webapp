// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// TestStageHomePruneSkipsReviewPendingAttemptDispatch pins the eligibility rule of
// AF-DISK-1 R2 through the engine's existing prune entry points: a finished
// stage whose home is still owned by an open attempt (the review-pending state
// left behind when submitReview cannot pick a reviewer) must survive, while a
// finished stage of a closed attempt is still pruned.
//
// The fixture is synthetic: real store rows in a t.TempDir() SQLite file and
// homes created under the engine's DataDir. No lane, runner or clock is
// involved, and stage_home_keep_days is 0 so every finished stage is inside
// the keep window on both the forced and the age path.
func TestStageHomePruneSkipsReviewPendingAttemptDispatch(t *testing.T) {
	h := newDispHarness(t)
	ctx := context.Background()
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"stage_home_keep_days": "0"}); err != nil {
		t.Fatal(err)
	}
	f := h.dispProject("alpha", "any", indep(2))

	// Review-pending: the stage is done and finished, the attempt is still open.
	pending, err := h.st.StartAttempt(ctx, f.tasks[0].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	pst, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: pending.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.StartStage(ctx, pst.ID, "job-1"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, pst.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}

	// Control: the same shape, but its attempt is closed, so its home is cold.
	closed, err := h.st.StartAttempt(ctx, f.tasks[1].ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	cst, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: closed.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.StartStage(ctx, cst.ID, "job-2"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishStage(ctx, cst.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.st.FinishAttempt(ctx, closed.ID, model.OutcomePassed, "", "m2"); err != nil {
		t.Fatal(err)
	}

	pendingMarker := seedStageHome(t, h, pst.ID)
	controlMarker := seedStageHome(t, h, cst.ID)

	// The forced path (what POST /api/stages/prune runs) must keep the
	// review-pending home and take only the control one.
	n, err := h.eng.PruneStageHomesNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pendingMarker); err != nil {
		t.Fatalf("review-pending stage %d home was pruned while attempt %d is open: %v", pst.ID, pending.ID, err)
	}
	if _, err := os.Stat(controlMarker); !os.IsNotExist(err) {
		t.Fatalf("completed control stage %d home survived a forced prune: %v", cst.ID, err)
	}
	if n != 1 {
		t.Fatalf("forced prune removed %d homes, want 1 (only the closed attempt's)", n)
	}
	for _, name := range []string{"prompt.md", "events.jsonl"} {
		if _, err := os.Stat(filepath.Join(h.eng.StageDir(cst.ID), name)); err != nil {
			t.Fatalf("control stage %s was removed with the home: %v", name, err)
		}
	}

	// The age path shares the same rule.
	n, err = h.eng.PruneExpiredStageHomes(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("age prune removed %d homes with only an open attempt left, want 0", n)
	}
	if _, err := os.Stat(pendingMarker); err != nil {
		t.Fatalf("review-pending home was pruned by the age path: %v", err)
	}

	// A second forced pass counts nothing: a missing home is already gone (R3).
	n, err = h.eng.PruneStageHomesNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("second forced prune removed %d homes, want 0", n)
	}
}

// seedStageHome creates a synthetic stage home with a marker file and the
// stage siblings that must outlive pruning, then returns the marker path.
func seedStageHome(t *testing.T, h *harness, stage int64) string {
	t.Helper()
	dir := h.eng.StageDir(stage)
	marker := filepath.Join(dir, "home", ".cache", "marker")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"prompt.md": "prompt", "events.jsonl": "{}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return marker
}
