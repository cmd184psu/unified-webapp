package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const scratchReply = `{"summary":"did it","files_changed":[],"learnings":[]}`

func scratchBackend(t *testing.T, e *env, name string, models ...string) {
	t.Helper()
	b := store.Backend{Name: name, Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 4}
	for _, m := range models {
		b.Models = append(b.Models, store.BackendModel{Model: m})
	}
	moveMust(t, e.eng.AddBackend(context.Background(), "t", b))
}

func scratchCandidates(t *testing.T, e *env, scope, project, role string, pairs ...string) {
	t.Helper()
	var refs []store.CandidateRef
	for _, p := range pairs {
		b, m, ok := strings.Cut(p, "/")
		if !ok {
			t.Fatalf("candidate %q is not backend/model", p)
		}
		refs = append(refs, store.CandidateRef{Backend: b, Model: m})
	}
	moveMust(t, e.st.SetRoleCandidates(context.Background(), "t", scope, project, role, refs))
}

func scratchProject(t *testing.T, e *env, slug, repo string) {
	t.Helper()
	moveMust(t, e.st.CreateProject(context.Background(), "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any", BaseBranch: "dev", ReleaseBranch: "dev"}))
}

func writeScratchFiles(dir string, files map[string]string) error {
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func scratchStep(files map[string]string) runner.Step {
	return runner.Step{Reply: scratchReply, Edit: func(req runner.Request) error {
		return writeScratchFiles(req.Workdir, files)
	}}
}

func blockedScratchStep(entered chan<- struct{}, files map[string]string) runner.Step {
	return runner.Step{Block: true, EditBeforeBlock: func(req runner.Request) error {
		if err := writeScratchFiles(req.Workdir, files); err != nil {
			return err
		}
		entered <- struct{}{}
		return nil
	}}
}

func waitScratchEntered(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the fake worker to start")
	}
}

func postScratchJob(t *testing.T, e *env, body map[string]any) engine.JobStatus {
	t.Helper()
	return decode[engine.JobStatus](t, e.ok("POST", "/api/jobs", body, http.StatusAccepted))
}

func getScratchJob(t *testing.T, e *env, id string, wait int) engine.JobStatus {
	t.Helper()
	return decode[engine.JobStatus](t, e.ok("GET", fmt.Sprintf("/api/jobs/%s?wait=%d", id, wait), nil, http.StatusOK))
}

func cancelScratchJob(t *testing.T, e *env, id string) {
	t.Helper()
	e.ok("POST", "/api/jobs/"+id+"/cancel", nil, http.StatusAccepted)
}

func scratchPath(e *env, id string) string {
	return filepath.Join(e.dataDir, "jobs", id, "scratch")
}

func scratchGone(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("scratch folder %s is still there: %v", dir, err)
	}
}

func TestJobWithoutProjectIsAcceptedAndReportsDone(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
	e.fake.Script("worker", scratchStep(map[string]string{"DONE.txt": "made a resume\n"}))

	st := postScratchJob(t, e, map[string]any{"prompt": "write a resume"})
	if st.State != "running" || st.Project != "" {
		t.Fatalf("start = %+v, want running with an empty project", st)
	}
	done := getScratchJob(t, e, st.ID, 10)
	if done.State != "done" || done.Project != "" {
		t.Fatalf("job = %+v, want done with an empty project", done)
	}
	if done.Report == nil || done.Report.Done != "made a resume\n" {
		t.Fatalf("report = %+v, want the DONE.txt contents", done.Report)
	}
	if n := len(e.fake.CallsFor("worker")); n != 1 {
		t.Fatalf("worker calls = %d, want 1", n)
	}
	scratchGone(t, scratchPath(e, st.ID))
}

