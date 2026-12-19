package seatkit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseReport_BareRoleObject(t *testing.T) {
	const bare = `{"summary":"fixed","files_changed":[]}`
	r, err := ParseReport([]byte(bare))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Status != StatusDone {
		t.Fatalf("want status %q, got %q", StatusDone, r.Status)
	}
	var out map[string]any
	if err := json.Unmarshal(r.Output, &out); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if out["summary"] != "fixed" {
		t.Fatalf("output.summary = %v, want %q", out["summary"], "fixed")
	}
	if _, ok := out["files_changed"]; !ok {
		t.Fatalf("output missing files_changed")
	}
}

func TestParseReport_StatusDoneReport(t *testing.T) {
	const done = `{"status":"done","summary":"fixed"}`
	r, err := ParseReport([]byte(done))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Status != StatusDone {
		t.Fatalf("want status %q, got %q", StatusDone, r.Status)
	}
	if r.Summary != "fixed" {
		t.Fatalf("summary = %q, want %q", r.Summary, "fixed")
	}
}

func TestParseReport_StatusDoneReportKeepsOutput(t *testing.T) {
	const done = `{"status":"done","summary":"fixed","output":{"role":"reviewer"}}`
	r, err := ParseReport([]byte(done))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Status != StatusDone {
		t.Fatalf("want status %q, got %q", StatusDone, r.Status)
	}
	if string(r.Output) != `{"role":"reviewer"}` {
		t.Fatalf("output = %v, want %q", string(r.Output), `{"role":"reviewer"}`)
	}
}

func TestParseReport_MalformedReportInvalidJSON(t *testing.T) {
	_, err := ParseReport([]byte("not json"))
	if err == nil {
		t.Fatalf("expected error for non-JSON input, got nil")
	}
	if !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("expected non-JSON error, got %v", err)
	}
}

func TestParseReport_MalformedReportBadStatus(t *testing.T) {
	const bad = `{"status":"bogus"}`
	_, err := ParseReport([]byte(bad))
	if err == nil {
		t.Fatalf("expected error for malformed status, got nil")
	}
	act := err.Error()
	if !strings.Contains(act, "status") {
		t.Fatalf("malformed error should name the expected key: %v", err)
	}
	if !strings.Contains(act, "done") || !strings.Contains(act, "question") || !strings.Contains(act, "blocked") {
		t.Fatalf("malformed error should list allowed statuses: %v", err)
	}
}

func TestParseReport_BooleanBlockedAccepted(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"true is string true", `{"status":"blocked","blocked":true}`, "true"},
		{"false is empty", `{"status":"blocked","blocked":false}`, ""},
		{"string is unchanged", `{"status":"blocked","blocked":"reason"}`, "reason"},
	}
	for _, tc := range cases {
		r, err := ParseReport([]byte(tc.input))
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if r.Blocked != tc.want {
			t.Fatalf("%s: blocked = %q, want %q", tc.name, r.Blocked, tc.want)
		}
	}
	for _, other := range []string{`1`, `null`, `[]`, `{}`} {
		if _, err := ParseReport([]byte(`{"status":"blocked","blocked":` + other + `}`)); err == nil {
			t.Fatalf("blocked %s: expected error, got nil", other)
		}
	}
}

func TestAGapsAnswerFromAReviewingSeatReadsAsARepair(t *testing.T) {
	r, err := ParseReport([]byte(`{"status":"done","verdict":"gaps","summary":"s","gaps":[{"requirement":"FR1","evidence":"a.ts:3","problem":"p","fix":"f"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	final, err := Final("reviewer", r)
	if err != nil {
		t.Fatalf("a gaps verdict was refused: %v", err)
	}
	if !strings.Contains(final, `"verdict":"repair"`) || !strings.Contains(final, "FR1: p (a.ts:3) Fix: f") {
		t.Fatalf("final = %s", final)
	}
}
