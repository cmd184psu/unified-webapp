package engine

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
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