func TestJobWithoutProjectRunsInANewEmptyScratchFolder(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
	repoDir := smallRepo(t)
	scratchProject(t, e, "proj", repoDir)
	entered := make(chan struct{}, 1)
	e.fake.Script("worker", blockedScratchStep(entered, nil))

	st := postScratchJob(t, e, map[string]any{"prompt": "write a resume"})
	waitScratchEntered(t, entered)
	want := scratchPath(e, st.ID)
	if st.Worktree != want {
		t.Fatalf("worktree = %q, want %q", st.Worktree, want)
	}
	info, err := os.Stat(want)
	if err != nil || !info.IsDir() {
		t.Fatalf("scratch folder %s is not a directory: %v", want, err)
	}
	entries, err := os.ReadDir(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("scratch folder is not empty: %v", entries)
	}
	if rel, err := filepath.Rel(repoDir, want); err == nil && !strings.HasPrefix(rel, "..") {
		t.Fatalf("scratch folder %s lies inside the project repository %s", want, repoDir)
	}
	cancelScratchJob(t, e, st.ID)
	if done := getScratchJob(t, e, st.ID, 10); done.State != "failed" {
		t.Fatalf("cancelled job = %+v, want failed", done)
	}
}

func TestScratchJobRemovesItsFolderOnDoneFailedAndCancelled(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")

	e.fake.Script("worker", scratchStep(map[string]string{"DONE.txt": "done report\n"}))
	st := postScratchJob(t, e, map[string]any{"prompt": "done"})
	done := getScratchJob(t, e, st.ID, 10)
	if done.State != "done" || done.Worktree != "" || done.Report == nil || done.Report.Done != "done report\n" {
		t.Fatalf("done job = %+v, report = %+v", done, done.Report)
	}
	scratchGone(t, scratchPath(e, st.ID))

	failedStep := scratchStep(map[string]string{"DONE.txt": "failed report\n"})
	failedStep.ErrClass = runner.ErrCrash
	e.fake.Script("worker", failedStep)
	st = postScratchJob(t, e, map[string]any{"prompt": "fail"})
	failed := getScratchJob(t, e, st.ID, 10)
	if failed.State != "failed" || failed.Worktree != "" || failed.Report == nil || failed.Report.Done != "failed report\n" {
		t.Fatalf("failed job = %+v, report = %+v", failed, failed.Report)
	}
	scratchGone(t, scratchPath(e, st.ID))

	entered := make(chan struct{}, 1)
	e.fake.Script("worker", blockedScratchStep(entered, map[string]string{"DONE.txt": "cancelled report\n"}))
	st = postScratchJob(t, e, map[string]any{"prompt": "cancel"})
	waitScratchEntered(t, entered)
	cancelScratchJob(t, e, st.ID)
	cancelled := getScratchJob(t, e, st.ID, 10)
	if cancelled.State != "failed" || !strings.Contains(cancelled.Error, "cancelled") || cancelled.Worktree != "" || cancelled.Report == nil || cancelled.Report.Done != "cancelled report\n" {
		t.Fatalf("cancelled job = %+v, report = %+v", cancelled, cancelled.Report)
	}
	scratchGone(t, scratchPath(e, st.ID))
}

func TestJobWithoutProjectUsesGlobalRoleLists(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1", "m2")
	scratchProject(t, e, "proj", smallRepo(t))
	scratchCandidates(t, e, "project", "proj", "worker", "gpu/m2")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
	e.fake.Script("worker", scratchStep(map[string]string{"DONE.txt": "global\n"}))

	st := postScratchJob(t, e, map[string]any{"prompt": "x"})
	done := getScratchJob(t, e, st.ID, 10)
	if done.State != "done" || done.Project != "" || done.Backend != "gpu" || done.Model != "m1" {
		t.Fatalf("job = %+v, want done on gpu/m1 from the global worker list", done)
	}
}

