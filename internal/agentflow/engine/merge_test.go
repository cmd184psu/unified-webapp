package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestMergeVerifyIgnoresListedException(t *testing.T) {
	longFunc := "package a\n\nfunc f() {\n" + strings.Repeat("\t_ = 1\n", 60) + "}\n"

	defs := []model.TaskDef{{
		Key:          "T1",
		Phase:        "P",
		Title:        "first",
		Prompt:       "do",
		Acceptance:   []string{"ok"},
		FilesTouched: []string{"a.go", "exceptions.txt"},
	}}
	c := newChainRun(t, nil, defs)
	c.commitFile("a_test.go", "package a\n\nvar called = f\n")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"lint_mode": "enforce"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{
		Reply: `{"summary":"did it","files_changed":["a.go","exceptions.txt"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			if err := os.WriteFile(filepath.Join(r.Workdir, "a.go"), []byte(longFunc), 0o644); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(r.Workdir, "exceptions.txt"), []byte("a.go 1 3 # owner approved\n"), 0o644)
		},
	})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	if ef.Status != model.EffortComplete {
		t.Fatalf("effort not complete: status=%s attempts=%+v", ef.Status, c.attempts(0))
	}
}

func TestMergeVerifyHonoursLintModeOff(t *testing.T) {
	longFunc := "package a\n\nfunc f() {\n" + strings.Repeat("\t_ = 1\n", 60) + "}\n"

	defs := []model.TaskDef{{
		Key:          "T1",
		Phase:        "P",
		Title:        "first",
		Prompt:       "do",
		Acceptance:   []string{"ok"},
		FilesTouched: []string{"a.go"},
	}}
	c := newChainRun(t, nil, defs)
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"lint_mode": "off"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{
		Reply: `{"summary":"did it","files_changed":["a.go"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			return os.WriteFile(filepath.Join(r.Workdir, "a.go"), []byte(longFunc), 0o644)
		},
	})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	if ef.Status != model.EffortComplete {
		t.Fatalf("effort not complete with lint off: status=%s attempts=%+v", ef.Status, c.attempts(0))
	}
}

