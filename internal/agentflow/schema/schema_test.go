package schema

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const goodReview = `{"verdict":"pass","summary":"ok","issues":[],"repair_prompt":""}`

func TestExtractFinalShapes(t *testing.T) {
	cases := map[string]string{
		"fenced":          "Here you go:\n```json\n" + goodReview + "\n```\nthanks",
		"bare":            goodReview,
		"prose first":     "I will use {braces} in prose. " + goodReview,
		"brace in string": `{"verdict":"pass","summary":"a } and { b","issues":[],"repair_prompt":""}`,
		"trailing prose":  goodReview + "\n\nLet me know if you want {more} detail.",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			raw, err := ExtractFinal(in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Parse[ReviewOut](raw); err != nil {
				t.Fatalf("parse: %v (%s)", err, raw)
			}
		})
	}
	if _, err := ExtractFinal("no json here {unclosed"); !errors.Is(err, ErrNoObject) {
		t.Fatalf("want ErrNoObject, got %v", err)
	}
}

func TestExtractFinalPrefersLastObject(t *testing.T) {
	raw, _ := ExtractFinal(`{"a":1} {"b":2}`)
	if string(raw) != `{"b":2}` {
		t.Fatalf("got %s", raw)
	}
	// Nested objects are not top-level candidates.
	raw, _ = ExtractFinal(`{"a":{"b":2}}`)
	if string(raw) != `{"a":{"b":2}}` {
		t.Fatalf("got %s", raw)
	}
}

func TestExtractFinalQuotedExampleThenRealAnswer(t *testing.T) {
	reply := "The contract says to answer like " + goodReview + ".\n\nMy answer:\n```json\n" +
		`{"verdict":"repair","summary":"s","issues":[],"repair_prompt":"fix it"}` + "\n```\n"
	raw, err := ExtractFinal(reply)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse[ReviewOut](raw)
	if err != nil || r.Verdict != "repair" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestReviewBlocked(t *testing.T) {
	r, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"","summary":"could not read files","issues":[],"repair_prompt":"","blocked":"files unreadable"}`))
	if err != nil || r.Blocked == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := Parse[ReviewOut](json.RawMessage(`{"summary":"s","issues":[],"repair_prompt":"","blocked":"x"}`)); err != nil {
		t.Fatalf("omitted verdict must be allowed when blocked: %v", err)
	}
	if _, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"pass","summary":"s","issues":[],"repair_prompt":"","blocked":"x"}`)); err == nil {
		t.Fatal("blocked with an invented verdict must be rejected")
	}
	if _, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"","summary":"s","issues":[],"repair_prompt":""}`)); err == nil {
		t.Fatal("empty verdict without blocked must be rejected")
	}
	if _, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"","issues":[],"repair_prompt":"","blocked":"x"}`)); err == nil {
		t.Fatal("summary stays required when blocked")
	}
}

func TestParseFencedReviewerReply(t *testing.T) {
	reply := "```json\n{\"verdict\":\"repair\",\"summary\":\"s\",\"issues\":[{\"description\":\"d\",\"severity\":\"major\",\"file\":\"a.go\",\"line\":3}],\"repair_prompt\":\"fix a.go\"}\n```"
	raw, err := ExtractFinal(reply)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse[ReviewOut](raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict != "repair" || r.Issues[0].Line != 3 {
		t.Fatalf("unexpected parse %+v", r)
	}
}

func TestParseRejectsBadVerdictNamingField(t *testing.T) {
	_, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"maybe","summary":"s","issues":[],"repair_prompt":""}`))
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Field != "verdict" || !strings.Contains(err.Error(), "verdict") {
		t.Fatalf("want validation error naming verdict, got %v", err)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	_, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"pass","summary":"s","issues":[],"repair_prompt":"","extra":1}`))
	if err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("want unknown-field error, got %v", err)
	}
}

func TestParseRejectsTrailingData(t *testing.T) {
	if _, err := Parse[WorkerOut](json.RawMessage(`{"summary":"s"} {"summary":"t"}`)); err == nil {
		t.Fatal("want trailing-data error")
	}
}

func TestParseRepairNeedsRepairPrompt(t *testing.T) {
	_, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"repair","summary":"s","issues":[],"repair_prompt":""}`))
	if err == nil || !strings.Contains(err.Error(), "repair_prompt") {
		t.Fatalf("got %v", err)
	}
}

func TestParseIssueSeverityEnum(t *testing.T) {
	_, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"repair","summary":"s","repair_prompt":"r","issues":[{"description":"d","severity":"huge"}]}`))
	if err == nil || !strings.Contains(err.Error(), "issues[0].severity") {
		t.Fatalf("got %v", err)
	}
}

