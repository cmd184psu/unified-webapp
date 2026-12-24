package engine

import (
	"context"
	"encoding/json"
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
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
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

	// The cleaner removes the effort's artifacts and rows, one file at a time,
	// and writes each removal to the effort's clean log.
	if _, err := os.Stat(h.eng.StageDir(sg.ID)); !os.IsNotExist(err) {
		t.Fatalf("stage folder remains: %v", err)
	}
	for _, p := range []string{
		filepath.Join(data, "baselines", strconv.FormatInt(effort, 10)),
		filepath.Join(data, "queues", strconv.FormatInt(effort, 10)),
		filepath.Join(data, "results", strconv.FormatInt(effort, 10)),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s remains: %v", p, err)
		}
	}
	if _, err := st.GetEffort(ctx, effort); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("effort row remains: %v", err)
	}
	logPath := filepath.Join(data, "clean-log", "effort-"+strconv.FormatInt(effort, 10)+".log")
	logged, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(logged), "removed ") {
		t.Fatalf("clean log missing or empty: %v %q", err, logged)
	}
	// A second call changes nothing and does not fail.
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("second cleanEffort: %v", err)
	}
}

func TestCleanEffortIdempotentSecondCall(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatal(err)
	}
	// The second call is idempotent: the rows are gone and nothing fails.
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
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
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

// A release-review checkout of a candidate that never reached the release branch
// (a superseded one) is scratch: the cleaner removes it anyway.
func TestCleanEffortRemovesReviewCheckoutOfASupersededCandidate(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on"}); err != nil {
		t.Fatal(err)
	}
	proj, err := st.GetProject(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	// A commit on main that the release branch does not contain.
	gitT(t, proj.RepoPath, "switch", "-q", "main")
	writeFile(t, filepath.Join(proj.RepoPath, "superseded.txt"), "never released\n")
	gitT(t, proj.RepoPath, "add", ".")
	gitT(t, proj.RepoPath, "commit", "-qm", "superseded candidate")
	superseded := gitT(t, proj.RepoPath, "rev-parse", "HEAD")
	gitT(t, proj.RepoPath, "switch", "-q", "release")
	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: effort, Role: "reviewer", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishStage(ctx, sg.ID, model.OutcomePassed, "", nil); err != nil {
		t.Fatal(err)
	}
	wt, err := h.eng.deps.Git.AddReviewWorktree(ctx, proj.RepoPath, proj.Slug, releaseWorktreeName(sg.ID), superseded)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("review checkout of a superseded candidate remains: %v", err)
	}
}

