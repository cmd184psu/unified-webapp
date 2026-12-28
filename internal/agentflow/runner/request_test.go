package runner

import "testing"

func TestRequestAnswerForm(t *testing.T) {
	if got := (Request{Role: "worker"}).AnswerForm(); got != "worker" {
		t.Fatalf("AnswerForm() = %q, want worker", got)
	}
	if got := (Request{Role: "worker", Answer: "judge"}).AnswerForm(); got != "judge" {
		t.Fatalf("AnswerForm() = %q, want judge", got)
	}
}
