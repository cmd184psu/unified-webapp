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

// TestStageHomePruneSkipsReviewPendingAttempt pins the eligibility rule of
// AF-DISK-1 R2 through the engine's existing prune entry points: a finished
// stage whose home is still owned by an open attempt (the review-pending state
// left behind when submitReview cannot pick a reviewer) must survive, while a
// finished stage of a closed attempt is still pruned.
//
// The fixture is synthetic: real store rows in a t.TempDir() SQLite file and
// homes created under the engine's DataDir. No lane, runner or clock is
// involved, and stage_home_keep_days is 0 so every finished stage is inside
// the keep window on both the forced and the age path.
func TestStageHomePruneSkipsReviewPendingAttempt(t *testing.T) {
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

func TestStageHomePruneProtectsLiveAndRetryableHomes(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "age"
		if force {
			name = "manual"
		}
		t.Run(name, func(t *testing.T) {
			h := newDispHarness(t)
			ctx := context.Background()
			if err := h.st.UpdateSettings(ctx, "t", map[string]string{"stage_home_keep_days": "0"}); err != nil {
				t.Fatal(err)
			}
			cases := []struct {
				name, state, outcome, attempt string
				finished                      int64
				pruned                        bool
			}{
				{"queued", model.StageQueued, "", "", 100, false},
				{"running", model.StageRunning, "", "", 200, false},
				{"review pending", model.StageDone, OutcomePass, "", 300, false},
				{"infra retry pending", model.StageDone, OutcomeInfraTimeout, "", 400, false},
				{"repairable failure", model.StageDone, OutcomePass, model.OutcomeFailed, 500, false},
				{"operator retry", model.StageDone, OutcomePass, model.OutcomeBlocked, 600, false},
				{"unknown completion", model.StageDone, OutcomePass, model.OutcomePassed, 0, false},
				{"closed safe attempt", model.StageDone, OutcomePass, model.OutcomePassed, 700, true},
			}
			f := h.dispProject("prune", "any", indep(len(cases)))
			markers := make([]string, len(cases))
			for i, tc := range cases {
				stage := stageHomeFixture(t, h, f.tasks[i].ID, tc.state, tc.outcome, tc.attempt, tc.finished)
				markers[i] = seedStageHome(t, h, stage)
			}
			n, err := h.eng.PruneExpiredStageHomes(ctx, force)
			if err != nil {
				t.Fatal(err)
			}
			if n != 1 {
				t.Errorf("%s prune removed %d homes, want 1", name, n)
			}
			for i, tc := range cases {
				_, err := os.Stat(markers[i])
				if tc.pruned && !os.IsNotExist(err) {
					t.Errorf("%s home survived: %v", tc.name, err)
				}
				if !tc.pruned && err != nil {
					t.Errorf("%s home was removed: %v", tc.name, err)
				}
			}
		})
	}
}

