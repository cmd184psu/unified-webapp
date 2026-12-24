package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestTasksViewNeedsRepairReason(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{
		{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}},
		{Key: "T2", Title: "second", Phase: "P1", Prompt: "do second", Acceptance: []string{"b"}},
	}
	if _, err := e.st.SaveQueue(t.Context(), "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(t.Context(), ef.ID)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
	if err := e.st.SetNeedsRepair(t.Context(), tasks[0].ID, "worktree dirty"); err != nil {
		t.Fatal(err)
	}

	out := e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks", nil, http.StatusOK)
	var views []TaskView
	if err := json.Unmarshal(out, &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("views = %d", len(views))
	}
	var withReason, without *TaskView
	for i := range views {
		if views[i].Key == "T1" {
			withReason = &views[i]
		}
		if views[i].Key == "T2" {
			without = &views[i]
		}
	}
	if withReason == nil || without == nil {
		t.Fatalf("views = %+v", views)
	}
	if withReason.NeedsRepairReason != "worktree dirty" {
		t.Fatalf("reason with = %q", withReason.NeedsRepairReason)
	}
	if !withReason.NeedsRepair {
		t.Fatalf("needs repair flag not set: %+v", withReason)
	}
	if without.NeedsRepairReason != "" {
		t.Fatalf("reason without = %q", without.NeedsRepairReason)
	}
	if without.NeedsRepair {
		t.Fatalf("needs repair flag set without reason: %+v", without)
	}
}