// The summary is stored once, in the effort_clean_summaries table, and no
// loose file is written.
func TestCleanSummaryIsStoredOnce(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	data := h.eng.deps.DataDir
	if data == "" {
		data = t.TempDir()
		h.eng.deps.DataDir = data
	}
	want := CleanSummary{BytesFreed: 42, Leftovers: []CleanPlanLeftover{{Path: "/x", Reason: "kept"}}, Removed: []string{"/y"}, Mode: "live"}
	if err := h.eng.StoreCleanSummary(ctx, 9, want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.eng.CleanSummaryPath(9)); !os.IsNotExist(err) {
		t.Fatalf("loose summary file exists: %v", err)
	}
	body, err := h.st.GetEffortCleanSummary(ctx, 9)
	if err != nil || len(body) == 0 {
		t.Fatalf("stored summary body = %q, err = %v", body, err)
	}
	var n int
	if err := h.st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM effort_clean_summaries WHERE effort = 9`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("summary rows = %d, err = %v", n, err)
	}
	got, err := h.eng.CleanSummary(ctx, 9)
	if err != nil || got.BytesFreed != 42 || got.EffortID != 9 || len(got.Leftovers) != 1 || got.Mode != "live" {
		t.Fatalf("read back %+v, %v", got, err)
	}
}

// An old-style summary file is still read, copied into the table, and left in
// place; after that the row answers even once the file is gone.
func TestCleanSummaryReadsAndMigratesOldFile(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	data := h.eng.deps.DataDir
	if data == "" {
		data = t.TempDir()
		h.eng.deps.DataDir = data
	}
	want := CleanSummary{EffortID: 11, BytesFreed: 77, Leftovers: []CleanPlanLeftover{{Path: "/old", Reason: "kept"}}, Mode: "live"}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	p := h.eng.CleanSummaryPath(11)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := h.eng.CleanSummary(ctx, 11)
	if err != nil || got.EffortID != 11 || got.BytesFreed != 77 || len(got.Leftovers) != 1 || got.Mode != "live" {
		t.Fatalf("read old file %+v, %v", got, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("old summary file should be left alone: %v", err)
	}
	if _, err := h.st.GetEffortCleanSummary(ctx, 11); err != nil {
		t.Fatalf("old summary not migrated into table: %v", err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	got2, err := h.eng.CleanSummary(ctx, 11)
	if err != nil || got2.BytesFreed != 77 || got2.EffortID != 11 {
		t.Fatalf("read migrated row %+v, %v", got2, err)
	}
	if _, err := h.eng.CleanSummary(ctx, 12); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing summary err = %v, want os.ErrNotExist", err)
	}
}

func projName(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	proj, err := h.st.GetProject(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	return proj.Slug
}

func TestCleanSummaryNamesTaskModelsAndVerdicts(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	if err := st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "on", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}

	tasks, err := st.ListTasks(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected one task, got %d", len(tasks))
	}
	task := tasks[0]

	attempts, err := st.ListAttempts(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 {
		t.Fatalf("expected one attempt from fixture, got %d", len(attempts))
	}
	att1 := attempts[0]

	// Seed worker/reviewer stages on the fixture's existing attempt.
	wStage, err := st.CreateStage(ctx, store.StageSpec{Attempt: att1.ID, Role: "worker", Backend: "worker-backend-a", Model: "worker-model-a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, wStage.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishStage(ctx, wStage.ID, model.OutcomePassed, `{}`, nil); err != nil {
		t.Fatal(err)
	}
	rStage, err := st.CreateStage(ctx, store.StageSpec{Attempt: att1.ID, Role: "reviewer", Backend: "reviewer-backend-a", Model: "reviewer-model-a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, rStage.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishStage(ctx, rStage.ID, model.OutcomePassed, `{"verdict":"PASS","issues":[]}`, nil); err != nil {
		t.Fatal(err)
	}

	// Second repair attempt with its own worker/reviewer stages.
	att2, err := st.StartAttempt(ctx, task.ID, model.AttemptRepair, "", "worker-backend-b")
	if err != nil {
		t.Fatal(err)
	}
	wStage2, err := st.CreateStage(ctx, store.StageSpec{Attempt: att2.ID, Role: "worker", Backend: "worker-backend-b", Model: "worker-model-b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, wStage2.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishStage(ctx, wStage2.ID, model.OutcomePassed, `{}`, nil); err != nil {
		t.Fatal(err)
	}
	rStage2, err := st.CreateStage(ctx, store.StageSpec{Attempt: att2.ID, Role: "reviewer", Backend: "reviewer-backend-b", Model: "reviewer-model-b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, rStage2.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishStage(ctx, rStage2.ID, model.OutcomePassed, `{"verdict":"CHANGES-REQUESTED","issues":[{"description":"broken","severity":"major","file":"x.go","line":1}]}`, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAttempt(ctx, att2.ID, model.OutcomePassed, "", "reviewer-model-b"); err != nil {
		t.Fatal(err)
	}

	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("cleanEffort: %v", err)
	}

	sum, err := h.eng.CleanSummary(ctx, effort)
	if err != nil {
		t.Fatalf("CleanSummary: %v", err)
	}
	if len(sum.Audit) != 1 {
		t.Fatalf("expected one task audit, got %d", len(sum.Audit))
	}
	audit := sum.Audit[0]
	if audit.TaskKey != "T1" {
		t.Fatalf("task_key = %q, want T1", audit.TaskKey)
	}
	if audit.Prompt != "p" {
		t.Fatalf("prompt = %q, want p", audit.Prompt)
	}
	if len(audit.Attempts) != 2 {
		t.Fatalf("expected two attempts, got %d", len(audit.Attempts))
	}
	if audit.Attempts[0].N != 1 || audit.Attempts[0].WorkerModel != "worker-model-a" || audit.Attempts[0].ReviewerModel != "reviewer-model-a" || audit.Attempts[0].Verdict != "PASS" {
		t.Fatalf("attempt 1 = %+v", audit.Attempts[0])
	}
	if audit.Attempts[1].N != 2 || audit.Attempts[1].WorkerModel != "worker-model-b" || audit.Attempts[1].ReviewerModel != "reviewer-model-b" || audit.Attempts[1].Verdict != "CHANGES-REQUESTED" || len(audit.Attempts[1].Issues) != 1 {
		t.Fatalf("attempt 2 = %+v", audit.Attempts[1])
	}
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("summary = %s", b)
}
