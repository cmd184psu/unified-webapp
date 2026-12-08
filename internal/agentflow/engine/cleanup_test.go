package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// labelCleanupModels gives the default gpu models distinct family labels so the
// cleanup panel counts them through the resolver rather than the name table.
func (c *chainRun) labelCleanupModels(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	b, err := c.st.GetBackend(ctx, "gpu")
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Models {
		switch b.Models[i].Model {
		case "m1":
			b.Models[i].Family = "claude"
		case "m2":
			b.Models[i].Family = "openai"
		}
	}
	if err := c.st.UpdateBackend(ctx, "t", b); err != nil {
		t.Fatal(err)
	}
}

// enableCleanup switches the project's cleanup stage on (AT11).
func (c *chainRun) enableCleanup() {
	c.t.Helper()
	ctx := context.Background()
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		c.t.Fatal(err)
	}
	p.CleanupEnabled = true
	if err := c.st.UpdateProject(ctx, "t", p); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chainRun) waitComplete() model.Effort {
	c.t.Helper()
	waitFor(c.t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	return ef
}

func roles(t *testing.T, c *chainRun) string {
	t.Helper()
	stages, err := c.st.ListAttemptStages(context.Background(), c.attempts(0)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var rs []string
	for _, st := range stages {
		rs = append(rs, st.Role)
	}
	return strings.Join(rs, ",")
}

// AC-AT11: a cleanup that breaks verify is rolled back to the pre-cleanup
// checkpoint, and the merged content equals the reviewed content.
func TestAT11_CleanupBreakingVerifyIsRolledBack(t *testing.T) {
	c := newChainRun(t, []string{"sh check.sh"}, chainDefs()[:1])
	c.labelCleanupModels(t)
	c.enableCleanup()
	c.script(1, reviewPass, nil)
	c.fake.Script("cleanup", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		// Makes check.sh fail (a new failure against the baseline) and rewrites
		// the reviewed file.
		for _, f := range []string{"a.txt", "b.txt"} {
			if err := os.WriteFile(filepath.Join(r.Workdir, f), []byte("x\n"), 0o644); err != nil {
				return err
			}
		}
		return os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte("broken by cleanup\n"), 0o644)
	}})
	c.run()
	ef := c.waitComplete()

	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":T1.txt"); got != "work of T1" {
		t.Fatalf("merged T1.txt = %q, want the reviewed content", got)
	}
	files := gitT(t, c.repo, "ls-tree", "-r", "--name-only", ef.IntegrationBranch)
	if strings.Contains(files, "a.txt") || strings.Contains(files, "b.txt") {
		t.Fatalf("cleanup leftovers were merged:\n%s", files)
	}
	if got := roles(t, c); got != "worker,verify,reviewer,cleanup,verify,merge" {
		t.Fatalf("stage chain = %s", got)
	}
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomePassed {
		t.Fatalf("attempts = %+v", as)
	}
	logs, err := c.st.ListProgress(context.Background(), c.tasks[0].ID, 50)
	if err != nil || !strings.Contains(strings.Join(logs, "\n"), "cleanup rolled back") {
		t.Fatalf("progress = %v (%v)", logs, err)
	}
}

// AT11: a cleanup that keeps verify green is merged.
func TestAT11_GoodCleanupIsMerged(t *testing.T) {
	c := newChainRun(t, []string{"sh check.sh"}, chainDefs()[:1])
	c.labelCleanupModels(t)
	c.enableCleanup()
	c.script(1, reviewPass, nil)
	c.fake.Script("cleanup", runner.Step{Reply: workerOK, Edit: func(r runner.Request) error {
		return os.WriteFile(filepath.Join(r.Workdir, "T1.txt"), []byte("tidied\n"), 0o644)
	}})
	c.run()
	ef := c.waitComplete()

	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":T1.txt"); got != "tidied" {
		t.Fatalf("merged T1.txt = %q, want the cleaned content", got)
	}
	if got := roles(t, c); got != "worker,verify,reviewer,cleanup,verify,merge" {
		t.Fatalf("stage chain = %s", got)
	}
	// The cleanup agent gets the cleanup prompt and is not a worker call.
	if calls := c.fake.CallsFor("cleanup"); len(calls) != 1 || !strings.Contains(calls[0].Prompt, "# Cleanup") {
		t.Fatalf("cleanup calls = %+v", calls)
	}
}

