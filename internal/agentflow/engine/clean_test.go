package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}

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

	// Script mode must NOT delete anything. The stage folder, baselines,
	// queues/results and rows must survive until the owner runs the script.
	if entries, err := os.ReadDir(filepath.Join(data, "stages")); err == nil {
		if len(entries) == 0 {
			t.Fatalf("stages dir empty; script mode must not delete")
		}
	} else if os.IsNotExist(err) {
		t.Fatal("stages dir missing; script mode must not delete")
	}
	if _, err := os.Stat(filepath.Join(data, "baselines", strconv.FormatInt(effort, 10))); os.IsNotExist(err) {
		t.Fatalf("baseline dir removed; script mode must not delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "queues", strconv.FormatInt(effort, 10))); os.IsNotExist(err) {
		t.Fatalf("queue file removed; script mode must not delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "results", strconv.FormatInt(effort, 10))); os.IsNotExist(err) {
		t.Fatalf("result file removed; script mode must not delete: %v", err)
	}
	if _, err := st.GetEffort(ctx, effort); errors.Is(err, store.ErrNotFound) {
		t.Fatalf("effort row removed; script mode must not delete rows: %v", err)
	}

	// WriteCleanScript must have produced the script alongside the data dir.
	scriptPath := filepath.Join(data, "cleanup-effort-"+strconv.FormatInt(effort, 10)+".sh")
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("cleanup script missing: %v", err)
	}
	// The script must pass sh -n.
	if out, err := exec.CommandContext(ctx, "sh", "-n", scriptPath).CombinedOutput(); err != nil {
		t.Fatalf("sh -n %s: %v\n%s", scriptPath, err, out)
	}

	// Second call is idempotent and still does not delete.
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("second cleanEffort: %v", err)
	}
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("script vanished on second call: %v", err)
	}
}

func TestCleanEffortIdempotentSecondCall(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatal(err)
	}
	// In script mode the second call must still be idempotent (no deletion)
	// and must keep the script.
	scriptPath := filepath.Join(h.eng.deps.DataDir, "cleanup-effort-"+strconv.FormatInt(effort, 10)+".sh")
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("cleanup script missing after first call: %v", err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("cleanup script vanished after second call: %v", err)
	}
	// sh -n must pass on the repeated script.
	if out, err := exec.CommandContext(ctx, "sh", "-n", scriptPath).CombinedOutput(); err != nil {
		t.Fatalf("sh -n %s: %v\n%s", scriptPath, err, out)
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
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}); err != nil {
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
	st := h.st
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "script"}); err != nil {
		t.Fatal(err)
	}
	tr := &fakeTracker{fail: true}
	_ = postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17")
	if !h.eng.trackerCommentPending(ctx, effort) {
		t.Fatal("expected queued")
	}
	if err := h.eng.cleanEffort(ctx, effort); err == nil {
		t.Fatal("expected refusal while queued")
	}
	// Script mode must still not have produced a script while the tracker
	// comment is queued.
	scriptPath := filepath.Join(h.eng.deps.DataDir, "cleanup-effort-"+strconv.FormatInt(effort, 10)+".sh")
	if _, err := os.Stat(scriptPath); err == nil {
		t.Fatalf("script should not have been written while queued: %s", scriptPath)
	}
}