func TestTasksRetryCleanRecreatesAtCurrentIntegrationHead(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	rp := realRepo(t)
	e.ok("POST", "/api/projects", map[string]any{"slug": "p1", "repo_path": rp}, http.StatusCreated)
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{
		{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}},
	}
	if _, err := e.st.SaveQueue(t.Context(), "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(t.Context(), ef.ID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
	if err := e.st.SetNeedsRepair(t.Context(), tasks[0].ID, "worktree dirty"); err != nil {
		t.Fatal(err)
	}
	code, body := e.call(nil, "POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks/T1/retry", map[string]any{"clean": true})
	if code != http.StatusOK {
		t.Fatalf("retry clean = %d: %s", code, body)
	}
	var detail TaskDetail
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Task.NeedsRepairReason != "" {
		t.Fatalf("needs_repair_reason survived = %q", detail.Task.NeedsRepairReason)
	}
	if detail.NeedsRepair {
		t.Fatalf("needs_repair still set: %+v", detail.Task)
	}
	st, err := e.eng.TaskStatuses(t.Context(), "p1", ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st["T1"] != model.StatusReady {
		t.Fatalf("status after retry clean = %s, want ready", st["T1"])
	}

	g := e.api.deps.Git
	intWT, err := g.IntegrationPath("p1", fmt.Sprintf("effort-%d", ef.ID))
	if err != nil {
		t.Fatal(err)
	}
	intHead, err := g.Head(t.Context(), intWT)
	if err != nil {
		t.Fatal(err)
	}
	taskWT := filepath.Join(g.WorktreeRoot(), "p1", fmt.Sprintf("effort-%d", ef.ID), "T1")
	taskHead, err := g.Head(t.Context(), taskWT)
	if err != nil {
		t.Fatal(err)
	}
	if taskHead.Commit != intHead.Commit {
		t.Fatalf("task branch head = %q, want %q", taskHead.Commit, intHead.Commit)
	}
	branch := gitsvc.TaskBranch(fmt.Sprintf("effort-%d", ef.ID), "T1")
	proj, err := e.st.GetProject(t.Context(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.BranchTip(t.Context(), proj.RepoPath, branch); err != nil {
		t.Fatalf("task branch %s not recreated: %v", branch, err)
	}
}

func TestTasksRetryCleanRefusesDirtyWorktree(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	rp := realRepo(t)
	e.ok("POST", "/api/projects", map[string]any{"slug": "p1", "repo_path": rp}, http.StatusCreated)
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{
		{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}},
	}
	if _, err := e.st.SaveQueue(t.Context(), "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(t.Context(), ef.ID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
	if err := e.st.SetNeedsRepair(t.Context(), tasks[0].ID, "worktree dirty"); err != nil {
		t.Fatal(err)
	}
	code, body := e.call(nil, "POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks/T1/retry", map[string]any{"clean": true})
	if code != http.StatusOK {
		t.Fatalf("first retry clean = %d: %s", code, body)
	}
	if err := e.st.SetNeedsRepair(t.Context(), tasks[0].ID, "worktree dirty"); err != nil {
		t.Fatal(err)
	}
	g := e.api.deps.Git
	taskWT := filepath.Join(g.WorktreeRoot(), "p1", fmt.Sprintf("effort-%d", ef.ID), "T1")
	if err := os.WriteFile(filepath.Join(taskWT, "uncommitted.txt"), []byte("owner work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body = e.call(nil, "POST", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks/T1/retry", map[string]any{"clean": true})
	if code != http.StatusConflict {
		t.Fatalf("retry clean refusal = %d: %s", code, body)
	}
	var eb errorBody
	if err := json.Unmarshal(body, &eb); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(eb.Error, "needs repair") {
		t.Fatalf("refusal error = %q, want needs repair", eb.Error)
	}
	// The refusal leaves the task parked in needs repair; verify via the detail view.
	detail := decode[TaskDetail](t, e.ok("GET", "/api/projects/p1/efforts/"+itoa(ef.ID)+"/tasks/T1", nil, http.StatusOK))
	if !detail.NeedsRepair {
		t.Fatalf("needs_repair not set after refusal: %+v", detail.Task)
	}
	if detail.Task.NeedsRepairReason == "" {
		t.Fatalf("needs_repair_reason empty after refusal: %+v", detail.Task)
	}
	st, err := e.eng.TaskStatuses(t.Context(), "p1", ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st["T1"] != model.StatusNeedsAttention {
		t.Fatalf("stored status after refusal = %s, want needs_attention", st["T1"])
	}
	if b, err := os.ReadFile(filepath.Join(taskWT, "uncommitted.txt")); err != nil || string(b) != "owner work\n" {
		t.Fatalf("uncommitted work = %q (%v), want it kept", b, err)
	}
}

func realRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=u", "-c", "user.email=u@example.com", "-C", dir}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "initial")
	return dir
}

func (e *env) mustRepo(t *testing.T) string {
	t.Helper()
	proj, err := e.st.GetProject(t.Context(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	return proj.RepoPath
}

// TestTasksOverrideAction covers the override route's action field (FR5/AC5):
// a halted task with undelivered work and a dependent is refused until
// deliver/skip/cancel is chosen; skip records the work-not-delivered marker
// on the dependent's prompt and in the task's progress log.
func TestTasksOverrideAction(t *testing.T) {
	e := newEnv(t, envOpt{})
	ctx := t.Context()
	if err := e.st.UpdateSettings(ctx, "test", map[string]string{"max_attempts": "2"}); err != nil {
		t.Fatal(err)
	}
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	defs := []model.TaskDef{
		{Key: "T1", Title: "first", Phase: "P1", Prompt: "do first", Acceptance: []string{"a"}},
		{Key: "T2", Title: "second", Phase: "P1", Prompt: "do second", Acceptance: []string{"b"}, DependsOn: []string{"T1"}},
	}
	if _, err := e.st.SaveQueue(ctx, "test", ef.ID, defs); err != nil {
		t.Fatal(err)
	}
	tasks, err := e.st.ListTasks(ctx, ef.ID)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
	var t1, t2 model.Task
	for _, tk := range tasks {
		if tk.Key == "T1" {
			t1 = tk
		}
		if tk.Key == "T2" {
			t2 = tk
		}
	}
	running := model.EffortRunning
	if _, err := e.st.UpdateEffort(ctx, "test", ef.ID, store.EffortPatch{Status: &running}); err != nil {
		t.Fatal(err)
	}
	// Make T1 exhausted (halted) with undelivered work.
	for i := 0; i < 2; i++ {
		if _, err := e.st.DB().ExecContext(ctx, `INSERT INTO attempts (task, n, kind, worktree, outcome, fingerprint, started) VALUES (?, ?, 'normal', '', 'failed', 'fp', ?)`, t1.ID, i+1, time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	// Confirm halted.
	sts, err := e.eng.TaskStatuses(ctx, "p1", ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sts["T1"].Halted() {
		t.Fatalf("T1 status = %s, want halted", sts["T1"])
	}

	base := "/api/projects/p1/efforts/" + itoa(ef.ID)
	// Refused without an action.
	code, body := e.call(nil, "POST", base+"/tasks/T1/override", map[string]any{"reason": "manual"})
	if code != http.StatusConflict {
		t.Fatalf("override without action = %d: %s", code, body)
	}
	// Refused with an unknown action.
	code, body = e.call(nil, "POST", base+"/tasks/T1/override", map[string]any{"reason": "manual", "action": "bogus"})
	if code != http.StatusConflict {
		t.Fatalf("override bogus action = %d: %s", code, body)
	}
	// skip succeeds.
	code, body = e.call(nil, "POST", base+"/tasks/T1/override", map[string]any{"reason": "manual", "action": "skip"})
	if code != http.StatusOK {
		t.Fatalf("override skip = %d: %s", code, body)
	}
	// dependent prompt shows the marker.
	dep, err := e.st.GetTask(ctx, t2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dep.Prompt, "work not delivered") {
		t.Fatalf("dependent prompt lacks marker: %q", dep.Prompt)
	}
	// progress shows the marker.
	entries, err := e.st.ListProgress(ctx, t1.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if strings.Contains(entry, "work not delivered") {
			found = true
		}
	}
	if !found {
		t.Fatalf("progress lacks marker: %v", entries)
	}
}
