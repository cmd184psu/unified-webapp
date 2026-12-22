package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/worker"
)

func TestAcceptWithoutReviewMergesTheAttempt(t *testing.T) {
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "README"), []byte("readme\n"), 0o644)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")

	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)
	// The reviewer candidate is resting from the start: the MB6 worker gate only
	// needs a reviewer that could serve (ignoring capacity), so the worker,
	// verify and critique still run, while the review-time pick finds nobody.
	h.addBackend("gpu", 2, false, false, "m1")
	h.addBackend("cpu", 1, false, false, "n1")
	h.addBackend("rev", 1, false, false, "m2")
	h.candidates("global", "", "worker", "gpu/m1")
	h.candidates("global", "", "reviewer", "rev/m2")
	h.candidates("global", "", "critique", "cpu/n1")

	ctx := context.Background()
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := h.st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	taskID := tasks[0].ID

	h.fake.Script("worker", runner.Step{Reply: `{"summary":"done","files_changed":["T1.txt"],"learnings":[]}`, Edit: func(r runner.Request) error {
		f, _ := os.Create(filepath.Join(r.Workdir, "T1.txt"))
		for i := 0; i < 50; i++ {
			f.WriteString("line\n")
		}
		f.Close()
		return nil
	}})
	h.fake.Script("critique", runner.Step{Reply: `{"verdict":"pass","summary":"ok","issues":[]}`})

	if err := h.st.RestModelUntil(ctx, "rev", "m2", "test", time.Now().Add(time.Hour), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.Runs().Start(ctx, "t", slug); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "reviewer wait", func() bool {
		tk, err := h.st.GetTask(ctx, taskID)
		return err == nil && strings.Contains(tk.WaitingReason, "no eligible backend for role reviewer")
	})
	t.Logf("DEBUG reviewer wait at %v", time.Now())

	// ensure no reviewer stage has run
	atts, _ := h.st.ListAttempts(ctx, taskID)
	if len(atts) == 0 {
		t.Fatal("no attempt")
	}
	stages, _ := h.st.ListAttemptStages(ctx, atts[len(atts)-1].ID)
	for _, st := range stages {
		if st.Role == "reviewer" {
			t.Fatalf("reviewer stage present before waiver")
		}
	}

	if err := h.eng.AcceptWithoutReview(ctx, "owner", taskID, "waive review"); err != nil {
		t.Fatal(err)
	}
	t.Logf("DEBUG accepted at %v", time.Now())
	waitFor(t, "effort complete", func() bool {
		h.eng.Advance(ctx)
		ef2, err := h.st.GetEffort(ctx, ef.ID)
		return err == nil && ef2.Status == model.EffortComplete
	})

	tk, _ := h.st.GetTask(ctx, taskID)
	if tk.WaitingReason != "" {
		t.Fatalf("waiting reason not cleared: %q", tk.WaitingReason)
	}
	atts, _ = h.st.ListAttempts(ctx, taskID)
	lastAtt := atts[len(atts)-1]
	if lastAtt.Outcome == "" {
		t.Fatalf("attempt not finished")
	}
	stages, _ = h.st.ListAttemptStages(ctx, lastAtt.ID)
	for _, st := range stages {
		if st.Role == "reviewer" {
			t.Fatalf("reviewer stage present after waiver")
		}
	}
}
