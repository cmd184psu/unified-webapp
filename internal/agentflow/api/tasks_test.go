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

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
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
