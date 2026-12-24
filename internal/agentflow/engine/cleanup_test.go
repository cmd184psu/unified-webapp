package engine

import (
	"context"
	"errors"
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
	for _, fam := range []string{"claude", "openai"} {
		if err := c.st.AddFamily(ctx, "t", fam); err != nil && !errors.Is(err, store.ErrConflict) {
			t.Fatal(err)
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
	defer c.tellIfFailed()
	waitFor(c.t, "effort complete", func() bool {
		ef, err := c.st.GetEffort(context.Background(), c.effort)
		return err == nil && ef.Status == model.EffortComplete
	})
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	return ef
}

// tellIfFailed logs where every task stands when a wait ran out.
func (c *chainRun) tellIfFailed() {
	if !c.t.Failed() {
		return
	}
	ctx := context.Background()
	status, err := c.eng.TaskStatuses(ctx, c.slug, c.effort)
	if err != nil {
		c.t.Log(err)
		return
	}
	stages, _ := c.st.ListEffortStages(ctx, c.effort)
	for _, st := range stages {
		c.t.Logf("effort stage %s %s %s %s: %s", st.Role, st.PromptRef, st.State, st.Outcome, clip(st.RawOutput, 300))
	}
	tasks, _ := c.st.ListTasks(ctx, c.effort)
	for _, t := range tasks {
		c.t.Logf("%s is %s, waits on %v: %s", t.Key, status[t.Key], t.DependsOn, t.WaitingReason)
		atts, _ := c.st.ListAttempts(ctx, t.ID)
		for _, a := range atts {
			stages, _ := c.st.ListAttemptStages(ctx, a.ID)
			for _, st := range stages {
				c.t.Logf("  try %d %s %s: %s", a.N, st.Role, st.Outcome, clip(st.RawOutput, 200))
			}
		}
	}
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
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomePassed || as[0].ReviewIndependence != model.IndependenceFamily {
		t.Fatalf("attempts = %+v", as)
	}
	famMap, err := c.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fams := model.NewFamilies(famMap)
	if !fams.Has("gpu", "m1") || fams.Of("gpu", "m1") != "claude" || !fams.Has("gpu", "m2") || fams.Of("gpu", "m2") != "openai" {
		t.Fatalf("explicit labels not kept: %v", famMap)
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
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomePassed || as[0].ReviewIndependence != model.IndependenceFamily {
		t.Fatalf("attempts = %+v", as)
	}
	famMap, err := c.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fams := model.NewFamilies(famMap)
	if !fams.Has("gpu", "m1") || fams.Of("gpu", "m1") != "claude" || !fams.Has("gpu", "m2") || fams.Of("gpu", "m2") != "openai" {
		t.Fatalf("explicit labels not kept: %v", famMap)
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
	if as := c.attempts(0); len(as) != 1 || as[0].Outcome != model.OutcomePassed || as[0].ReviewIndependence != model.IndependenceFamily {
		t.Fatalf("attempts = %+v", as)
	}
	famMap, err := c.st.LoadFamilies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fams := model.NewFamilies(famMap)
	if !fams.Has("gpu", "m1") || fams.Of("gpu", "m1") != "claude" {
		t.Fatalf("explicit label for m1 not kept: %v", famMap)
	}
	if !fams.Has("gpu", "m2") || fams.Of("gpu", "m2") != "openai" {
		t.Fatalf("explicit label for m2 not kept: %v", famMap)
	}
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
	for _, fam := range []string{"claude", "openai"} {
		if err := c.st.AddFamily(context.Background(), "t", fam); err != nil && !errors.Is(err, store.ErrConflict) {
			t.Fatal(err)
		}
	}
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
	for _, fam := range []string{"claude", "openai"} {
		if err := c.st.AddFamily(context.Background(), "t", fam); err != nil && !errors.Is(err, store.ErrConflict) {
			t.Fatal(err)
		}
	}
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

// TestCleanupFamiliesResolveLabels proves the resolver keeps explicit labels and
// falls back to the model name for unlabeled models (FR3/FR4).
func TestCleanupFamiliesResolveLabels(t *testing.T) {
	fams := model.NewFamilies(map[string]map[string]string{
		"gpu": {"m1": "claude", "m2": "openai"},
	})
	if !fams.Has("gpu", "m1") {
		t.Fatal("m1 should carry an explicit label")
	}
	if got := fams.Of("gpu", "m1"); got != "claude" {
		t.Fatalf("m1 = %q, want claude", got)
	}
	if got := fams.Of("gpu", "m2"); got != "openai" {
		t.Fatalf("m2 = %q, want openai", got)
	}
	if fams.Has("gpu", "m3") {
		t.Fatal("m3 should be unlabeled")
	}
	if got := fams.Of("gpu", "m3"); got != "m3" {
		t.Fatalf("m3 = %q, want m3", got)
	}
	if got := fams.Of("gpu", "m3"); got != "m3" {
		t.Fatalf("m3 = %q, want m3", got)
	}
	if !fams.SameFamily("gpu", "m1", "gpu", "m1") {
		t.Fatal("same pair should resolve to the same family")
	}
	if fams.SameFamily("gpu", "m1", "gpu", "m2") {
		t.Fatal("distinct labels should resolve to different families")
	}
	if fams.MayReview("gpu", "m1", "gpu", "m1") {
		t.Fatal("a model must not review itself")
	}
	if !fams.MayReview("gpu", "m1", "gpu", "m2") {
		t.Fatal("distinct families may review")
	}
	if got := fams.ReviewIndependence("gpu", "m1", "gpu", "m2"); got != model.IndependenceFamily {
		t.Fatalf("independence = %q, want %s", got, model.IndependenceFamily)
	}
	if got := fams.ReviewIndependence("gpu", "m1", "gpu", "m1"); got != model.IndependenceSameModel {
		t.Fatalf("independence = %q, want %s", got, model.IndependenceSameModel)
	}
}

// TestCleanupReviewerPickSkipsSameFamily proves reviewer selection goes through
// Families.Of: two models sharing one explicit label (same family, different
// names) are both skipped in favour of a distinct-family candidate, the
// author's own pair is excluded, and explicit labels are kept.
func TestCleanupReviewerPickSkipsSameFamily(t *testing.T) {
	cands := []store.Candidate{
		{Backend: "gpu", Model: "m1"},
		{Backend: "gpu", Model: "m2"},
		{Backend: "gpu", Model: "m3"},
	}
	fams := model.NewFamilies(map[string]map[string]string{
		"gpu": {"m1": "claude", "m2": "claude", "m3": "openai"},
	})
	got, err := chooseReviewer(fams, cands, "m1", "claude", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "m3" {
		t.Fatalf("chose %s, want m3 (distinct family)", got.Model)
	}
	// Self is excluded even when a distinct-family candidate is present.
	gotSelf, err := chooseReviewer(fams, []store.Candidate{{Backend: "gpu", Model: "m1"}, {Backend: "gpu", Model: "m3"}}, "m1", "claude", false)
	if err != nil {
		t.Fatal(err)
	}
	if gotSelf.Model != "m3" {
		t.Fatalf("self case: chose %s, want m3", gotSelf.Model)
	}
	if !fams.SameFamily("gpu", "m1", "gpu", "m2") {
		t.Fatal("m1 and m2 should share a family")
	}
	if fams.MayReview("gpu", "m1", "gpu", "m2") {
		t.Fatal("same-family candidate may not review")
	}
	if !fams.MayReview("gpu", "m1", "gpu", "m3") {
		t.Fatal("distinct-family candidate may review")
	}
	if _, err := chooseReviewer(fams, []store.Candidate{{Backend: "gpu", Model: "m1"}}, "m1", "claude", false); err == nil || !strings.Contains(err.Error(), "no independent reviewer") {
		t.Fatalf("self-only pool should be rejected: %v", err)
	}
	if c, err := chooseReviewer(fams, []store.Candidate{{Backend: "gpu", Model: "m1"}}, "m1", "claude", true); err != nil || c.Model != "m1" {
		t.Fatalf("override self: %+v %v", c, err)
	}
	got2, err := chooseReviewer(model.Families{}, []store.Candidate{{Backend: "gpu", Model: "m2"}, {Backend: "gpu", Model: "m3"}}, "m1", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Model != "m2" {
		t.Fatalf("unlabeled chose %s, want m2", got2.Model)
	}
	if got := fams.Of("gpu", "m1"); got != "claude" {
		t.Fatalf("explicit label not kept: %s", got)
	}
	if got := fams.Of("gpu", "m2"); got != "claude" {
		t.Fatalf("explicit label not kept: %s", got)
	}
	if !fams.Has("gpu", "m1") || !fams.Has("gpu", "m2") {
		t.Fatal("explicit labels should be present")
	}
}

// TestCleanupLabelCleanupModelsKeepLabels checks the helper's labels survive
// resolution through Families.Of, including same-family and self cases for the
// cleanup reviewer pick.
func TestCleanupLabelCleanupModelsKeepLabels(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.labelCleanupModels(t)
	b, err := c.st.GetBackend(context.Background(), "gpu")
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]map[string]string{"gpu": {}}
	for _, m := range b.Models {
		labels["gpu"][m.Model] = m.Family
	}
	fams := model.NewFamilies(labels)
	// explicit labels are kept
	if got := fams.Of("gpu", "m1"); got != "claude" {
		t.Fatalf("m1 = %q, want claude", got)
	}
	if got := fams.Of("gpu", "m2"); got != "openai" {
		t.Fatalf("m2 = %q, want openai", got)
	}
	if !fams.Has("gpu", "m1") || !fams.Has("gpu", "m2") {
		t.Fatal("explicit labels should be present")
	}
	// distinct labels resolve to different families
	if fams.SameFamily("gpu", "m1", "gpu", "m2") {
		t.Fatal("m1 and m2 should resolve to different families")
	}
	// a model may not review itself
	if fams.MayReview("gpu", "m1", "gpu", "m1") {
		t.Fatal("a model must not review itself")
	}
	// distinct families may review
	if !fams.MayReview("gpu", "m1", "gpu", "m2") {
		t.Fatal("distinct families may review")
	}
	// independence badge uses the resolver
	if got := fams.ReviewIndependence("gpu", "m1", "gpu", "m2"); got != model.IndependenceFamily {
		t.Fatalf("independence = %q, want %s", got, model.IndependenceFamily)
	}
	// unlabeled model resolves to its own name
	if got := fams.Of("gpu", "m3"); got != "m3" {
		t.Fatalf("unlabeled m3 = %q, want m3", got)
	}
	if fams.Has("gpu", "m3") {
		t.Fatal("m3 should be unlabeled")
	}
}
