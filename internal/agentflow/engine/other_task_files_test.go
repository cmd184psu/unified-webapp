package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A file the task owns and another unpassed task also lists must not make the
// review-scope lookup loop forever: it holds the engine lock and stalls every job.
func TestOtherTaskFilesTerminatesWhenAFileIsShared(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "one", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"shared.ts", "a.ts"}},
		{Key: "T2", Phase: "P", Title: "two", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"shared.ts", "b.ts"}},
	})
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
	done := make(chan []string, 1)
	go func() { done <- h.eng.otherTaskFiles(ctx, model.Attempt{}, tasks[0]) }()
	select {
	case got := <-done:
		for _, f := range got {
			if f == "shared.ts" {
				t.Fatalf("a file the task owns was reported as another task's: %v", got)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("otherTaskFiles did not return: shared file loop")
	}
}
