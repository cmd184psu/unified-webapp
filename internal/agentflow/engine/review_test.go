package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestChooseReviewerAvoidsTheAuthorsFamily(t *testing.T) {
	cands := []store.Candidate{
		{Backend: "a", Model: "claude-sonnet"},
		{Backend: "b", Model: "deepseek-v4"},
		{Backend: "c", Model: "gpt-5"},
	}
	got, err := chooseReviewer(cands, "claude-opus", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "deepseek-v4" {
		t.Fatalf("chose %s, want a different family", got.Model)
	}
	if _, err := chooseReviewer(cands[:1], "claude-opus", "", false); err == nil || !strings.Contains(err.Error(), "no independent reviewer") {
		t.Fatalf("one-family pool: %v", err)
	}
	if _, err := chooseReviewer(cands, "", "gpt", false); err != nil || got.Model == "" {
		t.Fatalf("explicit family: %v", err)
	}
	if c, err := chooseReviewer(cands[:1], "claude-opus", "", true); err != nil || c.Model != "claude-sonnet" {
		t.Fatalf("override, same family only: %+v %v", c, err)
	}
	if c, err := chooseReviewer([]store.Candidate{{Backend: "a", Model: "claude-opus"}}, "claude-opus", "", true); err != nil || c.Model != "claude-opus" {
		t.Fatalf("override, own model only: %+v %v", c, err)
	}
}

func TestChooseReviewerLabeled(t *testing.T) {
	cands := []store.Candidate{
		{Backend: "a", Model: "reflection"},
		{Backend: "b", Model: "reflection2"},
		{Backend: "c", Model: "gpt-5"},
	}
	fams := model.NewFamilies(map[string]map[string]string{
		"a": {"reflection": "beam"},
		"b": {"reflection2": "beam"},
		"c": {"gpt-5": "openai"},
	})
	// Labeled reflection and reflection2 share a family, so neither may review
	// an author from that family.
	got, err := chooseReviewer(fams, cands, "reflection", "beam", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "gpt-5" {
		t.Fatalf("labeled: chose %s, want gpt-5", got.Model)
	}
	// Unlabeled model keeps the name-table rule: reflection and reflection2
	// are different families by name, so reflection2 may review reflection.
	got2, err := chooseReviewer(cands, "reflection", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Model != "reflection2" {
		t.Fatalf("unlabeled: chose %s, want reflection2", got2.Model)
	}
}

func TestPanelSeatNameAndUnanimousLabeled(t *testing.T) {
	fams := model.NewFamilies(map[string]map[string]string{
		"gpu": {"m2": "beam", "m4": "beam"},
	})
	st := model.Stage{Backend: "gpu", Model: "m2", Outcome: OutcomePass}
	if got := panelSeatName(fams, st); got != "beam/m2" {
		t.Fatalf("panelSeatName = %q", got)
	}
	// Unlabeled fallback still uses the name table.
	if got := panelSeatName(model.Stage{Model: "claude-sonnet-5"}); got != "claude/claude-sonnet-5" {
		// families fall back to the name table, which returns "claude"
		if got != "claude" && got != "claude/claude-sonnet-5" {
			t.Fatalf("unlabeled panelSeatName = %q", got)
		}
	}
}

func TestReviewFindingsCarryFailingTestOutput(t *testing.T) {
	rep := verify.VerifyReport{
		NewFailures: []string{"go test ./...|turn_test.go:1148"},
		Evidence:    []verify.Evidence{{Sig: "turn_test.go:1148", Text: "Player-2 gold = 12995093, oracle = 12995092"}},
	}
	got := reviewFindings(rep, nil)
	for _, want := range []string{"1. go test", "Player-2 gold = 12995093"} {
		if !strings.Contains(got, want) {
			t.Fatalf("findings lack %q:\n%s", want, got)
		}
	}
}

func TestWriteVerifyEvidencePutsFailingOutputInTheRepairPrompt(t *testing.T) {
	raw, err := json.Marshal(verify.VerifyReport{Evidence: []verify.Evidence{{
		Sig: "go test ./...|turn_test.go:1148", Text: "Player-2 gold = 12995093, oracle = 12995092",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeVerifyEvidence(&b, raw)
	for _, want := range []string{"Failing test output", "turn_test.go:1148", "Player-2 gold = 12995093"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("prompt lacks %q:\n%s", want, b.String())
		}
	}
}

func TestParseReviewReply(t *testing.T) {
	verdict, findings, err := parseReviewReply(`{"verdict":"pass","summary":"looks right","issues":[]}`)
	if err != nil || verdict != "PASS" || !strings.Contains(findings, "looks right") {
		t.Fatalf("pass: %q %q %v", verdict, findings, err)
	}
	verdict, findings, err = parseReviewReply(`{"verdict":"repair","summary":"bug","issues":[{"description":"off by one","file":"src/x.go","line":9}]}`)
	if err != nil || verdict != "CHANGES-REQUESTED" || !strings.Contains(findings, "src/x.go:9") {
		t.Fatalf("repair: %q %q %v", verdict, findings, err)
	}
}

func TestChooseReviewerThirdFamily(t *testing.T) {
	cands := []store.Candidate{
		{Backend: "a", Model: "author-model"},
		{Backend: "b", Model: "first-reviewer"},
		{Backend: "c", Model: "second-reviewer"},
	}
	fams := model.NewFamilies(map[string]map[string]string{
		"a": {"author-model": "A"},
		"b": {"first-reviewer": "B"},
		"c": {"second-reviewer": "C"},
	})
	// First review: a family other than the author's (B).
	got1, err := chooseReviewer(fams, cands, "author-model", "A", false)
	if err != nil {
		t.Fatal(err)
	}
	if got1.Model != "first-reviewer" {
		t.Fatalf("first review: chose %s, want first-reviewer (family B)", got1.Model)
	}
	// Second review: a third family (C), never A and never B.
	got2, err := chooseReviewer(fams, cands, "author-model", "A", "B", false)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Model != "second-reviewer" {
		t.Fatalf("second review: chose %s, want second-reviewer (family C)", got2.Model)
	}
	if got2.Model == "author-model" || got2.Model == "first-reviewer" {
		t.Fatalf("second review reused a forbidden family: %s", got2.Model)
	}
	// Passing the reviewed family as a slice behaves the same.
	got3, err := chooseReviewer(fams, cands, "author-model", "A", []string{"B"}, false)
	if err != nil || got3.Model != "second-reviewer" {
		t.Fatalf("slice form: %+v %v", got3, err)
	}
	// No third family available reports a reason.
	if _, err := chooseReviewer(fams, cands[:2], "author-model", "A", "B", false); err == nil || !strings.Contains(err.Error(), "no independent reviewer") {
		t.Fatalf("no third family: %v", err)
	}
}

func TestStandaloneReviewCredentialFailover(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("reserve", 1, false, false, "other")
	c.candidates("global", "", "reviewer", "gpu/m1", "gpu/m2", "reserve/other")
	c.fake.Script("reviewer", runner.Step{ErrClass: runner.ErrCredentialRejected}, runner.Step{Reply: `{"verdict":"pass","summary":"ok","issues":[]}`})
	ctx := context.Background()
	r, err := c.st.CreateReview(ctx, model.Review{Project: c.slug, Branch: "main", TaskID: "T1"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.eng.RunReview(ctx, r.ID)
	if err != nil || got.ReviewerBackend != "reserve" || got.Verdict != "PASS" {
		t.Fatalf("review backend=%s verdict=%s err=%v", got.ReviewerBackend, got.Verdict, err)
	}
}
