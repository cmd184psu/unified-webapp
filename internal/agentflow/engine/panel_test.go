package engine

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// panelStage is a reviewer stage of a panel member with a parsed verdict.
func panelStage(t *testing.T, modelName, outcome, reply string) model.Stage {
	t.Helper()
	st := model.Stage{Role: "reviewer", Model: modelName, Outcome: outcome}
	if reply != "" {
		if !json.Valid([]byte(reply)) {
			t.Fatalf("reply is not JSON: %s", reply)
		}
		st.Parsed = json.RawMessage(reply)
	}
	return st
}

const reviewDissent = `{"verdict":"repair","summary":"the handle leaks","issues":[{"description":"the frobnicator leaks its handle","severity":"major","file":"a.go","line":12}],"repair_prompt":"close the handle in a.go"}`

// A risky task passes only when every panel seat passed; one dissent is enough.
func TestPanelUnanimousNeedsEverySeat(t *testing.T) {
	passA := panelStage(t, "claude-sonnet-5", OutcomePass, reviewPass)
	passB := panelStage(t, "qwen3-coder", OutcomePass, reviewPass)
	dissent := panelStage(t, "qwen3-coder", OutcomeRepair, reviewDissent)

	if ok, why := panelUnanimous([]model.Stage{passA, passB}, 2); !ok {
		t.Fatalf("PASS+PASS = not unanimous: %s", why)
	}
	if ok, why := panelUnanimous([]model.Stage{passA, dissent}, 2); ok {
		t.Fatalf("PASS+CHANGES-REQUESTED passed as unanimous")
	} else if !strings.Contains(why, "qwen") || !strings.Contains(why, OutcomeRepair) {
		t.Fatalf("reason %q does not name the dissenting seat", why)
	}
	// A single reviewer is the normal path and stays sufficient on its own.
	if ok, why := panelUnanimous([]model.Stage{passA}, 1); !ok {
		t.Fatalf("one reviewer at width 1 = not unanimous: %s", why)
	}
	// A risky task whose second family never passed is not unanimous either.
	if ok, why := panelUnanimous([]model.Stage{passA}, 2); ok || !strings.Contains(why, "family") {
		t.Fatalf("one family at width 2 = %v (%s), want a rework", ok, why)
	}
}

// A reviewer that ended without a verdict (a timeout, an unreadable reply) is
// never a pass, and a seat is judged by its latest stage: a replacement that
// passed covers the seat.
func TestPanelUnanimousCountsTheSeatsLatestStage(t *testing.T) {
	passA := panelStage(t, "claude-sonnet-5", OutcomePass, reviewPass)
	passB := panelStage(t, "qwen3-coder", OutcomePass, reviewPass)
	timedOut := panelStage(t, "qwen3-coder", OutcomeInfraTimeout, "")
	if ok, why := panelUnanimous([]model.Stage{passA, timedOut}, 2); ok {
		t.Fatalf("a timed-out seat passed the panel")
	} else if !strings.Contains(why, OutcomeInfraTimeout) {
		t.Fatalf("reason %q does not name the outcome", why)
	}
	if ok, why := panelUnanimous([]model.Stage{passA, timedOut, passB}, 2); !ok {
		t.Fatalf("the replaced seat should pass: %s", why)
	}
}

// The rework prompt gets one merged list, family-labelled and ordered by family.
func TestPanelFindingsMergeInFamilyOrder(t *testing.T) {
	pass := panelStage(t, "claude-sonnet-5", OutcomePass, `{"verdict":"pass","summary":"looks right","issues":[]}`)
	dissent := panelStage(t, "qwen3-coder", OutcomeRepair, reviewDissent)
	silent := panelStage(t, "gpt-5", OutcomeInfraTimeout, "")
	var b strings.Builder
	writePanelFindings(&b, []model.Stage{dissent, silent, pass})
	text := b.String()

	// claude < openai < qwen, whatever order the stages arrived in.
	ci, gi, qi := strings.Index(text, "[claude-sonnet-5]"), strings.Index(text, "[gpt-5]"), strings.Index(text, "[qwen3-coder]")
	if ci < 0 || gi < 0 || qi < 0 || !(ci < gi && gi < qi) {
		t.Fatalf("members are not in family order:\n%s", text)
	}
	for _, want := range []string{"PASS: looks right", "CHANGES-REQUESTED: the handle leaks",
		"the frobnicator leaks its handle (a.go:12)", "no verdict from this reviewer", "close the handle in a.go"} {
		if !strings.Contains(text, want) {
			t.Fatalf("merged findings lack %q:\n%s", want, text)
		}
	}
	var again strings.Builder
	writePanelFindings(&again, []model.Stage{pass, silent, dissent})
	if again.String() != text {
		t.Fatalf("two runs produced different prompts")
	}
}

