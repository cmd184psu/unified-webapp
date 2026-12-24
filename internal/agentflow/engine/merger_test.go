package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestParseMergerReply(t *testing.T) {
	raw, outcome, err := parseFinal("merger", `{"summary":"kept both","files":["a.go"],"notes":[]}`, false)
	if err != nil || outcome != OutcomePass || len(raw) == 0 {
		t.Fatalf("parse merger: raw=%s outcome=%s err=%v", raw, outcome, err)
	}
	blocked, _, err := parseFinal("merger", `{"summary":"cannot hold","blocked":"two behaviours exclude each other","notes":["a.go: one cannot stay"]}`, false)
	if err != nil || len(blocked) == 0 {
		t.Fatalf("parse blocked merger: %s, %v", blocked, err)
	}
	if _, _, err := parseFinal("merger", `{"summary":"","blocked":""}`, false); err == nil {
		t.Fatal("a merger reply with no summary must be rejected")
	}
}

// TestMergerPromptOneConflictedFile is the regression for FR5/AC6: a merger
// stage for a multi-file conflict lists only one conflicted file at a time.
func TestMergerPromptOneConflictedFile(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}}}
	c := newChainRun(t, nil, defs)
	c.candidates("global", "", "merger", "gpu/m2")
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	_, intWT, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ef, err = c.st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	head, err := c.deps().Git.Head(ctx, intWT)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	hash, err := c.st.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merge", Backend: mergeBackend, QueueHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, ms.ID, OutcomePass, "conflict", json.RawMessage(`{"kind":"conflict","files":["a.txt","b.txt","c.txt"]}`)); err != nil {
		t.Fatal(err)
	}
	prompt, err := c.eng.mergerPrompt(ctx, c.slug, model.Stage{Effort: ef.ID, Attempt: att.ID, PromptRef: mergerRef + task.Key})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "a.txt") {
		t.Fatalf("merger prompt lacks the conflicted file:\n%s", prompt)
	}
	if strings.Contains(prompt, "b.txt") || strings.Contains(prompt, "c.txt") {
		t.Fatalf("merger prompt lists more than one conflicted file:\n%s", prompt)
	}
}

func TestConflictMarkers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("left.go", "package a\n<<<<<<< HEAD\nleft\n=======\nright\n>>>>>>> task\n")
	write("clean.go", "package a\n")
	if got := conflictMarkers(dir, []string{"left.go", "clean.go"}); !slices.Equal(got, []string{"left.go"}) {
		t.Fatalf("markers: %v", got)
	}
	if got := conflictMarkers(dir, []string{"missing.go"}); len(got) != 0 {
		t.Fatalf("missing file: %v", got)
	}
}

