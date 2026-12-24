package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// UNIFIED-203: a running stage whose model still writes output is not "stalled", however long
// the effort has gone without a database event. Silence is what stalls.
func TestAttentionRunningStageWithFreshOutputIsNotStalled(t *testing.T) {
	old := stallUnit
	stallUnit = time.Minute
	t.Cleanup(func() { stallUnit = old })

	h := newHarness(t)
	h.start()
	ctx := context.Background()
	repo := t.TempDir()
	if err := os.MkdirAll(repo+"/.git", 0755); err != nil {
		t.Fatal(err)
	}
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", "proj", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	sg, err := h.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "plan_reviewer", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.StartStage(ctx, sg.ID, "job"); err != nil {
		t.Fatal(err)
	}
	h.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	set, _ := h.st.EffectiveSettings(ctx, "proj")
	lim := h.eng.limitsFor(set)

	stalled := func() bool {
		items, err := h.eng.effortAttention(ctx, "proj", ef, lim)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Kind == "stalled" && it.Stage == sg.ID {
				return true
			}
		}
		return false
	}

	if !stalled() {
		t.Fatal("a running stage with no output and no activity for an hour must be stalled")
	}
	dir := h.eng.StageDir(sg.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(log, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh := time.Now().Add(time.Hour).Add(-10 * time.Second)
	if err := os.Chtimes(log, fresh, fresh); err != nil {
		t.Fatal(err)
	}
	if stalled() {
		t.Fatal("a running stage that wrote output seconds ago must not be stalled")
	}
	old2 := time.Now().Add(time.Hour).Add(-30 * time.Minute)
	if err := os.Chtimes(log, old2, old2); err != nil {
		t.Fatal(err)
	}
	if !stalled() {
		t.Fatal("a running stage silent for 30 minutes must be stalled again")
	}
}
