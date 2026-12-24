package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// sizeOutlierBase creates a repository with one commit and gives the engine a
// real git service over a fresh data dir, so size figures come from task diffs.
func sizeOutlierBase(t *testing.T, h *harness) string {
	t.Helper()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "readme\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	t.Cleanup(h.eng.Close)
	return repo
}

// taskDiffWorktree gives a task a detached worktree whose only change is the
// added file content, and records it as the task's attempt worktree with the
// commit it was forked from as its base.
func taskDiffWorktree(t *testing.T, h *harness, repo string, task model.Task, content string) {
	t.Helper()
	ctx := context.Background()
	wt := filepath.Join(h.eng.deps.Git.WorktreeRoot(), fmt.Sprintf("size-%d", task.ID))
	gitT(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
	writeFile(t, filepath.Join(wt, "added.txt"), content)
	if _, err := h.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt, "m1"); err != nil {
		t.Fatal(err)
	}
	base := gitT(t, repo, "rev-parse", "HEAD")
	path := h.eng.baseCommitFile(task.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, base+"\n")
}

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
	sg, err := h.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "plan_reviewer", Backend: "b", Model: "m1"})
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
	repo := sizeOutlierBase(t, h)
	st := h.st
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
	tasks, err := st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range tasks {
		switch tk.Key {
		case "T1":
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("x\n", 10))
		case "T2":
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("y\n", 10))
		case "T3":
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("z\n", 200))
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

func TestAttentionCachedFor3Seconds(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	if _, err := h.st.HoldService(ctx, "t", "reason", nil, false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.eng.deps.Clock = func() time.Time { return now }
	first, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 {
		t.Fatal("empty attention result")
	}
	if reflect.ValueOf(first).Pointer() != reflect.ValueOf(second).Pointer() {
		t.Fatal("attention is not cached for 3 seconds")
	}
	now = now.Add(4 * time.Second)
	third, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(third).Pointer() == reflect.ValueOf(first).Pointer() {
		t.Fatal("attention cache did not expire after 3 seconds")
	}
}

func TestBudgetAttentionItem(t *testing.T) {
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
	budget := int64(10)
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{BudgetTokens: &budget}); err != nil {
		t.Fatal(err)
	}
	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "verify", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordStageTokens(ctx, sg.ID, 9); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "budget_cap" && strings.Contains(it.Message, "token budget") &&
			strings.Contains(it.Message, "PATCH /api/projects/proj/efforts/") {
			found = true
		}
	}
	if !found {
		t.Fatalf("budget attention item missing: %+v", items)
	}
}

func TestAttentionBudgetSurvivesStaleGuidanceConflict(t *testing.T) {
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
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	budget := int64(10)
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{BudgetTokens: &budget}); err != nil {
		t.Fatal(err)
	}
	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "verify", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordStageTokens(ctx, sg.ID, 9); err != nil {
		t.Fatal(err)
	}
	if err := h.eng.noteEffort(ctx, "t", "guidance.conflict", ef.ID, map[string]string{"task": "T404", "note": "stale"}); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundBudget := false
	for _, it := range items {
		if it.Kind == "budget_cap" && it.Effort == ef.ID && strings.Contains(it.Message, "token budget") {
			foundBudget = true
		}
		if it.Kind == "conflicting_guidance" && it.Task == "T404" {
			t.Fatalf("stale conflicting_guidance item was added: %+v", it)
		}
	}
	if !foundBudget {
		t.Fatalf("budget attention item missing after stale guidance conflict: %+v", items)
	}

	if err := h.eng.noteEffort(ctx, "t", "guidance.conflict", ef.ID, map[string]string{"task": "T1", "note": "current conflict"}); err != nil {
		t.Fatal(err)
	}
	items, err = h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundCurrent := false
	for _, it := range items {
		if it.Kind == "conflicting_guidance" && it.Task == "T1" && it.Effort == ef.ID {
			foundCurrent = true
		}
	}
	if !foundCurrent {
		t.Fatalf("current task conflicting_guidance item missing: %+v", items)
	}
}