// TestMergeExecutorDroppedLinesAndBuild exercises the merge executor's
// dropped-line refusal and web-artifact regeneration with a real repository
// and a stub build script.
func TestMergeExecutorDroppedLinesAndBuild(t *testing.T) {
	stubTsc(t)
	// --- build regenerates web artifacts and commits them ---
	{
		defs := []model.TaskDef{{
			Key: "T1", Phase: "P", Title: "web", Prompt: "do",
			Acceptance: []string{"ok"}, FilesTouched: []string{"web/a.ts"},
		}}
		c := newChainRun(t, nil, defs)
		repo := c.repo
		writeFileMkdir(t, filepath.Join(repo, "web", "a.ts"), "export const a = 1\n")
		writeFileMkdir(t, filepath.Join(repo, "web", "b.ts"), "export const b = 2\n")
		writeFileMkdir(t, filepath.Join(repo, "web", "x", "js", "bundle.js"), "old bundle\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "list-artifacts.mjs"), "process.stdout.write('web/x/js/bundle.js\\n');\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "build.mjs"), "import fs from 'node:fs'; fs.writeFileSync('web/x/js/bundle.js','BUILD STUB OUTPUT\\n');\n")
		writeFileMkdir(t, filepath.Join(repo, "package.json"), "{\"name\":\"x\",\"scripts\":{\"build\":\"node scripts/build.mjs\",\"typecheck\":\"echo typecheck ok\",\"test:web\":\"echo test:web ok\"}}\n")
		gitT(t, repo, "add", "-A")
		gitT(t, repo, "commit", "-q", "-m", "web scaffold")
		newHead := gitT(t, repo, "rev-parse", "HEAD")
		if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
			t.Fatal(err)
		}

		c.fake.Script("worker", runner.Step{
			Reply: `{"summary":"did it","files_changed":["web/a.ts"],"learnings":[]}`,
			Edit: func(r runner.Request) error {
				return os.WriteFile(filepath.Join(r.Workdir, "web", "a.ts"), []byte("export const a = 2\n"), 0o644)
			},
		})
		c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
		c.run()
		waitFor(t, "effort complete", func() bool {
			ef, err := c.st.GetEffort(context.Background(), c.effort)
			return err == nil && ef.Status == model.EffortComplete
		})
		ef, _ := c.st.GetEffort(context.Background(), c.effort)
		got := gitT(t, c.repo, "show", ef.IntegrationBranch+":web/x/js/bundle.js")
		if got != "BUILD STUB OUTPUT" {
			t.Fatalf("merged bundle = %q; want BUILD STUB OUTPUT", got)
		}
	}

	// --- no web source change runs no build ---
	{
		defs := []model.TaskDef{{
			Key: "T1", Phase: "P", Title: "notes", Prompt: "do",
			Acceptance: []string{"ok"}, FilesTouched: []string{"notes.txt"},
		}}
		c := newChainRun(t, nil, defs)
		repo := c.repo
		writeFileMkdir(t, filepath.Join(repo, "notes.txt"), "note\n")
		writeFileMkdir(t, filepath.Join(repo, "web", "x", "js", "bundle.js"), "old bundle\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "list-artifacts.mjs"), "process.stdout.write('web/x/js/bundle.js\\n');\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "build.mjs"), "process.stderr.write('BUILD SHOULD NOT RUN\\n'); process.exit(1);\n")
		writeFileMkdir(t, filepath.Join(repo, "package.json"), "{\"name\":\"x\",\"scripts\":{\"build\":\"node scripts/build.mjs\",\"typecheck\":\"echo typecheck ok\",\"test:web\":\"echo test:web ok\"}}\n")
		gitT(t, repo, "add", "-A")
		gitT(t, repo, "commit", "-q", "-m", "scaffold")
		newHead := gitT(t, repo, "rev-parse", "HEAD")
		if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
			t.Fatal(err)
		}

		c.fake.Script("worker", runner.Step{
			Reply: `{"summary":"did it","files_changed":["notes.txt"],"learnings":[]}`,
			Edit: func(r runner.Request) error {
				return os.WriteFile(filepath.Join(r.Workdir, "notes.txt"), []byte("note changed\n"), 0o644)
			},
		})
		c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
		c.run()
		waitFor(t, "effort complete", func() bool {
			ef, err := c.st.GetEffort(context.Background(), c.effort)
			return err == nil && ef.Status == model.EffortComplete
		})
		ef, _ := c.st.GetEffort(context.Background(), c.effort)
		got := gitT(t, c.repo, "show", ef.IntegrationBranch+":web/x/js/bundle.js")
		if got != "old bundle" {
			t.Fatalf("bundle = %q; want old bundle (no build)", got)
		}
	}

	// --- failing build fails the merge with its output as the reason ---
	{
		defs := []model.TaskDef{{
			Key: "T1", Phase: "P", Title: "web", Prompt: "do",
			Acceptance: []string{"ok"}, FilesTouched: []string{"web/a.ts"},
		}}
		c := newChainRun(t, nil, defs)
		c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
		repo := c.repo
		writeFileMkdir(t, filepath.Join(repo, "web", "a.ts"), "export const a = 1\n")
		writeFileMkdir(t, filepath.Join(repo, "web", "x", "js", "bundle.js"), "old bundle\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "list-artifacts.mjs"), "process.stdout.write('web/x/js/bundle.js\\n');\n")
		writeFileMkdir(t, filepath.Join(repo, "scripts", "build.mjs"), "process.stderr.write('BUILD FAIL OUTPUT\\n'); process.exit(1);\n")
		writeFileMkdir(t, filepath.Join(repo, "package.json"), "{\"name\":\"x\",\"scripts\":{\"build\":\"node scripts/build.mjs\",\"typecheck\":\"echo typecheck ok\",\"test:web\":\"echo test:web ok\"}}\n")
		gitT(t, repo, "add", "-A")
		gitT(t, repo, "commit", "-q", "-m", "web scaffold")
		newHead := gitT(t, repo, "rev-parse", "HEAD")
		if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
			t.Fatal(err)
		}

		c.fake.Script("worker", runner.Step{
			Reply: `{"summary":"did it","files_changed":["web/a.ts"],"learnings":[]}`,
			Edit: func(r runner.Request) error {
				return os.WriteFile(filepath.Join(r.Workdir, "web", "a.ts"), []byte("export const a = 2\n"), 0o644)
			},
		})
		c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
		c.run()
		finished := func() int {
			n := 0
			for i := range c.tasks {
				for _, a := range c.attempts(i) {
					if a.Outcome != "" {
						n++
					}
				}
			}
			return n
		}
		waitFor(t, "attempt finished", func() bool { return finished() >= 1 })

		ef, _ := c.st.GetEffort(context.Background(), c.effort)
		intWT := filepath.Join(c.deps().DataDir, "worktrees", c.slug, effortName(c.effort), "_integration")
		if st := gitT(t, intWT, "status", "--porcelain"); st != "" {
			t.Fatalf("integration worktree is dirty after the reset:\n%s", st)
		}
		if head, tip := gitT(t, intWT, "rev-parse", "HEAD"), gitT(t, c.repo, "rev-parse", ef.IntegrationBranch); head != tip {
			t.Fatalf("integration worktree HEAD %s != branch tip %s", head, tip)
		}
		bundle := gitT(t, c.repo, "show", ef.IntegrationBranch+":web/x/js/bundle.js")
		if bundle != "old bundle" {
			t.Fatalf("bundle = %q; want old bundle (reset)", bundle)
		}

		var mergeStage model.Stage
		for i := range c.tasks {
			stages, _ := c.st.ListAttemptStages(context.Background(), c.attempts(i)[0].ID)
			if len(stages) == 0 {
				continue
			}
			if last := stages[len(stages)-1]; last.Role == "merge" {
				mergeStage = last
			}
		}
		if mergeStage.ID == 0 {
			t.Fatal("no merge stage recorded")
		}
		if mergeStage.Outcome != OutcomeRepair {
			t.Fatalf("merge stage outcome = %s; want repair", mergeStage.Outcome)
		}
		var m struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(mergeStage.Parsed, &m); err != nil || m.Kind != "build" {
			t.Fatalf("merge stage = %+v (%v); want kind build", mergeStage, err)
		}
		if !strings.Contains(mergeStage.RawOutput, "BUILD FAIL OUTPUT") {
			t.Fatalf("merge stage reason = %q; want build output", mergeStage.RawOutput)
		}
	}
}