// TestAfterMergerKeepsBothSides builds a real two-branch conflict where each
// side appends to the same file, resolves it the way a merger must, and checks
// that afterMerger queues the merge reviewer, whose pass commits both sides so
// the deterministic merge then passes.
func TestAfterMergerKeepsBothSides(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}}}
	c := newChainRun(t, nil, defs)
	c.candidates("global", "", "merger", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu/m2")
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	branch, intWT, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ef, err = c.st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	head, err := c.deps().Git.Head(ctx, intWT)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt.Path, "notes.txt"), "task side\n")
	if _, err := c.deps().Git.CommitAll(ctx, c.repo, wt.Path, "task side", gitsvc.Trailers{Task: taskName(task), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(intWT, "notes.txt"), "base side\n")
	if _, err := c.deps().Git.CommitAll(ctx, c.repo, intWT, "base side", gitsvc.Trailers{Task: "base", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	taskBranch := gitsvc.TaskBranch(effortName(ef.ID), taskName(task))
	if _, err := c.deps().Git.Merge(ctx, c.repo, intWT, branch, taskBranch); !errors.Is(err, gitsvc.ErrConflict) {
		t.Fatalf("want a conflict, got %v", err)
	}
	files, err := c.deps().Git.PrepareConflictRepair(ctx, c.repo, wt.Path, branch)
	if err != nil || !slices.Contains(files, "notes.txt") {
		t.Fatalf("prepare conflict: %v, %v", files, err)
	}
	// The merger keeps both sides.
	writeFile(t, filepath.Join(wt.Path, "notes.txt"), "base side\ntask side\n")
	hash, err := c.st.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsed := json.RawMessage(`{"summary":"kept both appends","files":["notes.txt"],"notes":[]}`)
	sg, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merger", Backend: "gpu", Model: "m2", QueueHash: hash, PromptRef: mergerRef + task.Key})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, sg.ID, OutcomePass, "resolved", parsed); err != nil {
		t.Fatal(err)
	}
	merger := model.Stage{Role: "merger", Backend: "gpu", Model: "m2", QueueHash: hash, PromptRef: mergerRef + task.Key, Parsed: parsed}
	merge := model.Stage{Role: "merge", Parsed: json.RawMessage(`{"kind":"conflict","files":["notes.txt"]}`)}
	ch := &chain{proj: proj, eff: ef, task: task, att: att, stages: []model.Stage{merge, merger}}
	prompt, err := c.eng.mergerReviewPrompt(ctx, c.slug, model.Stage{Effort: ef.ID, Attempt: att.ID, PromptRef: mergeReviewRef + task.Key})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"base side", "task side"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("merge review prompt lacks %q:\n%s", want, prompt)
		}
	}
	handled, err := c.eng.afterMerger(ctx, ch, merger)
	if err != nil || !handled {
		t.Fatalf("afterMerger handled=%v err=%v", handled, err)
	}
	review := model.Stage{Role: "reviewer", Backend: "gpu", Model: "m2", PromptRef: mergeReviewRef + task.Key,
		Parsed: json.RawMessage(`{"verdict":"pass","summary":"both appends kept","issues":[],"repair_prompt":""}`)}
	ch.stages = []model.Stage{merge, merger, review}
	if err := c.eng.afterMergeReview(ctx, ch, review); err != nil {
		t.Fatalf("afterMergeReview: %v", err)
	}
	body := gitT(t, c.repo, "show", taskBranch+":notes.txt")
	if !strings.Contains(body, "base side") || !strings.Contains(body, "task side") {
		t.Fatalf("resolution dropped a side: %q", body)
	}
	if _, err := c.deps().Git.Merge(ctx, c.repo, intWT, branch, taskBranch); err != nil {
		t.Fatalf("resolved merge still conflicts: %v", err)
	}
}

func TestMergerTimeoutAndMergeFiles(t *testing.T) {
	set := store.Settings{MergerTimeout: 17 * time.Minute, PlanTimeout: time.Minute}
	if got := roleTimeout(set, "merger"); got != 17*time.Minute {
		t.Fatalf("merger timeout: %s", got)
	}
	stages := []model.Stage{
		{Role: "merge", Parsed: json.RawMessage(`{"kind":"conflict","files":["a.go"]}`)},
		{Role: "merge", Parsed: json.RawMessage(`{"kind":"conflict","files":["b.go","c.go"]}`)},
	}
	if got := mergeConflictFiles(&chain{stages: stages}); !slices.Equal(got, []string{"b.go", "c.go"}) {
		t.Fatalf("newest conflict files: %v", got)
	}
}

