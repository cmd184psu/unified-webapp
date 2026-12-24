package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// T2, T9: a worker's extra files are taken out before the checks run, so what was checked is what is
// committed. The worker is told which files, and that it can ask for one by name.
func TestOnlyTheFilesATaskNamesAreCheckedAndCommitted(t *testing.T) {
	c := newChainRun(t, []string{"test ! -e scratch.txt", "test -s a.txt"}, []model.TaskDef{
		{Key: "T1", Title: "one", Prompt: "p", Acceptance: []string{"a.txt has text"}, FilesTouched: []string{"a.txt"}},
	})
	first := runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "scratch.txt"), []byte("notes\n"), 0o644)
	}}
	second := runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		if err := os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("work\n"), 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(r.Workdir, "scratch.txt"), []byte("notes\n"), 0o644)
	}}
	c.fake.Script("worker", first, second)
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	if files := gitT(t, c.repo, "ls-tree", "-r", "--name-only", c.waitComplete().IntegrationBranch); strings.Contains(files, "scratch.txt") || !strings.Contains(files, "a.txt") {
		t.Errorf("the effort branch holds:\n%s", files)
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "took out scratch.txt") || !strings.Contains(calls[1].Prompt, "needs_files") {
		t.Errorf("worker calls = %d, want the second told about scratch.txt", len(calls))
	}
}