// TestMergeExecutorRebuildsTsxSource closes the FR6 gap: a merge that changes a
// .tsx source (smbedit) triggers the web rebuild and regenerates its bundle.
func TestMergeExecutorRebuildsTsxSource(t *testing.T) {
	stubTsc(t)
	defs := []model.TaskDef{{
		Key: "T1", Phase: "P", Title: "web", Prompt: "do",
		Acceptance: []string{"ok"}, FilesTouched: []string{"web/smbedit/src/main.tsx"},
	}}
	c := newChainRun(t, nil, defs)
	repo := c.repo
	writeFileMkdir(t, filepath.Join(repo, "web", "smbedit", "src", "main.tsx"), "export const a = 1\n")
	writeFileMkdir(t, filepath.Join(repo, "web", "smbedit", "js", "bundle.js"), "old bundle\n")
	writeFileMkdir(t, filepath.Join(repo, "scripts", "list-artifacts.mjs"), "process.stdout.write('web/smbedit/js/bundle.js\\n');\n")
	writeFileMkdir(t, filepath.Join(repo, "scripts", "build.mjs"), "import fs from 'node:fs'; fs.writeFileSync('web/smbedit/js/bundle.js','BUILD STUB OUTPUT\\n');\n")
	writeFileMkdir(t, filepath.Join(repo, "package.json"), "{\"name\":\"x\",\"scripts\":{\"build\":\"node scripts/build.mjs\",\"typecheck\":\"echo typecheck ok\",\"test:web\":\"echo test:web ok\"}}\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "web scaffold")
	newHead := gitT(t, repo, "rev-parse", "HEAD")
	if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.st.UpdateEffortStatusIf(context.Background(), "t", c.effort, model.EffortDraft, model.EffortRunning); err != nil || !ok {
		t.Fatalf("move effort to running: %v (ok=%v)", err, ok)
	}

	c.fake.Script("worker", runner.Step{
		Reply: `{"summary":"did it","files_changed":["web/smbedit/src/main.tsx"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			return os.WriteFile(filepath.Join(r.Workdir, "web", "smbedit", "src", "main.tsx"), []byte("export const a = 2\n"), 0o644)
		},
	})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	got := gitT(t, c.repo, "show", ef.IntegrationBranch+":web/smbedit/js/bundle.js")
	if got != "BUILD STUB OUTPUT" {
		t.Fatalf("merged bundle = %q; want BUILD STUB OUTPUT", got)
	}
}

// TestMergeExecutorRebuildsCssSource closes the FR6 gap for the shared CSS entry.
func TestMergeExecutorRebuildsCssSource(t *testing.T) {
	stubTsc(t)
	defs := []model.TaskDef{{
		Key: "T1", Phase: "P", Title: "web", Prompt: "do",
		Acceptance: []string{"ok"}, FilesTouched: []string{"web/shared/css/index.css"},
	}}
	c := newChainRun(t, nil, defs)
	repo := c.repo
	writeFileMkdir(t, filepath.Join(repo, "web", "shared", "css", "index.css"), "/* old */\n")
	writeFileMkdir(t, filepath.Join(repo, "web", "shared", "dist", "shared.css"), "old css\n")
	writeFileMkdir(t, filepath.Join(repo, "scripts", "list-artifacts.mjs"), "process.stdout.write('web/shared/dist/shared.css\\n');\n")
	writeFileMkdir(t, filepath.Join(repo, "scripts", "build.mjs"), "import fs from 'node:fs'; fs.mkdirSync('web/shared/dist',{recursive:true}); fs.writeFileSync('web/shared/dist/shared.css','BUILD STUB CSS\\n');\n")
	writeFileMkdir(t, filepath.Join(repo, "package.json"), "{\"name\":\"x\",\"scripts\":{\"build\":\"node scripts/build.mjs\",\"typecheck\":\"echo typecheck ok\",\"test:web\":\"echo test:web ok\"}}\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "web scaffold")
	newHead := gitT(t, repo, "rev-parse", "HEAD")
	if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.st.UpdateEffortStatusIf(context.Background(), "t", c.effort, model.EffortDraft, model.EffortRunning); err != nil || !ok {
		t.Fatalf("move effort to running: %v (ok=%v)", err, ok)
	}

	c.fake.Script("worker", runner.Step{
		Reply: `{"summary":"did it","files_changed":["web/shared/css/index.css"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			return os.WriteFile(filepath.Join(r.Workdir, "web", "shared", "css", "index.css"), []byte("/* new */\n"), 0o644)
		},
	})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	got := gitT(t, c.repo, "show", ef.IntegrationBranch+":web/shared/dist/shared.css")
	if got != "BUILD STUB CSS" {
		t.Fatalf("merged css = %q; want BUILD STUB CSS", got)
	}
}

func writeFileMkdir(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMergeExecutorDroppedLinesEngine drives the merge executor through the
// engine with a temp repo where a task drops a dev-modified line (renames a
// dev-edited file), so the merge returns OutcomeRepair kind dropped.
func TestMergeExecutorDroppedLinesEngine(t *testing.T) {
	defs := []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "dev edit", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt"}},
		{Key: "T2", Phase: "P", Title: "rename", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt", "b.txt"}},
	}
	c := newChainRun(t, nil, defs)
	repo := c.repo
	writeFile(t, filepath.Join(repo, "a.txt"), "one\ntwo\nthree\n")
	gitT(t, repo, "add", "a.txt")
	gitT(t, repo, "commit", "-q", "-m", "base a.txt")
	newHead := gitT(t, repo, "rev-parse", "HEAD")
	if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{BaseCommit: &newHead}); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.st.UpdateEffortStatusIf(context.Background(), "t", c.effort, model.EffortDraft, model.EffortRunning); err != nil || !ok {
		t.Fatalf("move effort to running: %v (ok=%v)", err, ok)
	}

	edit := func(r runner.Request) error {
		base := filepath.Base(r.Workdir)
		if base == "T1" {
			return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("one\ntwo modified\ndevline\nthree\n"), 0o644)
		}
		if err := os.Rename(filepath.Join(r.Workdir, "a.txt"), filepath.Join(r.Workdir, "b.txt")); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(r.Workdir, "b.txt"), []byte("one\ntwo\nthree\nrenamed\n"), 0o644)
	}
	for i := 0; i < 2; i++ {
		c.fake.Script("worker", runner.Step{Reply: `{"summary":"did it","files_changed":["a.txt"],"learnings":[]}`, Edit: edit})
	}
	for i := 0; i < 2; i++ {
		c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	}
	c.run()
	ctx := context.Background()
	defer c.tellIfFailed()
	merged := false
	waitFor(t, "a task that needs attention, or both merged", func() bool {
		statuses, err := c.eng.TaskStatuses(ctx, c.slug, c.effort)
		if err != nil {
			return false
		}
		merged = statuses["T1"] == model.StatusPassed && statuses["T2"] == model.StatusPassed
		return merged || statuses["T1"] == model.StatusNeedsAttention || statuses["T2"] == model.StatusNeedsAttention
	})
	if merged {
		// The rename went in first, and git carried T1's line into the renamed file: nothing is lost.
		ef, err := c.st.GetEffort(ctx, c.effort)
		if err != nil {
			t.Fatal(err)
		}
		if got := gitT(t, repo, "show", ef.IntegrationBranch+":b.txt"); !strings.Contains(got, "devline") || !strings.Contains(got, "renamed") {
			t.Fatalf("a line was lost: %q", got)
		}
		return
	}

	statuses, err := c.eng.TaskStatuses(ctx, c.slug, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	var droppedKey string
	for key, st := range statuses {
		if st == model.StatusNeedsAttention {
			droppedKey = key
		}
	}
	if droppedKey == "" {
		t.Fatalf("no task needs attention: %+v", statuses)
	}
	tasks, err := c.st.ListTasks(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	var task model.Task
	for _, tk := range tasks {
		if tk.Key == droppedKey {
			task = tk
		}
	}
	for _, field := range []string{task.WaitingReason, task.NeedsRepairReason} {
		if !strings.Contains(field, "a.txt") {
			t.Fatalf("reason lacks file name: %q", field)
		}
		hasDigit := false
		for _, r := range field {
			if r >= '0' && r <= '9' {
				hasDigit = true
				break
			}
		}
		if !hasDigit {
			t.Fatalf("reason lacks line numbers: %q", field)
		}
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range items {
		if it.Task == droppedKey && it.Kind == "task_halted" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("attention items for %s = %d, want 1 (total items %d)", droppedKey, n, len(items))
	}

	// The task is marked before its merge stage has ended.
	waitFor(t, "a merge stage that says what was dropped", c.droppedMerge)
}

// droppedMerge says whether some task's merge ended because lines would have been lost.
func (c *chainRun) droppedMerge() bool {
	for i := range c.tasks {
		attempts := c.attempts(i)
		if len(attempts) == 0 {
			continue
		}
		stages, _ := c.st.ListAttemptStages(context.Background(), attempts[0].ID)
		if len(stages) == 0 {
			continue
		}
		var m struct {
			Kind string `json:"kind"`
		}
		last := stages[len(stages)-1]
		if last.Role == "merge" && json.Unmarshal(last.Parsed, &m) == nil && m.Kind == "dropped" {
			return true
		}
	}
	return false
}

// stubTsc puts a no-op tsc first on PATH: preflight refuses web work when no tsc is installed, and
// a test must not depend on whether the host has TypeScript installed globally.
func stubTsc(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tsc"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