// AT11: with cleanup disabled (the default) the chain is unchanged.
func TestAT11_DisabledByDefault(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.labelCleanupModels(t)
	c.script(1, reviewPass, nil)
	c.run()
	c.waitComplete()
	if got := roles(t, c); got != "worker,verify,reviewer,merge" {
		t.Fatalf("stage chain = %s", got)
	}
}

// FR7: when a risky task's review panel widens, the added reviewer comes from a
// family that has not yet reviewed the task. Two candidates share one labeled
// family (claude) and a third is a different labeled family (openai); the engine
// picks the distinct-family candidate first (level 0 beats level 1/2). After that
// candidate passes, the same-family candidates are skipped by the reviewer-family
// set and the next pick is the other distinct-family candidate (if available) or
// the engine waits.
func TestFR7_RiskyPanelWideningSkipsReviewedFamily(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	c.addBackend("gpu2", 3, false, false, "m3", "m4", "m5")
	c.candidates("global", "", "worker", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu2/m3", "gpu2/m4", "gpu2/m5")
	if err := c.st.UpdateBackend(context.Background(), "t", store.Backend{
		Name:    "gpu2",
		Host:    "http://127.0.0.1:11434",
		APIType: "ollama",
		Slots:   3,
		Models: []store.BackendModel{
			{Model: "m3", Family: "claude"},
			{Model: "m4", Family: "claude"},
			{Model: "m5", Family: "openai"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	// First reviewer pass is m3 (claude). The widening pick must skip the whole
	// claude family (m3 and m4) and come from openai (m5).
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "m5:pass,m4:pass" {
		t.Fatalf("reviewer stages = %s, want m5 (openai) then m4 (claude), different families, both passing", got)
	}
}

// FR7: when a risky task's review panel widens and the pool has an eligible
// family that has not reviewed yet, the widening pick is from that family — not
// from the worker's own family when another family is available. Two reviewer
// candidates share the worker's family; the first one passes; the second pick is
// the distinct-family candidate (the worker's own model is excluded, H2).
func TestFR7_RiskyPanelWideningMayUseWorkerFamily(t *testing.T) {
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "first", Prompt: "do", Acceptance: []string{"ok"}, Risk: model.RiskRisky}}
	c := newChainRun(t, nil, defs)
	c.addBackend("gpu2", 3, false, false, "claude-sonnet", "claude-opus", "gpt-6")
	c.candidates("global", "", "worker", "gpu2/claude-sonnet")
	c.candidates("global", "", "reviewer", "gpu2/claude-sonnet", "gpu2/claude-opus", "gpu2/gpt-6")
	if err := c.st.UpdateBackend(context.Background(), "t", store.Backend{
		Name:    "gpu2",
		Host:    "http://127.0.0.1:11434",
		APIType: "ollama",
		Slots:   3,
		Models: []store.BackendModel{
			{Model: "claude-sonnet", Family: "claude"},
			{Model: "claude-opus", Family: "claude"},
			{Model: "gpt-6", Family: "openai"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"risky_review_panel": "2"}); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	// The engine picks the distinct-family candidate (gpt-6, openai) first
	// (level 0 beats the worker's-family candidates at level 1). After gpt-6
	// passes, the worker's family (claude) has not reviewed yet, so claude-opus
	// is eligible and is picked as the second reviewer; the worker's own model
	// (claude-sonnet) is excluded, but the worker's family is not (H2).
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "gpt-6:pass,claude-opus:pass" {
		t.Fatalf("reviewer stages = %s, want gpt-6 then claude-opus (worker's family, which had not reviewed yet)", got)
	}
}