func TestSeatInUseAttentionNamesTheLogin(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	st := h.st
	if err := h.eng.AddBackend(ctx, "t", store.Backend{Name: "fb", APIType: seatAPI, Slots: 1, Account: "label@example.com", Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := st.RestSeat(ctx, "fb", "freebuff", "in use", 1, now, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "seat_in_use" {
			found = true
			if it.Backend != "fb" {
				t.Fatalf("backend = %q, want fb", it.Backend)
			}
			if !strings.Contains(it.Message, "fb") || !strings.Contains(it.Message, "label@example.com") {
				t.Fatalf("message = %q, want seat and login", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("seat_in_use attention item missing: %+v", items)
	}

	if _, err := st.ClearSeatRest(ctx, "fb", "freebuff"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestSeat(ctx, "fb", "freebuff", "in use: user@example.com", 1, now, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items, err = h.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, it := range items {
		if it.Kind == "seat_in_use" {
			found = true
			if !strings.Contains(it.Message, "user@example.com") {
				t.Fatalf("message = %q, want login", it.Message)
			}
		}
	}
	if !found {
		t.Fatalf("seat_in_use attention item missing: %+v", items)
	}

	// expired rest clears the item
	if _, err := st.ClearSeatRest(ctx, "fb", "freebuff"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestSeat(ctx, "fb", "freebuff", "in use: user@example.com", 1, now.Add(-20*time.Minute), now.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items, err = h.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == "seat_in_use" {
			t.Fatalf("expired seat_in_use item should be gone: %+v", items)
		}
	}
}

// The budget attention item names the effort, shows how much of the budget is
// used and which setting to change. It clears when the budget is raised or
// the effort ends.
func TestBudgetAttentionItemShowsUsageAndClears(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	st := h.st
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	if err := st.CreateProject(ctx, "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := st.CreateEffort(ctx, "t", "proj", "Budget Effort", false)
	if err != nil {
		t.Fatal(err)
	}
	budget := int64(10)
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{BudgetTokens: &budget}); err != nil {
		t.Fatal(err)
	}
	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "verify", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordStageTokens(ctx, sg.ID, 9); err != nil {
		t.Fatal(err)
	}
	budgetItem := func() *AttentionItem {
		t.Helper()
		items, err := h.eng.Attention(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			if items[i].Kind == "budget_cap" && items[i].Effort == ef.ID {
				return &items[i]
			}
		}
		return nil
	}
	it := budgetItem()
	if it == nil {
		t.Fatalf("budget attention item missing")
	}
	if it.Project != "proj" || it.Effort != ef.ID {
		t.Fatalf("item project/effort = %q/%d, want proj/%d", it.Project, it.Effort, ef.ID)
	}
	msg := it.Message
	if !strings.Contains(msg, fmt.Sprintf("Effort %d", ef.ID)) || !strings.Contains(msg, "Budget Effort") {
		t.Fatalf("message %q does not name the effort", msg)
	}
	if !strings.Contains(msg, "9 of 10 tokens") || !strings.Contains(msg, "90%") {
		t.Fatalf("message %q does not show how much of the budget is used", msg)
	}
	if !strings.Contains(msg, "budget_tokens") {
		t.Fatalf("message %q does not name the setting to change", msg)
	}

	// Raising the budget clears the item.
	higher := int64(100)
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{BudgetTokens: &higher}); err != nil {
		t.Fatal(err)
	}
	if it := budgetItem(); it != nil {
		t.Fatalf("budget item still present after the budget was raised: %+v", it)
	}

	// Exhausting again, then ending the effort, clears the item too.
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{BudgetTokens: &budget}); err != nil {
		t.Fatal(err)
	}
	if budgetItem() == nil {
		t.Fatalf("budget item missing after the budget was lowered again")
	}
	done := model.EffortComplete
	if _, err := st.UpdateEffort(ctx, "t", ef.ID, store.EffortPatch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if it := budgetItem(); it != nil {
		t.Fatalf("budget item still present after the effort ended: %+v", it)
	}
}
