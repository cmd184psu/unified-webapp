package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestCleanEffortMergedRemovesAll(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	data := h.eng.deps.DataDir

	// Register a stage so its folder is part of the effort's set.
	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: effort, Role: "worker", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, sg.ID, "job"); err != nil {
		// ignore
	}
	if err := st.FinishStage(ctx, sg.ID, model.OutcomePassed, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.eng.StageDir(sg.ID), 0o755); err != nil {
		t.Fatal(err)
	}

	// Baseline + task base files.
	if err := os.MkdirAll(filepath.Join(data, "baselines", strconv.FormatInt(effort, 10)), 0o755); err != nil {
		t.Fatal(err)
	}
	// Queue + result files.
	if err := os.MkdirAll(filepath.Join(data, "queues"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "results"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "queues", strconv.FormatInt(effort, 10)), []byte("q"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "results", strconv.FormatInt(effort, 10)), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.ListTasks(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		dir := filepath.Dir(h.eng.baseCommitFile(task.ID))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.eng.baseCommitFile(task.ID), []byte("base"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("cleanEffort: %v", err)
	}

	// No folder under stages/.
	if entries, err := os.ReadDir(filepath.Join(data, "stages")); err == nil {
		if len(entries) != 0 {
			t.Fatalf("stages dir still has %d entries", len(entries))
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	// Baseline dir gone.
	if _, err := os.Stat(filepath.Join(data, "baselines", strconv.FormatInt(effort, 10))); !os.IsNotExist(err) {
		t.Fatalf("baseline dir remains: %v", err)
	}
	// Queue + result files gone.
	if _, err := os.Stat(filepath.Join(data, "queues", strconv.FormatInt(effort, 10))); !os.IsNotExist(err) {
		t.Fatalf("queue file remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "results", strconv.FormatInt(effort, 10))); !os.IsNotExist(err) {
		t.Fatalf("result file remains: %v", err)
	}
	// Task base dirs gone.
	for _, task := range tasks {
		if _, err := os.Stat(filepath.Dir(h.eng.baseCommitFile(task.ID))); !os.IsNotExist(err) {
			t.Fatalf("task base dir remains for %d: %v", task.ID, err)
		}
	}
	// Rows gone.
	if _, err := st.GetEffort(ctx, effort); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("effort row remains: %v", err)
	}
	// Baseline DB row gone.
	var bc int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM baselines WHERE effort = ?`, effort).Scan(&bc); err == nil && bc != 0 {
		t.Fatalf("baseline row remains: %d", bc)
	}
	// Worktree container gone.
	if _, err := os.Stat(filepath.Join(data, "worktrees", "proj", "effort-"+strconv.FormatInt(effort, 10))); !os.IsNotExist(err) {
		t.Fatalf("worktree container remains: %v", err)
	}
	// Branches gone.
	proj, _ := st.GetProject(ctx, "proj")
	if proj.RepoPath != "" {
		if out := gitT(t, proj.RepoPath, "branch", "--list", "agentflow-task/effort-"+strconv.FormatInt(effort, 10)+"/*"); strings.TrimSpace(out) != "" {
			t.Fatalf("task branches remain: %s", out)
		}
		if out := gitT(t, proj.RepoPath, "branch", "--list", "af/effort-"+strconv.FormatInt(effort, 10)); strings.TrimSpace(out) != "" {
			t.Fatalf("integration branch remains: %s", out)
		}
	}
	// Rollup counts it.
	var n int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM effort_rollups`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("rollup count = %d, err = %v", n, err)
	}
	// Summary survives in tracker_outbox.
	row, err := loadTrackerOutbox(ctx, st, effort)
	if err != nil || row == nil {
		t.Fatalf("summary outbox missing: %v", err)
	}
	if !strings.Contains(row.body, "Effort") {
		t.Fatalf("summary body missing: %s", row.body)
	}

	// Second call removes nothing and does not error.
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("second cleanEffort: %v", err)
	}
}

func TestCleanEffortIdempotentSecondCall(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("second call: %v", err)
	}
}

func TestCleanEffortFailedTaskLosesNothing(t *testing.T) {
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

	if err := h.eng.cleanEffort(ctx, ef.ID); err == nil {
		t.Fatal("expected refusal for failed task")
	}
	// Row remains.
	if _, err := st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatalf("effort row removed despite failure: %v", err)
	}
	// Stage folder (if any) remains; base dirs remain.
}

func TestCleanEffortUnmergedLosesNothing(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	proj, err := h.st.GetProject(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	// point release_merged at an unmerged commit
	gitT(t, proj.RepoPath, "switch", "-q", "main")
	writeFile(t, filepath.Join(proj.RepoPath, "unmerged.txt"), "unmerged\n")
	gitT(t, proj.RepoPath, "add", ".")
	gitT(t, proj.RepoPath, "commit", "-qm", "unmerged commit")
	unmergedCommit := gitT(t, proj.RepoPath, "rev-parse", "HEAD")
	gitT(t, proj.RepoPath, "switch", "-q", "release")
	if err := h.eng.noteEffort(ctx, "t", eventReleaseMerged, effort, ReleaseView{Branch: "release", Candidate: &gitsvc.ReleaseCandidate{Commit: unmergedCommit}}); err != nil {
		t.Fatal(err)
	}

	if err := h.eng.cleanEffort(ctx, effort); err == nil {
		t.Fatal("expected refusal for unmerged")
	}
	if _, err := h.st.GetEffort(ctx, effort); err != nil {
		t.Fatalf("effort row removed despite unmerged: %v", err)
	}
}

func TestCleanEffortCleanupAfterMergeOffRemovesNothing(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	data := h.eng.deps.DataDir
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	// stage folder that should remain
	stageDir := filepath.Join(data, "stages", "12345")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("cleanEffort off: %v", err)
	}
	if _, err := os.Stat(stageDir); err != nil {
		t.Fatalf("stage folder removed despite off: %v", err)
	}
	if _, err := st.GetEffort(ctx, effort); err != nil {
		t.Fatalf("effort row removed despite off: %v", err)
	}
	// cleanup.skipped event recorded.
	// check via direct query
	var cnt int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE subject_type='effort' AND subject_id=? AND action=?`, strconv.FormatInt(effort, 10), eventCleanupSkipped).Scan(&cnt); err != nil || cnt == 0 {
		t.Fatalf("cleanup.skipped event missing: cnt=%d err=%v", cnt, err)
	}
}
func TestCleanEffortQueuedRefusal(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	tr := &fakeTracker{fail: true}
	_ = postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17")
	if !h.eng.trackerCommentPending(ctx, effort) {
		t.Fatal("expected queued")
	}
	if err := h.eng.cleanEffort(ctx, effort); err == nil {
		t.Fatal("expected refusal while queued")
	}
}
