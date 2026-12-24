package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func writePage(r runner.Request) error {
	if err := os.MkdirAll(filepath.Join(r.Workdir, "web"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Workdir, "web", "index.html"), []byte("<!doctype html>\n<title>Hello</title>\n"), 0o644)
}

// A folder called web says nothing about npm: only a package.json that has the scripts does.
func TestAPlainWebPageNeedsNoNpmScripts(t *testing.T) {
	c := newChainRun(t, nil, []model.TaskDef{{
		Key: "T1", Title: "page", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"web/index.html"},
	}})
	c.fake.Script("worker", runner.Step{Reply: `{"summary":"did it","files_changed":["web/index.html"],"learnings":[]}`, Edit: writePage})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
}

func TestWebChecksAreTheScriptsTheProjectHas(t *testing.T) {
	dir := t.TempDir()
	if got := webChecks(dir); len(got) != 0 {
		t.Errorf("no package.json: %v", got)
	}
	writeFileMkdir(t, filepath.Join(dir, "package.json"), `{"scripts":{"typecheck":"tsc","build":"x"}}`)
	got := webChecks(dir)
	if len(got) != 1 || got[0].String() != "npm run typecheck" {
		t.Errorf("only typecheck: %v", got)
	}
}