func TestWorkerOut(t *testing.T) {
	w, err := Parse[WorkerOut](json.RawMessage(`{"summary":"did it","files_changed":["a.go"],"learnings":[],"blocked":"x"}`))
	if err != nil || w.Blocked != "x" || w.FilesChanged[0] != "a.go" {
		t.Fatalf("%+v %v", w, err)
	}
	if _, err := Parse[WorkerOut](json.RawMessage(`{"files_changed":[]}`)); err == nil {
		t.Fatal("summary is required")
	}
}

func TestCorrectiveMessage(t *testing.T) {
	_, err := Parse[ReviewOut](json.RawMessage(`{"verdict":"maybe","summary":"s","issues":[]}`))
	msg := CorrectiveMessage(err)
	if !strings.Contains(msg, "verdict") || !strings.Contains(msg, "exactly one JSON object") {
		t.Fatalf("got %q", msg)
	}
}

func TestRawAndParsedReturnedTogether(t *testing.T) {
	// SO3: the caller keeps the raw object next to the parsed value.
	raw, err := ExtractFinal(goodReview)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse[ReviewOut](raw)
	if err != nil || string(raw) != goodReview || r.Verdict != "pass" {
		t.Fatalf("%s %+v %v", raw, r, err)
	}
}

func TestFRDDraftValidate(t *testing.T) {
	good := `{"title":"t","objective":"o","requirements":[{"description":"d","priority":"must"},{"description":"e"}],` +
		`"acceptance_criteria":[{"criterion":"c"},{"criterion":"c2","requirements":["R2"]}],"out_of_scope":["x"]}`
	if _, err := Parse[FRDDraft](json.RawMessage(good)); err != nil {
		t.Fatalf("good draft rejected: %v", err)
	}
	for name, c := range map[string]struct{ in, field string }{
		"no objective":      {`{"requirements":[{"description":"d"}]}`, "objective"},
		"no requirements":   {`{"objective":"o","requirements":[]}`, "requirements"},
		"blank requirement": {`{"objective":"o","requirements":[{"description":" "}]}`, "requirements[0].description"},
		"bad priority":      {`{"objective":"o","requirements":[{"description":"d","priority":"urgent"}]}`, "requirements[0].priority"},
		"blank criterion":   {`{"objective":"o","requirements":[{"description":"d"}],"acceptance_criteria":[{"criterion":""}]}`, "acceptance_criteria[0].criterion"},
	} {
		_, err := Parse[FRDDraft](json.RawMessage(c.in))
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != c.field {
			t.Errorf("%s: err = %v, want a validation error on %q", name, err, c.field)
		}
	}
	if _, err := Parse[FRDDraft](json.RawMessage(`{"objective":"o","requirements":[{"description":"d"}],"surprise":1}`)); err == nil {
		t.Error("an unknown field was accepted")
	}
}

func TestFRDSplitValidate(t *testing.T) {
	part := func(title string) string {
		return `{"title":"` + title + `","objective":"o","requirements":[{"description":"d"}]}`
	}
	if _, err := Parse[FRDSplit](json.RawMessage(`{"parts":[` + part("one") + `,` + part("two") + `]}`)); err != nil {
		t.Fatalf("good split rejected: %v", err)
	}
	for name, c := range map[string]struct{ in, field string }{
		"no parts":      {`{"parts":[]}`, "parts"},
		"untitled part": {`{"parts":[` + part("one") + `,` + part("") + `]}`, "parts[1].title"},
		"bad part":      {`{"parts":[{"title":"t","objective":"o","requirements":[]}]}`, "parts[0].requirements"},
	} {
		_, err := Parse[FRDSplit](json.RawMessage(c.in))
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != c.field {
			t.Errorf("%s: err = %v, want a validation error on %q", name, err, c.field)
		}
	}
}

func TestWorkerOutNoChangesReason(t *testing.T) {
	w, err := Parse[WorkerOut]([]byte(`{"summary":"s","files_changed":[],"learnings":[],"no_changes_reason":"lib.go F exists"}`))
	if err != nil || w.NoChangesReason != "lib.go F exists" {
		t.Fatalf("%+v %v", w, err)
	}
	w, err = Parse[WorkerOut]([]byte(`{"summary":"s","files_changed":[],"learnings":[]}`))
	if err != nil || w.NoChangesReason != "" {
		t.Fatalf("%+v %v", w, err)
	}
}
