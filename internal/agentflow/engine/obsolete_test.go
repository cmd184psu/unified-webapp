package engine

import (
	"context"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func obsoletePtrStatus(s string) *string { return &s }

func obsoleteRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "branch", "release", "main")
	gitT(t, repo, "switch", "-q", "release")
	writeFile(t, filepath.Join(repo, "merged.txt"), "merged\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "release commit")
	releaseCommit := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-q", "main")
	return repo, releaseCommit
}

func obsoleteMergedFixture(t *testing.T) (*harness, int64, string) {
	t.Helper()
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
		if err := st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", "m2"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: obsoletePtrStatus(model.EffortComplete)}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, "t", eventReleaseMerged, ef.ID, ReleaseView{Branch: "release", Candidate: &gitsvc.ReleaseCandidate{Commit: releaseCommit}}); err != nil {
		t.Fatal(err)
	}
	return h, ef.ID, releaseCommit
}

func TestEffortObsoleteMerged(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	obsolete, reason, err := h.eng.effortObsolete(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	if !obsolete || reason != "" {
		t.Fatalf("merged effort: obsolete=%v reason=%q", obsolete, reason)
	}
}

func TestEffortObsoleteUnmerged(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	proj, err := h.st.GetProject(ctx, "proj")
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, proj.RepoPath, "switch", "-q", "main")
	writeFile(t, filepath.Join(proj.RepoPath, "unmerged.txt"), "unmerged\n")
	gitT(t, proj.RepoPath, "add", ".")
	gitT(t, proj.RepoPath, "commit", "-qm", "unmerged commit")
	unmergedCommit := gitT(t, proj.RepoPath, "rev-parse", "HEAD")
	gitT(t, proj.RepoPath, "switch", "-q", "release")

	if err := h.eng.noteEffort(ctx, "t", eventReleaseMerged, effort, ReleaseView{Branch: "release", Candidate: &gitsvc.ReleaseCandidate{Commit: unmergedCommit}}); err != nil {
		t.Fatal(err)
	}
	obsolete, reason, err := h.eng.effortObsolete(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	if obsolete || reason == "" {
		t.Fatalf("unmerged effort: obsolete=%v reason=%q", obsolete, reason)
	}
}

func TestEffortObsoleteFailedTask(t *testing.T) {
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
	obsolete, reason, err := h.eng.effortObsolete(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if obsolete || reason == "" {
		t.Fatalf("failed task: obsolete=%v reason=%q", obsolete, reason)
	}
}

func TestEffortObsoleteBlocked(t *testing.T) {
	ctx := context.Background()
	h, effort, releaseCommit := obsoleteMergedFixture(t)
	if err := h.eng.noteEffort(ctx, "t", eventReleaseBlocked, effort, ReleaseView{Branch: "release", Reason: "blocked"}); err != nil {
		t.Fatal(err)
	}
	_ = releaseCommit
	obsolete, reason, err := h.eng.effortObsolete(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	if obsolete || reason == "" {
		t.Fatalf("blocked effort: obsolete=%v reason=%q", obsolete, reason)
	}
}

func TestEffortObsoleteAbandoned(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	st := h.st
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	if err := st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: obsoletePtrStatus(model.EffortAbandoned)}); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, "t", "effort.abandon", ef.ID, map[string]any{"project": "proj"}); err != nil {
		t.Fatal(err)
	}
	obsolete, reason, err := h.eng.effortObsolete(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !obsolete || reason != "" {
		t.Fatalf("abandoned effort: obsolete=%v reason=%q", obsolete, reason)
	}
}