func TestDeliveredMergerPromptsIncludeProcessRulings(t *testing.T) {
	for _, tc := range []struct{ role, ref, reply string }{
		{"merger", mergerRef, `{"summary":"kept both","files":["notes.txt"],"notes":[]}`},
		{"reviewer", mergeReviewRef, reviewPass},
	} {
		t.Run(tc.role, func(t *testing.T) {
			c := newChainRun(t, nil, chainDefs()[:1])
			c.setLimits(map[string]string{"rulings_file": "RULINGS.md"})
			c.mustResume()
			ctx := context.Background()
			ef, err := c.st.GetEffort(ctx, c.effort)
			if err != nil {
				t.Fatal(err)
			}
			task := c.tasks[0]
			proj, err := c.st.GetProject(ctx, c.slug)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(c.repo, "RULINGS.md"), testRulingsFile)
			gitT(t, c.repo, "add", "RULINGS.md")
			gitT(t, c.repo, "commit", "-m", "record project rulings")
			_, integration, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
			if err != nil {
				t.Fatal(err)
			}
			head, err := c.deps().Git.Head(ctx, integration)
			if err != nil {
				t.Fatal(err)
			}
			wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
			if err != nil {
				t.Fatal(err)
			}
			att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
			if err != nil {
				t.Fatal(err)
			}
			for _, site := range []struct{ path, side string }{{integration, "base"}, {wt.Path, "task"}} {
				writeFile(t, filepath.Join(site.path, "notes.txt"), site.side+" side\n")
				if _, err := c.deps().Git.CommitAll(ctx, c.repo, site.path, site.side+" side", gitsvc.Trailers{Task: taskName(task), Attempt: 1}); err != nil {
					t.Fatal(err)
				}
			}
			h, err := c.st.ApprovedQueueHash(ctx, ef.ID)
			if err != nil {
				t.Fatal(err)
			}
			st, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: tc.role, PromptRef: tc.ref + task.Key, Backend: "gpu", Model: "m2", QueueHash: h})
			if err != nil {
				t.Fatal(err)
			}
			c.fake.Script(tc.role, runner.Step{Reply: tc.reply})
			finished := c.harness.run(fixture{stage: st, lane: c.lane(BackendLane("gpu")), payload: StagePayload{Project: c.slug, Effort: ef.ID, Task: task.ID, Stage: st.ID, Attempt: att.ID, QueueHash: h}})
			calls := c.fake.CallsFor(tc.role)
			if len(calls) != 1 {
				t.Fatalf("got %d runner calls: %s %s", len(calls), finished.Outcome, finished.RawOutput)
			}
			raw, err := os.ReadFile(calls[0].Request.PromptPath)
			if err != nil {
				t.Fatal(err)
			}
			p := string(raw)
			if strings.Count(p, "| R-PROC | process |") != 1 || !strings.Contains(p, "project's single source of truth") || strings.Contains(p, "| R-003 | corruption distance |") {
				t.Fatalf("delivered %s prompt did not contain exactly the scoped process ruling", tc.role)
			}
		})
	}
}

