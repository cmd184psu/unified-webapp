package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestCleanSweepObsoleteNoCleanRecord(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	h.eng.cleanSweep(ctx)
	if _, err := h.st.GetEffort(ctx, effort); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("obsolete effort not cleaned: %v", err)
	}
}

func TestCleanSweepCleanRecordLeftAlone(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	if err := recordTrackerOutbox(ctx, h.st, effort, "ISSUE", "body", "posted", 0); err != nil {
		t.Fatal(err)
	}
	h.eng.cleanSweep(ctx)
	if _, err := h.st.GetEffort(ctx, effort); err != nil {
		t.Fatalf("effort removed despite clean record: %v", err)
	}
}

func TestCleanSweepFailedEffortLeftAlone(t *testing.T) {
	ctx := context.Background()
	repo, releaseCommit := obsoleteRepo(t)

	h := newHarness(t)
	data := t.TempDir()
	g, err := gitsvc.New(data)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = g, data }
	h.start()
	st := h.st
	if err := st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ReleaseBranch: "release", ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{{Key: "T1", Phase: "P", Title: "t", Prompt: "p", Acceptance: []string{"ok"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		att, err := st.StartAttempt(ctx, task.ID, model.AttemptNormal, "", "m1")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.FinishAttempt(ctx, att.ID, model.OutcomeFailed, "fp", "m2"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: obsoletePtrStatus(model.EffortComplete)}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, "t", eventReleaseMerged, ef.ID, ReleaseView{Branch: "release", Candidate: &gitsvc.ReleaseCandidate{Commit: releaseCommit}}); err != nil {
		t.Fatal(err)
	}

	h.eng.cleanSweep(ctx)
	if _, err := st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatalf("failed effort removed: %v", err)
	}
}

func TestCleanSweepCleanupAfterMergeOffRemovesNothing(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	data := h.eng.deps.DataDir
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off"}); err != nil {
		t.Fatal(err)
	}
	stageDir := filepath.Join(data, "stages", "12345")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.eng.cleanSweep(ctx)
	if _, err := os.Stat(stageDir); err != nil {
		t.Fatalf("stage folder removed despite off: %v", err)
	}
	if _, err := st.GetEffort(ctx, effort); err != nil {
		t.Fatalf("effort row removed despite off: %v", err)
	}
	var cnt int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE subject_type='effort' AND subject_id=? AND action=?`, strconv.FormatInt(effort, 10), eventCleanupSkipped).Scan(&cnt); err != nil || cnt == 0 {
		t.Fatalf("cleanup.skipped event missing: cnt=%d err=%v", cnt, err)
	}
}
