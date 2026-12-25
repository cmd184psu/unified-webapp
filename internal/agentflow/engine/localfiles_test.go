package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// The checks and the worker of a project find its files that are not in git, and those never become part of the work.
func TestAWorkingCopyHasTheProjectsLocalFiles(t *testing.T) {
	c := newChainRun(t, []string{"grep -q local assets/logo.txt"}, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, FilesTouched: []string{"T1.txt"}}})
	ctx := context.Background()
	if err := os.Mkdir(filepath.Join(c.repo, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(c.repo, "assets", "logo.txt"), "local\n")
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.LocalFiles = []string{"assets"}
	if err := c.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	c.script(1, reviewPass, func(_ *testing.T, r runner.Request) error {
		if len(r.Read) != 1 || filepath.Base(r.Read[0]) != "assets" {
			return fmt.Errorf("the worker may read %q", r.Read)
		}
		_, err := os.ReadFile(filepath.Join(r.Workdir, "assets", "logo.txt"))
		return err
	})
	c.run()
	c.waitComplete()
	base, err := c.eng.loadBaseline(ctx, c.effort)
	if err != nil || len(base.Failures) != 0 {
		t.Errorf("before the work the check did not find the file: %+v, %v", base, err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	if files := gitT(t, c.repo, "ls-tree", "-r", "--name-only", ef.IntegrationBranch); strings.Contains(files, "assets") {
		t.Errorf("the local file is part of the work: %s", files)
	}
}