func TestQueuedJobsWithoutProjectObeyJobNodeLimit(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
	moveMust(t, e.st.UpdateSettings(context.Background(), "t", map[string]string{"job_node_limit": "1"}))
	moveMust(t, e.eng.Resume(context.Background()))
	entered1, entered2 := make(chan struct{}, 1), make(chan struct{}, 1)
	e.fake.Script("worker", blockedScratchStep(entered1, nil), blockedScratchStep(entered2, nil))

	first := postScratchJob(t, e, map[string]any{"prompt": "first", "queue": true})
	second := postScratchJob(t, e, map[string]any{"prompt": "second", "queue": true})
	if first.State != "queued" || second.State != "queued" || first.Project != "" || second.Project != "" {
		t.Fatalf("queued starts = %+v / %+v", first, second)
	}
	waitScratchEntered(t, entered1)
	time.Sleep(150 * time.Millisecond)
	if got := getScratchJob(t, e, first.ID, 0); got.State != "running" || got.Project != "" {
		t.Fatalf("first job = %+v, want running", got)
	}
	if got := getScratchJob(t, e, second.ID, 0); got.State != "queued" {
		t.Fatalf("second job = %+v, want queued while the first runs", got)
	}
	cancelScratchJob(t, e, first.ID)
	if got := getScratchJob(t, e, first.ID, 10); got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("first job after cancel = %+v", got)
	}
	waitScratchEntered(t, entered2)
	if got := getScratchJob(t, e, second.ID, 0); got.State != "running" || got.Project != "" {
		t.Fatalf("second job = %+v, want running after the first ends", got)
	}
	cancelScratchJob(t, e, second.ID)
	if got := getScratchJob(t, e, second.ID, 10); got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("second job after cancel = %+v", got)
	}
}

func TestJobWithoutProjectHonoursSpecOptions(t *testing.T) {
	t.Run("backend and model", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		scratchBackend(t, e, "gpu", "m1")
		scratchBackend(t, e, "reserve", "other")
		scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
		e.fake.Script("worker", scratchStep(nil))
		st := postScratchJob(t, e, map[string]any{"prompt": "x", "backend": "reserve", "model": "other"})
		if done := getScratchJob(t, e, st.ID, 10); done.State != "done" || done.Backend != "reserve" || done.Model != "other" {
			t.Fatalf("job = %+v, want done on reserve/other", done)
		}
	})
	t.Run("family", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		scratchBackend(t, e, "gpu", "m1", "m2")
		scratchCandidates(t, e, "global", "", "worker", "gpu/m1", "gpu/m2")
		e.fake.Script("worker", scratchStep(nil))
		st := postScratchJob(t, e, map[string]any{"prompt": "x", "family": "m2"})
		if done := getScratchJob(t, e, st.ID, 10); done.State != "done" || done.Backend != "gpu" || done.Model != "m2" {
			t.Fatalf("job = %+v, want done on gpu/m2 by family", done)
		}
	})
	t.Run("reviewer role", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		scratchBackend(t, e, "gpu", "m1", "m2")
		scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
		scratchCandidates(t, e, "global", "", "reviewer", "gpu/m2")
		e.fake.Script("reviewer", scratchStep(nil))
		st := postScratchJob(t, e, map[string]any{"prompt": "x", "role": "reviewer"})
		done := getScratchJob(t, e, st.ID, 10)
		if done.State != "done" || done.Backend != "gpu" || done.Model != "m2" {
			t.Fatalf("job = %+v, want done on the global reviewer list", done)
		}
		if len(e.fake.CallsFor("reviewer")) != 1 || len(e.fake.CallsFor("worker")) != 0 {
			t.Fatalf("calls = worker %d, reviewer %d", len(e.fake.CallsFor("worker")), len(e.fake.CallsFor("reviewer")))
		}
	})
	t.Run("timeout_seconds", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		scratchBackend(t, e, "gpu", "m1")
		scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
		e.fake.Script("worker", runner.Step{Block: true})
		st := postScratchJob(t, e, map[string]any{"prompt": "x", "timeout_seconds": 1})
		done := getScratchJob(t, e, st.ID, 10)
		if done.State != "failed" || !strings.Contains(strings.ToLower(done.Error), "deadline") {
			t.Fatalf("job = %+v, want failed with a deadline error", done)
		}
		if done.Worktree != "" {
			t.Fatalf("timed out job still names a worktree: %q", done.Worktree)
		}
		scratchGone(t, scratchPath(e, st.ID))
	})
}

func TestJobWithoutProjectRejectsBaseAndVerify(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.field("POST", "/api/jobs", map[string]any{"prompt": "x", "base": "main"}, "base")
	e.field("POST", "/api/jobs", map[string]any{"kind": "verify"}, "project")
}