func stageHomeFixture(t *testing.T, h *harness, task int64, state, outcome, attempt string, finished int64) int64 {
	t.Helper()
	ctx := context.Background()
	a, err := h.st.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	st, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if state != model.StageQueued {
		if err := h.st.StartStage(ctx, st.ID, "job-1"); err != nil {
			t.Fatal(err)
		}
	}
	if state == model.StageDone {
		if err := h.st.FinishStage(ctx, st.ID, outcome, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if attempt != "" {
		if err := h.st.FinishAttempt(ctx, a.ID, attempt, "", "m2"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.st.DB().ExecContext(ctx, "UPDATE stages SET finished = ? WHERE id = ?", finished, st.ID); err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func TestStageHomePruneBoundedFinishedOrder(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("order", "any", indep(stageHomeBatchSize+3))
	var markers []string
	for i, task := range f.tasks {
		finished := int64(2000)
		if i == len(f.tasks)-1 {
			finished = 1000
		}
		stage := stageHomeFixture(t, h, task.ID, model.StageDone, OutcomePass, model.OutcomePassed, finished)
		markers = append(markers, seedStageHome(t, h, stage))
	}
	// The highest id finished first. The remaining rows tie on finished.
	n, err := h.eng.PruneStageHomesNow(ctx)
	if err != nil || n != stageHomeBatchSize {
		t.Fatalf("first pass = %d, %v; want %d", n, err, stageHomeBatchSize)
	}
	for i, marker := range markers {
		_, err := os.Stat(marker)
		wantGone := i < stageHomeBatchSize-1 || i == len(markers)-1
		if (wantGone && !os.IsNotExist(err)) || (!wantGone && err != nil) {
			t.Fatalf("marker %d: wantGone=%v, stat=%v", i, wantGone, err)
		}
	}
	n, err = h.eng.PruneStageHomesNow(ctx)
	if err != nil || n != 3 {
		t.Fatalf("second pass = %d, %v; want 3", n, err)
	}
	n, err = h.eng.PruneStageHomesNow(ctx)
	if err != nil || n != 0 {
		t.Fatalf("completed pass = %d, %v; want 0", n, err)
	}
}

func TestStageHomePrunePressureStopsAfterRecovery(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("pressure", "any", indep(3))
	var ids []int64
	var markers []string
	for i, task := range f.tasks {
		stage := stageHomeFixture(t, h, task.ID, model.StageDone, OutcomePass, model.OutcomePassed, int64(1000+i))
		ids = append(ids, stage)
		markers = append(markers, seedStageHome(t, h, stage))
	}
	lease := h.eng.useStageHome(ids[0])
	calls := 0
	probe := func() (int64, error) {
		calls++
		if calls == 1 {
			return 35 * giB, nil
		}
		return 35*giB + 1, nil
	}
	h.eng.deps.StageHomeFreeSpace = probe
	n, err := h.eng.PruneStageHomesNow(ctx)
	lease()
	if err != nil || n != 1 || calls != 2 {
		t.Fatalf("pressure pass = %d, %v; probes = %d", n, err, calls)
	}
	for i, marker := range markers {
		_, err := os.Stat(marker)
		if (i == 1 && !os.IsNotExist(err)) || (i != 1 && err != nil) {
			t.Fatalf("pressure marker %d: %v", i, err)
		}
	}
}

func TestStageHomePruneRechecksFinishedAndOwner(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("recheck", "any", indep(2))
	stale := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	live := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, model.OutcomePassed, 2000)
	staleMarker, liveMarker := seedStageHome(t, h, stale), seedStageHome(t, h, live)
	candidates, err := h.st.StageHomeCandidates(ctx, 3000, store.StageHomeCandidate{}, 2)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("selection = %v, %v", candidates, err)
	}
	if _, err := h.st.DB().ExecContext(ctx, "UPDATE stages SET finished = 1500 WHERE id = ?", stale); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.StartAttempt(ctx, f.tasks[1].ID, model.AttemptRepair, t.TempDir(), "m2"); err != nil {
		t.Fatal(err)
	}
	for _, c := range candidates {
		removed, err := h.eng.pruneStageHomeCandidate(ctx, c, 3000, "manual")
		if err != nil || removed {
			t.Fatalf("stale selection %d removed=%v, err=%v", c.ID, removed, err)
		}
	}
	for _, marker := range []string{staleMarker, liveMarker} {
		if _, err := os.Stat(marker); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStageHomePruneRejectsDifferentPathOwners(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("paths", "any", indep(3))
	stageDirLink := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	homeLink := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, model.OutcomePassed, 2000)
	seat := stageHomeFixture(t, h, f.tasks[2].ID, model.StageDone, OutcomePass, model.OutcomePassed, 3000)
	seatMarker := seedStageHome(t, h, seat)
	if err := os.WriteFile(filepath.Join(h.eng.StageDir(seat), "seat.json"), []byte("lease-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	kept := filepath.Join(outside, "home", "kept")
	if err := os.Mkdir(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, h.eng.StageDir(stageDirLink)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.eng.StageDir(homeLink), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(kept), h.eng.StageHomeDir(homeLink)); err != nil {
		t.Fatal(err)
	}
	n, err := h.eng.PruneStageHomesNow(ctx)
	if err != nil || n != 0 {
		t.Fatalf("unsafe path pass = %d, %v", n, err)
	}
	for _, marker := range []string{seatMarker, kept} {
		if _, err := os.Stat(marker); err != nil {
			t.Fatal(err)
		}
	}
}

func newStageHomeHarness(t *testing.T) *harness {
	t.Helper()
	h := newDispHarness(t)
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return 35*giB + 1, nil }
	return h
}

func TestStageHomePruneMissingHomeDoesNotCount(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("missinghome", "any", indep(2))
	missing := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	present := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, model.OutcomePassed, 2000)
	seedStageHome(t, h, present)
	n, err := h.eng.PruneStageHomesNow(ctx)
	if err != nil || n != 1 {
		t.Fatalf("prune with an already-gone home = %d, %v", n, err)
	}
	var detail string
	if err := h.st.DB().QueryRowContext(ctx, `
		SELECT detail_json FROM events
		WHERE subject_type = 'stage' AND subject_id = CAST(? AS TEXT) AND action = 'stage.home_retired'
	`, missing).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if detail != `{"finished":1000,"reason":"manual","removed":false}` {
		t.Fatalf("missing-home event = %s", detail)
	}
	candidates, err := h.st.StageHomeCandidates(ctx, 3000, store.StageHomeCandidate{}, stageHomeBatchSize)
	if err != nil || len(candidates) != 0 {
		t.Fatalf("retired homes were selected again: %v, %v", candidates, err)
	}
}

// With stage_home_keep_days 0 a finished stage's home goes when its attempt
// passes: the next stage to finish sweeps the homes that became eligible.
func TestStageHomeAfterStageSweepsHomesOfPassedAttempts(t *testing.T) {
	h := newDispHarness(t)
	ctx := context.Background()
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"stage_home_keep_days": "0"}); err != nil {
		t.Fatal(err)
	}
	f := h.dispProject("sweep", "any", indep(2))
	finish := func(task int64, job string) (model.Attempt, model.Stage) {
		a, err := h.st.StartAttempt(ctx, task, model.AttemptNormal, t.TempDir(), "m1")
		if err != nil {
			t.Fatal(err)
		}
		st, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: a.ID, Role: "worker", Backend: "gpu", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.StartStage(ctx, st.ID, job); err != nil {
			t.Fatal(err)
		}
		if err := h.st.FinishStage(ctx, st.ID, OutcomePass, "", nil); err != nil {
			t.Fatal(err)
		}
		return a, st
	}
	a1, s1 := finish(f.tasks[0].ID, "job-1")
	m1 := seedStageHome(t, h, s1.ID)
	h.eng.pruneAfterStage(ctx, s1.ID)
	if _, err := os.Stat(m1); err != nil {
		t.Fatalf("home removed while its attempt is open: %v", err)
	}
	if err := h.st.FinishAttempt(ctx, a1.ID, model.OutcomePassed, "", "m2"); err != nil {
		t.Fatal(err)
	}
	_, s2 := finish(f.tasks[1].ID, "job-2")
	seedStageHome(t, h, s2.ID)
	h.eng.pruneAfterStage(ctx, s2.ID)
	if _, err := os.Stat(m1); !os.IsNotExist(err) {
		t.Fatalf("home of the passed attempt was not swept: %v", err)
	}
}

// A stage home is only read again by its own stage (the corrective follow-up
// continues the session inside the same stage), so once a task has a newer
// attempt, every finished stage of an older closed attempt is cold whatever
// its outcome. Before this rule only "pass" stages of passed attempts were
// reclaimable, so the failed, repaired, discarded and infra-failed stages that
// make up most of a troubled effort kept their homes forever (effort 130 held
// 125 GB across 599 stages).
func TestStageHomePruneReclaimsSupersededAttempts(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "age"
		if force {
			name = "manual"
		}
		t.Run(name, func(t *testing.T) {
			h := newDispHarness(t)
			ctx := context.Background()
			if err := h.st.UpdateSettings(ctx, "t", map[string]string{"stage_home_keep_days": "0"}); err != nil {
				t.Fatal(err)
			}
			f := h.dispProject("superseded", "any", indep(3))

			// Task 0: two closed attempts, the older ones ended in every kind of
			// non-pass outcome; the newest is the one that may still be repaired.
			old := []struct{ outcome, attempt string }{
				{OutcomeRepair, model.OutcomeFailed},
				{OutcomeInfraTimeout, model.OutcomeAbandoned},
				{OutcomeDiscarded, model.OutcomeAbandoned},
			}
			var oldMarkers []string
			for i, o := range old {
				stage := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, o.outcome, o.attempt, int64(100+i))
				oldMarkers = append(oldMarkers, seedStageHome(t, h, stage))
			}
			newest := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomeRepair, model.OutcomeFailed, 200)
			newestMarker := seedStageHome(t, h, newest)

			// Task 1: a single failed attempt is still the one a repair continues.
			only := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomeInfraTimeout, model.OutcomeFailed, 300)
			onlyMarker := seedStageHome(t, h, only)

			// Task 2: an older attempt that is closed, but a newer one is open
			// and its stage still running: only the older stage's home is cold.
			older := stageHomeFixture(t, h, f.tasks[2].ID, model.StageDone, OutcomeRepair, model.OutcomeFailed, 400)
			olderMarker := seedStageHome(t, h, older)
			running := stageHomeFixture(t, h, f.tasks[2].ID, model.StageRunning, "", "", 0)
			runningMarker := seedStageHome(t, h, running)

			n, err := h.eng.PruneExpiredStageHomes(ctx, force)
			if err != nil {
				t.Fatal(err)
			}
			if want := len(oldMarkers) + 1; n != want {
				t.Errorf("%s prune removed %d homes, want %d", name, n, want)
			}
			for i, m := range oldMarkers {
				if _, err := os.Stat(m); !os.IsNotExist(err) {
					t.Errorf("superseded attempt %d home survived: %v", i, err)
				}
			}
			if _, err := os.Stat(olderMarker); !os.IsNotExist(err) {
				t.Errorf("older closed attempt home survived beside an open newer one: %v", err)
			}
			for what, m := range map[string]string{"newest attempt": newestMarker, "only attempt": onlyMarker, "running stage": runningMarker} {
				if _, err := os.Stat(m); err != nil {
					t.Errorf("%s home was removed: %v", what, err)
				}
			}
		})
	}
}