// TestAfterMergerOneSideFailsNoLoss is the regression for FR4/D4: a merger
// resolution that keeps only one side of a conflict is refused by noLoss and
// retried instead of being committed.
func TestAfterMergerOneSideFailsNoLoss(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}}}
	c := newChainRun(t, nil, defs)
	c.candidates("global", "", "merger", "gpu/m1", "gpu/m2")
	c.candidates("global", "", "reviewer", "gpu/m2")
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	branch, intWT, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ef, err = c.st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	head, err := c.deps().Git.Head(ctx, intWT)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt.Path, "notes.txt"), "task side\n")
	if _, err := c.deps().Git.CommitAll(ctx, c.repo, wt.Path, "task side", gitsvc.Trailers{Task: taskName(task), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(intWT, "notes.txt"), "base side\n")
	if _, err := c.deps().Git.CommitAll(ctx, c.repo, intWT, "base side", gitsvc.Trailers{Task: "base", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	taskBranch := gitsvc.TaskBranch(effortName(ef.ID), taskName(task))
	if _, err := c.deps().Git.Merge(ctx, c.repo, intWT, branch, taskBranch); !errors.Is(err, gitsvc.ErrConflict) {
		t.Fatalf("want a conflict, got %v", err)
	}
	files, err := c.deps().Git.PrepareConflictRepair(ctx, c.repo, wt.Path, branch)
	if err != nil || !slices.Contains(files, "notes.txt") {
		t.Fatalf("prepare conflict: %v, %v", files, err)
	}
	// The merger keeps only the task side, dropping the base side.
	writeFile(t, filepath.Join(wt.Path, "notes.txt"), "task side\n")
	hash, err := c.st.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsed := json.RawMessage(`{"summary":"kept only task side","files":["notes.txt"],"notes":[]}`)
	sg, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merger", Backend: "gpu", Model: "m2", QueueHash: hash, PromptRef: mergerRef + task.Key})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, sg.ID, OutcomePass, "resolved", parsed); err != nil {
		t.Fatal(err)
	}
	merger := model.Stage{Role: "merger", Backend: "gpu", Model: "m2", QueueHash: hash, PromptRef: mergerRef + task.Key, Parsed: parsed}
	merge := model.Stage{Role: "merge", Parsed: json.RawMessage(`{"kind":"conflict","files":["notes.txt"]}`)}
	ch := &chain{proj: proj, eff: ef, task: task, att: att, stages: []model.Stage{merge, merger}}
	handled, err := c.eng.afterMerger(ctx, ch, merger)
	if err != nil || !handled {
		t.Fatalf("afterMerger handled=%v err=%v", handled, err)
	}
	stages, err := c.st.ListAttemptStages(ctx, att.ID)
	if err != nil {
		t.Fatal(err)
	}
	mergers := 0
	reviewers := 0
	for _, st := range stages {
		if st.Role == "merger" {
			mergers++
		}
		if st.Role == "reviewer" {
			reviewers++
		}
	}
	if mergers != 2 {
		t.Errorf("noLoss accepted a merge that drops a line from one side")
		return
	}
	if reviewers != 0 {
		t.Fatalf("one-side resolution must not reach review, got %d reviewers", reviewers)
	}
}

// TestThreeFileConflictPerFileMergerSequencing is the regression for AC6: a
// three-file conflict queues three per-file merger stages in order, a failure
// on the second retries only the second, the first file's resolution is
// read-only context for the second, and starting a new conflict merge stage
// clears the resolved set.
func TestThreeFileConflictPerFileMergerSequencing(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}}}
	c := newChainRun(t, nil, defs)
	c.candidates("global", "", "merger", "gpu/m1", "gpu/m2")
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	branch, intWT, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ef, err = c.st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	head, err := c.deps().Git.Head(ctx, intWT)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	taskBranch := gitsvc.TaskBranch(effortName(ef.ID), taskName(task))
	baseBranch := branch
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(wt.Path, name), []byte(name+" side\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.deps().Git.CommitAll(ctx, c.repo, wt.Path, "task side "+name, gitsvc.Trailers{Task: taskName(task), Attempt: 1}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(intWT, name), []byte("base side "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.deps().Git.CommitAll(ctx, c.repo, intWT, "base side "+name, gitsvc.Trailers{Task: "base", Attempt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.deps().Git.Merge(ctx, c.repo, intWT, baseBranch, taskBranch); !errors.Is(err, gitsvc.ErrConflict) {
		t.Fatalf("want a three-file conflict, got %v", err)
	}
	files, err := c.deps().Git.PrepareConflictRepair(ctx, c.repo, wt.Path, baseBranch)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files, "a.txt") || !slices.Contains(files, "b.txt") || !slices.Contains(files, "c.txt") {
		t.Fatalf("expected three conflicted files, got %v", files)
	}
	hash, err := c.st.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merge", Backend: mergeBackend, QueueHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, ms.ID, OutcomePass, "conflict", json.RawMessage(`{"kind":"conflict","files":["a.txt","b.txt","c.txt"]}`)); err != nil {
		t.Fatal(err)
	}
	merge := model.Stage{ID: ms.ID, Role: "merge", Backend: mergeBackend, QueueHash: hash, Parsed: json.RawMessage(`{"kind":"conflict","files":["a.txt","b.txt","c.txt"]}`)}
	ch := &chain{proj: proj, eff: ef, task: task, att: att, stages: []model.Stage{merge}}

	findQueuedMerger := func() model.Stage {
		t.Helper()
		stages, err := c.st.ListAttemptStages(ctx, att.ID)
		if err != nil {
			t.Fatal(err)
		}
		for i := len(stages) - 1; i >= 0; i-- {
			if stages[i].Role == "merger" && stages[i].State != "done" {
				return stages[i]
			}
		}
		t.Fatal("no queued merger")
		return model.Stage{}
	}

	// Stage 1: a.txt
	handled, err := c.eng.handleMergeConflict(ctx, ch, merge)
	if err != nil || !handled {
		t.Fatalf("handleMergeConflict for a.txt: handled=%v err=%v", handled, err)
	}
	if got := c.eng.currentConflictFile(ch); got != "a.txt" {
		t.Fatalf("current conflict file = %q, want a.txt", got)
	}
	m1 := findQueuedMerger()
	p1, err := c.eng.mergerPrompt(ctx, c.slug, m1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p1, "Conflicted file (resolve this one):\n\n- a.txt\n") {
		t.Fatalf("first merger prompt does not target a.txt:\n%s", p1)
	}
	if strings.Contains(p1, "Conflicted file (resolve this one):\n\n- b.txt\n") || strings.Contains(p1, "Conflicted file (resolve this one):\n\n- c.txt\n") {
		t.Fatalf("first merger prompt targets more than a.txt:\n%s", p1)
	}
	// resolve a.txt with both sides' lines
	if err := os.WriteFile(filepath.Join(wt.Path, "a.txt"), []byte("base side a.txt\na.txt side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, m1.ID, OutcomePass, "resolved", json.RawMessage(`{"summary":"ok","files":["a.txt"],"notes":[]}`)); err != nil {
		t.Fatal(err)
	}
	m1, _ = c.st.GetStage(ctx, m1.ID)
	ch.stages = append(ch.stages, m1)
	handled, err = c.eng.afterMerger(ctx, ch, m1)
	if err != nil || !handled {
		t.Fatalf("afterMerger for a.txt: handled=%v err=%v", handled, err)
	}
	// finish the queued merge reviewer so the resolution is committed
	var rev model.Stage
	stagesRev, _ := c.st.ListAttemptStages(ctx, att.ID)
	for i := len(stagesRev) - 1; i >= 0; i-- {
		if stagesRev[i].Role == "reviewer" && stagesRev[i].State != "done" {
			rev = stagesRev[i]
			break
		}
	}
	if rev.ID == 0 {
		t.Fatal("no queued merge reviewer for a.txt")
	}
	if err := c.st.FinishStage(ctx, rev.ID, OutcomePass, "pass", json.RawMessage(reviewPass)); err != nil {
		t.Fatal(err)
	}
	rev, _ = c.st.GetStage(ctx, rev.ID)
	ch.stages = append(ch.stages, rev)
	if err := c.eng.afterMergeReview(ctx, ch, rev); err != nil {
		t.Fatalf("afterMergeReview for a.txt: %v", err)
	}

	// Stage 2: b.txt
	if got := c.eng.currentConflictFile(ch); got != "b.txt" {
		t.Fatalf("current conflict file = %q, want b.txt", got)
	}
	m2 := findQueuedMerger()
	p2, err := c.eng.mergerPrompt(ctx, c.slug, m2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p2, "Conflicted file (resolve this one):\n\n- b.txt\n") {
		t.Fatalf("second merger prompt does not target b.txt:\n%s", p2)
	}
	// fail the second merger (payload does not name the file; the retried stage must still target b.txt)
	if err := c.st.FinishStage(ctx, m2.ID, OutcomeInfraCrash, "second crashed", json.RawMessage(`{"summary":"crash","files":[],"notes":[]}`)); err != nil {
		t.Fatal(err)
	}
	m2, err = c.st.GetStage(ctx, m2.ID)
	if err != nil {
		t.Fatal(err)
	}
	ch.stages = append(ch.stages, m2)
	if err := c.eng.retryMerger(ctx, ch, m2, "second crashed"); err != nil {
		t.Fatal(err)
	}
	// retried stage names b.txt via currentConflictFile/mergerPrompt
	if got := c.eng.currentConflictFile(ch); got != "b.txt" {
		t.Fatalf("retried current conflict file = %q, want b.txt", got)
	}
	retry := findQueuedMerger()
	pr, err := c.eng.mergerPrompt(ctx, c.slug, retry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pr, "Conflicted file (resolve this one):\n\n- b.txt\n") {
		t.Fatalf("retried merger prompt does not target b.txt:\n%s", pr)
	}
	// finish retry as pass for b.txt
	if err := os.WriteFile(filepath.Join(wt.Path, "b.txt"), []byte("base side b.txt\nb.txt side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, retry.ID, OutcomePass, "resolved", json.RawMessage(`{"summary":"ok","files":["b.txt"],"notes":[]}`)); err != nil {
		t.Fatal(err)
	}
	retry, _ = c.st.GetStage(ctx, retry.ID)
	ch.stages = append(ch.stages, retry)
	handled, err = c.eng.afterMerger(ctx, ch, retry)
	if err != nil || !handled {
		t.Fatalf("afterMerger for b.txt retry: handled=%v err=%v", handled, err)
	}
	var rev2 model.Stage
	stagesRev2, _ := c.st.ListAttemptStages(ctx, att.ID)
	for i := len(stagesRev2) - 1; i >= 0; i-- {
		if stagesRev2[i].Role == "reviewer" && stagesRev2[i].State != "done" {
			rev2 = stagesRev2[i]
			break
		}
	}
	if rev2.ID != 0 {
		if err := c.st.FinishStage(ctx, rev2.ID, OutcomePass, "pass", json.RawMessage(reviewPass)); err != nil {
			t.Fatal(err)
		}
		rev2, _ = c.st.GetStage(ctx, rev2.ID)
		ch.stages = append(ch.stages, rev2)
		if err := c.eng.afterMergeReview(ctx, ch, rev2); err != nil {
			t.Fatalf("afterMergeReview for b.txt: %v", err)
		}
	}

	// Stage 3: c.txt
	if got := c.eng.currentConflictFile(ch); got != "c.txt" {
		t.Fatalf("current conflict file = %q, want c.txt", got)
	}
	m3 := findQueuedMerger()
	p3, err := c.eng.mergerPrompt(ctx, c.slug, m3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p3, "Conflicted file (resolve this one):\n\n- c.txt\n") {
		t.Fatalf("third merger prompt does not target c.txt:\n%s", p3)
	}

	// resolved set + new conflict clears it
	if err := os.WriteFile(filepath.Join(wt.Path, "a.txt"), []byte("resolved a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.markResolved(ctx, ch, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "b.txt"), []byte("resolved b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.markResolved(ctx, ch, "b.txt"); err != nil {
		t.Fatal(err)
	}
	resolved := c.eng.resolvedFiles(task.ID)
	if !slices.Contains(resolved, "a.txt") || !slices.Contains(resolved, "b.txt") {
		t.Fatal("expected a.txt and b.txt resolved before second merge")
	}
	newMerge := merge
	newMerge.ID = merge.ID + 2000
	ch.stages[0] = newMerge
	c.eng.syncResolvedStage(task.ID, newestConflictMergeStageID(ch))
	if len(c.eng.resolvedFiles(task.ID)) != 0 {
		t.Fatalf("resolved set not cleared on new conflict: %v", c.eng.resolvedFiles(task.ID))
	}

	// single-file conflict queues exactly one merger stage
	c2 := newChainRun(t, nil, defs)
	c2.candidates("global", "", "merger", "gpu/m2")
	ctx2 := context.Background()
	ef2, err := c2.st.GetEffort(ctx2, c2.effort)
	if err != nil {
		t.Fatal(err)
	}
	ch2 := conflictChain(t, c2, ef2)
	handled, err = c2.eng.handleMergeConflict(ctx2, ch2, ch2.stages[0])
	if err != nil || !handled {
		t.Fatalf("single-file handleMergeConflict: handled=%v err=%v", handled, err)
	}
	stages2, err := c2.st.ListAttemptStages(ctx2, ch2.att.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, st := range stages2 {
		if st.Role == "merger" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("single-file conflict queued %d mergers, want 1", n)
	}
}

// TestMergerPromptListsResolvedFiles verifies the resolved file is listed as
// read-only context and is not the current conflicted file.
func TestMergerPromptListsResolvedFiles(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}}}
	c := newChainRun(t, nil, defs)
	c.candidates("global", "", "merger", "gpu/m2")
	ctx := context.Background()
	proj, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	task := c.tasks[0]
	_, intWT, err := c.eng.ensureIntegration(ctx, proj, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ef, err = c.st.GetEffort(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	head, err := c.deps().Git.Head(ctx, intWT)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := c.deps().Git.AddTaskWorktree(ctx, c.repo, c.slug, effortName(ef.ID), taskName(task), head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	att, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, wt.Path, "m1")
	if err != nil {
		t.Fatal(err)
	}
	hash, err := c.st.ApprovedQueueHash(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "merge", Backend: mergeBackend, QueueHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, ms.ID, OutcomePass, "conflict", json.RawMessage(`{"kind":"conflict","files":["a.txt","b.txt","c.txt"]}`)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wt.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt.Path, "a.txt"), []byte("resolved a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := &chain{proj: proj, eff: ef, task: task, att: att, stages: []model.Stage{{Role: "merge", ID: ms.ID, QueueHash: hash, Parsed: json.RawMessage(`{"kind":"conflict","files":["a.txt","b.txt","c.txt"]}`)}}}
	if err := c.eng.markResolved(ctx, ch, "a.txt"); err != nil {
		t.Fatal(err)
	}
	prompt, err := c.eng.mergerPrompt(ctx, c.slug, model.Stage{Effort: ef.ID, Attempt: att.ID, PromptRef: mergerRef + task.Key})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Already resolved (read-only context; do not edit):\n\n- a.txt\n") {
		t.Fatalf("merger prompt lacks the resolved file:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Conflicted file (resolve this one):\n\n- b.txt\n") {
		t.Fatalf("merger prompt lacks the current conflicted file:\n%s", prompt)
	}
	if strings.Contains(prompt, "Conflicted file (resolve this one):\n\n- a.txt\n") {
		t.Fatalf("merger prompt wrongly lists resolved file as conflicted:\n%s", prompt)
	}
}

func queueMerger(t *testing.T, c *chainRun, ctx context.Context, ch *chain, hash string, file string) model.Stage {
	t.Helper()
	c.eng.syncResolvedStage(ch.task.ID, newestConflictMergeStageID(ch))
	started, waiting, err := c.eng.startOneMerger(ctx, ch, ch.stages[len(ch.stages)-1])
	if err != nil || !started || waiting {
		t.Fatalf("startOneMerger for %s: started=%v waiting=%v err=%v", file, started, waiting, err)
	}
	stages, err := c.st.ListAttemptStages(ctx, ch.att.ID)
	if err != nil {
		t.Fatal(err)
	}
	var merger *model.Stage
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].Role == "merger" {
			merger = &stages[i]
			break
		}
	}
	if merger == nil {
		t.Fatalf("want a queued merger for %s", file)
	}
	if err := c.st.FinishStage(ctx, merger.ID, OutcomePass, "resolved", json.RawMessage(`{"summary":"ok","files":["`+file+`"],"notes":[]}`)); err != nil {
		t.Fatal(err)
	}
	return *merger
}

func mergerOrder(t *testing.T, c *chainRun, ctx context.Context, att model.Attempt) []string {
	t.Helper()
	stages, err := c.st.ListAttemptStages(ctx, att.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, st := range stages {
		if st.Role != "merger" {
			continue
		}
		var m schema.MergerOut
		if json.Unmarshal(st.Parsed, &m) == nil && len(m.Files) > 0 {
			out = append(out, m.Files[0])
		}
	}
	return out
}