func TestJobWithoutProjectIsListedWaitedAndCancelled(t *testing.T) {
	e := newEnv(t, envOpt{})
	scratchBackend(t, e, "gpu", "m1")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")

	e.fake.Script("worker", scratchStep(map[string]string{"DONE.txt": "listed\n"}))
	doneJob := postScratchJob(t, e, map[string]any{"prompt": "done"})
	if done := getScratchJob(t, e, doneJob.ID, 10); done.State != "done" || done.Project != "" {
		t.Fatalf("job = %+v, want done with an empty project", done)
	}
	list := decode[[]engine.JobStatus](t, e.ok("GET", "/api/jobs", nil, http.StatusOK))
	found := false
	for _, job := range list {
		if job.ID == doneJob.ID {
			found = true
			if job.Project != "" {
				t.Fatalf("listed job = %+v, want an empty project", job)
			}
		}
	}
	if !found {
		t.Fatalf("job %s is not listed: %+v", doneJob.ID, list)
	}

	entered := make(chan struct{}, 1)
	e.fake.Script("worker", blockedScratchStep(entered, nil))
	runningJob := postScratchJob(t, e, map[string]any{"prompt": "running"})
	waitScratchEntered(t, entered)
	cancelScratchJob(t, e, runningJob.ID)
	cancelled := getScratchJob(t, e, runningJob.ID, 10)
	if cancelled.State != "failed" || !strings.Contains(cancelled.Error, "cancelled") || cancelled.Project != "" {
		t.Fatalf("cancelled job = %+v, want failed cancelled with an empty project", cancelled)
	}
}

func TestJobWithoutProjectIsInterruptedAfterRestart(t *testing.T) {
	e := newEnv(t, envOpt{})
	st := engine.JobStatus{ID: "jleft", Kind: "model", State: "running", Project: "", Started: 1}
	body, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	moveMust(t, e.st.SaveJob(context.Background(), store.JobRow{ID: st.ID, State: st.State, Started: st.Started, Body: body}))
	got := getScratchJob(t, e, st.ID, 1)
	if got.State != "failed" || !strings.Contains(got.Error, "interrupted") || got.Project != "" {
		t.Fatalf("job = %+v, want failed interrupted with an empty project", got)
	}
}

func TestProjectJobStillUsesItsRepositoryAndProjectList(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	repoDir := smallRepo(t)
	scratchBackend(t, e, "gpu", "m1", "m2")
	scratchProject(t, e, "proj", repoDir)
	scratchCandidates(t, e, "project", "proj", "worker", "gpu/m2")
	scratchCandidates(t, e, "global", "", "worker", "gpu/m1")
	started, release := make(chan struct{}, 1), make(chan struct{})
	e.fake.Script("worker", runner.Step{Reply: scratchReply, Edit: func(req runner.Request) error {
		started <- struct{}{}
		<-release
		return writeScratchFiles(req.Workdir, map[string]string{"DONE.txt": "project work\n"})
	}})

	st := postScratchJob(t, e, map[string]any{"project": "proj", "prompt": "x", "base": "dev"})
	if st.Project != "proj" || st.Worktree == "" {
		t.Fatalf("start = %+v, want a project job with a checkout", st)
	}
	waitScratchEntered(t, started)
	wantRoot, err := filepath.EvalSymlinks(filepath.Join(e.dataDir, "worktrees", "proj", "_reviews"))
	if err != nil {
		t.Fatal(err)
	}
	gotWorktree, err := filepath.EvalSymlinks(st.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotWorktree, wantRoot) {
		t.Fatalf("worktree = %q, want a checkout under %q", gotWorktree, wantRoot)
	}
	if _, err := os.Stat(filepath.Join(st.Worktree, ".git")); err != nil {
		t.Fatalf("worktree %s is not a git checkout: %v", st.Worktree, err)
	}
	close(release)
	done := getScratchJob(t, e, st.ID, 10)
	if done.State != "done" || done.Project != "proj" || done.Backend != "gpu" || done.Model != "m2" || done.Worktree != "" {
		t.Fatalf("job = %+v, want done on gpu/m2 from the project worker list", done)
	}
	if _, err := os.Stat(st.Worktree); !os.IsNotExist(err) {
		t.Fatalf("finished job's checkout %s is still there: %v", st.Worktree, err)
	}
}
