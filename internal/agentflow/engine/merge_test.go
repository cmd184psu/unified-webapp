package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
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
	c.harness.addBackend("cpu", 1, false, false, "n1")
	c.harness.candidates("global", "", "critique", "cpu/n1")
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
	c.fake.Script("critique", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})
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
	c.harness.addBackend("cpu", 1, false, false, "n1")
	c.harness.candidates("global", "", "critique", "cpu/n1")
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"lint_mode": "off"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{
		Reply: `{"summary":"did it","files_changed":["a.go"],"learnings":[]}`,
		Edit: func(r runner.Request) error {
			return os.WriteFile(filepath.Join(r.Workdir, "a.go"), []byte(longFunc), 0o644)
		},
	})
	c.fake.Script("critique", runner.Step{Reply: `{"verdict":"pass","summary":"fine","issues":[],"repair_prompt":""}`})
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

// Regression guard for FR2/FR6: the merge executor must refuse dropped lines
// and regenerate web artifacts via npm run build before verify.
func TestMergeExecutorDroppedLinesAndBuild(t *testing.T) {
	src, err := os.ReadFile("merge.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "gitsvc.DroppedLinesError") {
		t.Fatalf("merge executor does not handle dropped lines")
	}
	if !strings.Contains(text, "npm") || !strings.Contains(text, "run") || !strings.Contains(text, "build") {
		t.Fatalf("merge executor does not run npm run build")
	}
	if !strings.Contains(text, "CommitAll") {
		t.Fatalf("merge executor does not commit regenerated artifacts")
	}
}
