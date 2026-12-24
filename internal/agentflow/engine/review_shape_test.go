package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const seatReviewRepair = `{"summary":"gui unreachable","verdict":"repair","repair_prompt":"attach the workspace",
"issues":[{"description":"Open terminal shows nothing","file":"web/agentflow/js/seatspage.ts","line":359,"severity":"blocker"}]}`

func TestSeatReviewAnswerBecomesGapsForAnAcceptanceStage(t *testing.T) {
	raw, outcome, err := parseAcceptance(seatReviewRepair)
	if err != nil || outcome != OutcomePass {
		t.Fatalf("parseAcceptance = %v, %q", err, outcome)
	}
	out, err := schema.Parse[schema.AcceptanceOut](raw)
	if err != nil || out.Verdict != "gaps" || len(out.Gaps) != 1 {
		t.Fatalf("out = %+v, %v", out, err)
	}
	gap := out.Gaps[0]
	if gap.Evidence != "web/agentflow/js/seatspage.ts:359" || gap.Fix != "attach the workspace" || !strings.Contains(gap.Problem, "Open terminal") {
		t.Fatalf("gap = %+v", gap)
	}
}

func TestSeatReviewPassStaysAPassAndGarbageStaysAnError(t *testing.T) {
	raw, _, err := parseAcceptance(`{"summary":"fine","verdict":"pass","issues":[]}`)
	if out, perr := schema.Parse[schema.AcceptanceOut](raw); err != nil || perr != nil || out.Verdict != "pass" {
		t.Fatalf("pass = %+v, %v, %v", out, err, perr)
	}
	if _, _, err := parseAcceptance(`{"verdict":"maybe","issues":[]}`); err == nil {
		t.Fatal("an unknown verdict must stay an error")
	}
}

func TestAnUnparseableSeatReviewIsReadAgain(t *testing.T) {
	st := model.Stage{State: model.StageDone, Outcome: OutcomeInfraUnparseable, RawOutput: seatReviewRepair}
	got := reparsedReview(st)
	out, err := schema.Parse[schema.AcceptanceOut](got.Parsed)
	if got.Outcome != OutcomePass || err != nil || out.Verdict != "gaps" {
		t.Fatalf("reparsed = %q %+v %v", got.Outcome, out, err)
	}
	st.RawOutput = "no json here"
	if reparsedReview(st).Outcome != OutcomeInfraUnparseable {
		t.Fatal("an answer that is not a review must stay unparseable")
	}
}

// FR2: a reviewer prompt for a size-outlier task carries the size outlier
// figure and asks what could be deleted.
func TestReviewerPromptCarriesSizeOutlierFigure(t *testing.T) {
	h := newHarness(t)
	repo := sizeOutlierBase(t, h)
	ctx := context.Background()
	if _, err := h.st.GetBackend(ctx, "alpha"); err != nil {
		h.mustAdd("alpha", 1)
		h.mustResume()
	}
	slug := "sizetest"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{
		{Key: "T1", Phase: "P", Title: "small one", Prompt: strings.Repeat("x\n", 10), Acceptance: []string{"ok"}, FilesTouched: []string{"a.txt"}},
		{Key: "T2", Phase: "P", Title: "small two", Prompt: strings.Repeat("y\n", 10), Acceptance: []string{"ok"}, FilesTouched: []string{"b.txt"}},
		{Key: "T3", Phase: "P", Title: "huge", Prompt: strings.Repeat("z\n", 200), Acceptance: []string{"ok"}, FilesTouched: []string{"c.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := h.st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	var huge model.Task
	for _, tk := range tasks {
		switch tk.Key {
		case "T1":
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("x\n", 10))
		case "T2":
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("y\n", 10))
		case "T3":
			huge = tk
			taskDiffWorktree(t, h, repo, tk, strings.Repeat("z\n", 200))
		}
	}
	atts, err := h.st.ListAttempts(ctx, huge.ID)
	if err != nil || len(atts) == 0 {
		t.Fatalf("attempts = %v, %v", atts, err)
	}
	att := atts[len(atts)-1]
	sg, err := h.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "reviewer", Backend: "alpha", Model: "m1", QueueHash: q.Hash})
	if err != nil {
		t.Fatal(err)
	}
	st, err := h.st.GetStage(ctx, sg.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.eng.buildPrompt(ctx, st, slug)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"size outlier", "200", "What could be deleted?"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reviewer prompt lacks %q:\n%s", want, got)
		}
	}
}
