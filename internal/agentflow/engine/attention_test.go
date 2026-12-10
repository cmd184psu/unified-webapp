package engine

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestAttentionReleaseBlockedCarriesReason(t *testing.T) {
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
	if err := h.eng.noteEffort(ctx, "t", eventReleasePrepared, ef.ID, ReleaseView{Branch: "release", State: "prepared"}); err != nil {
		t.Fatal(err)
	}
	reason := "blocked for a reason"
	if err := h.eng.noteEffort(ctx, "t", eventReleaseBlocked, ef.ID, ReleaseView{Branch: "release", Reason: reason}); err != nil {
		t.Fatal(err)
	}

	rs, err := h.eng.ReleaseStatus(ctx, ef.ID)
	if err != nil || rs == nil {
		t.Fatalf("release status: %+v, %v", rs, err)
	}
	if rs.State != "blocked" || rs.Reason != reason {
		t.Fatalf("release status state=%q reason=%q, want blocked/%q", rs.State, rs.Reason, reason)
	}

	set, _ := h.st.EffectiveSettings(ctx, "proj")
	lim := h.eng.limitsFor(set)
	items, err := h.eng.effortAttention(ctx, "proj", ef, lim)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Effort == ef.ID && it.Kind == "release_blocked" {
			found = true
			if it.Message != reason {
				t.Fatalf("attention item message=%q, want %q", it.Message, reason)
			}
		}
	}
	if !found {
		t.Fatalf("release_blocked attention item missing: %+v", items)
	}
}

func TestAttentionStageStallLockHeld(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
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
	sg, err := h.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "critic", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}

	h.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }

	locked := make(chan struct{})
	release := make(chan struct{})
	go func() {
		h.eng.mu.Lock()
		close(locked)
		<-release
		h.eng.mu.Unlock()
	}()
	<-locked
	defer close(release)

	set, _ := h.st.EffectiveSettings(ctx, "proj")
	lim := h.eng.limitsFor(set)
	items, err := h.eng.effortAttention(ctx, "proj", ef, lim)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "stalled" && it.Stage == sg.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("stage stalled attention item missing while lock held: %+v", items)
	}
}

func TestAttentionSharedVerifyFingerprint(t *testing.T) {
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
	status := model.EffortRunning
	if updated, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: &status}); err != nil {
		t.Fatal(err)
	} else {
		ef = updated
	}
	q, err := st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "one", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt"}},
		{Key: "T2", Phase: "P", Title: "two", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"b.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.ListTasks(ctx, ef.ID)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	fp := "v:shared123"
	report := verify.VerifyReport{Checks: []verify.Check{{Name: "go test", Pass: false, Details: []string{"expected 3, got 4"}}}, Pass: false}
	raw, _ := json.Marshal(report)
	for _, tk := range tasks {
		att, err := st.StartAttempt(ctx, tk.ID, model.AttemptNormal, "", "m1")
		if err != nil {
			t.Fatal(err)
		}
		sg, err := st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "verify", Backend: "b", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.FinishStage(ctx, sg.ID, "repair", "verify failed", raw); err != nil {
			t.Fatal(err)
		}
		if err := st.FinishAttempt(ctx, att.ID, model.OutcomeFailed, fp, ""); err != nil {
			t.Fatal(err)
		}
	}

	set, _ := st.EffectiveSettings(ctx, "proj")
	lim := h.eng.limitsFor(set)
	items, err := h.eng.effortAttention(ctx, "proj", ef, lim)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "stalled" && strings.Contains(it.Message, fp) {
			found = true
			if !strings.Contains(it.Message, "T1") || !strings.Contains(it.Message, "T2") {
				t.Fatalf("message missing task keys: %q", it.Message)
			}
			if !strings.Contains(it.Message, "go test") {
				t.Fatalf("message missing failing check: %q", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("shared verify fingerprint attention item missing: %+v", items)
	}
	// Ensure only one item for the shared fingerprint.
	count := 0
	for _, it := range items {
		if it.Kind == "stalled" && strings.Contains(it.Message, fp) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("shared fingerprint items = %d, want 1", count)
	}
}

func TestAttentionSizeOutlier(t *testing.T) {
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
	status := model.EffortRunning
	if updated, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: &status}); err != nil {
		t.Fatal(err)
	} else {
		ef = updated
	}
	q, err := st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "small one", Prompt: strings.Repeat("x\n", 10), Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt"}},
		{Key: "T2", Phase: "P", Title: "small two", Prompt: strings.Repeat("y\n", 10), Acceptance: []string{"ok"}, FilesTouched: []string{"b.txt"}},
		{Key: "T3", Phase: "P", Title: "huge", Prompt: strings.Repeat("z\n", 200), Acceptance: []string{"ok"}, FilesTouched: []string{"c.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}

	set, _ := st.EffectiveSettings(ctx, "proj")
	lim := h.eng.limitsFor(set)
	items, err := h.eng.effortAttention(ctx, "proj", ef, lim)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "size_outlier" {
			if it.Task != "T3" {
				t.Fatalf("unexpected size_outlier task %s: %+v", it.Task, it)
			}
			found = true
			if !strings.Contains(it.Message, "200") {
				t.Fatalf("message missing added-line count: %q", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("size_outlier attention item missing: %+v", items)
	}
}