// riskyDefs is one risky task with the fields the queue validates.
func riskyDefs() []model.TaskDef {
	defs := chainDefs()[:1]
	defs[0].Risk = model.RiskRisky
	defs[0].RiskReason = "hand-set for the test"
	return defs
}

// panelRun wires a risky task to two reviewer families.
func panelRun(t *testing.T) *chainRun {
	t.Helper()
	c := newChainRun(t, nil, riskyDefs())
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	c.setLimits(map[string]string{"risky_review_panel": "2"})
	return c
}

// PASS+PASS is the only way a risky task merges.
func TestRiskyPanelPassesOnTwoAgreeingReviewers(t *testing.T) {
	c := panelRun(t)
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
	if got := strings.Join(c.reviewerStages(), ","); got != "m2:pass,m4:pass" {
		t.Fatalf("reviewer stages = %s, want both families passing", got)
	}
}

// PASS+CHANGES reworks, and the repair prompt carries both members' verdicts,
// family-labelled, in one list.
func TestRiskyPanelDissentMergesTheFindings(t *testing.T) {
	c := panelRun(t)
	for i := 0; i < 2; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	}
	c.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},    // m2 passes
		runner.Step{Reply: reviewDissent}, // m4 asks for changes: rework
		runner.Step{Reply: reviewPass},    // attempt 2: m2
		runner.Step{Reply: reviewPass})    // attempt 2: m4
	c.run()
	waitFor(t, "second attempt opened", func() bool { return len(c.attempts(0)) >= 2 })
	as := c.attempts(0)
	if as[0].Outcome == model.OutcomePassed {
		t.Fatalf("attempt 1 passed despite a dissenting panel member")
	}
	// Read the prompt attempt 2 gets while its base commit still exists (a
	// merge removes it).
	prompt, err := c.eng.WorkerContext(context.Background(), c.slug, as[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Review panel: every verdict and finding",
		"[m2] PASS: fine", "[m4] CHANGES-REQUESTED: the handle leaks",
		"the frobnicator leaks its handle (a.go:12)", "[m2] PASS", "[m4]"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("repair prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "Review panel: every verdict and finding") != 1 {
		t.Fatalf("the panel's findings are not one merged list:\n%s", prompt)
	}
	// The single-reviewer format of a normal task is a different section.
	if strings.Contains(prompt, "### Reviewer issues") {
		t.Fatalf("a panel still produced per-reviewer sections:\n%s", prompt)
	}
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass}, runner.Step{Reply: reviewPass})
	waitFor(t, "rework passed", func() bool { return c.taskStatus() == model.StatusPassed })
}

// A risky task's reviewer that never answered sends the work back instead of
// being quietly retried while the other member's pass stands.
func TestRiskyReviewerTimeoutReworks(t *testing.T) {
	c := panelRun(t)
	for i := 0; i < 2; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	}
	c.fake.Script("reviewer",
		runner.Step{Reply: reviewPass},                                        // m2 passes
		runner.Step{ErrClass: runner.ErrTimeout, Err: os.ErrDeadlineExceeded}, // m4 never answers
		runner.Step{Reply: reviewPass},
		runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "second attempt opened", func() bool { return len(c.attempts(0)) >= 2 })
	as := c.attempts(0)
	if as[0].Outcome == model.OutcomePassed {
		t.Fatalf("attempt 1 passed although a panel member timed out")
	}
	if as[0].Outcome != model.OutcomeFailed {
		t.Fatalf("attempt 1 outcome = %s, want a failed attempt (rework)", as[0].Outcome)
	}
	ss, err := c.st.ListAttemptStages(context.Background(), as[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var last model.Stage
	for _, st := range ss {
		if st.Role == "reviewer" {
			last = st
		}
	}
	if last.Outcome != OutcomeInfraTimeout {
		t.Fatalf("last reviewer stage = %s, want the timeout", last.Outcome)
	}
	waitFor(t, "rework passed", func() bool { return c.taskStatus() == model.StatusPassed })
}

// A normal task with one reviewer is unaffected: its prompt keeps the
// single-reviewer sections.
func TestNormalSingleReviewerUnaffected(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	for i := 0; i < 2; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
	}
	c.fake.Script("reviewer",
		runner.Step{Reply: reviewDissent},
		runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "second attempt opened", func() bool { return len(c.attempts(0)) >= 2 })
	prompt, err := c.eng.WorkerContext(context.Background(), c.slug, c.attempts(0)[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "### Reviewer issues") || strings.Contains(prompt, "Review panel:") {
		t.Fatalf("a single reviewer's prompt changed:\n%s", prompt)
	}
}
