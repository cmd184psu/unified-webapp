package runner

import (
	"reflect"
	"testing"
)

func TestRequestSeatModelAndFallbackFields(t *testing.T) {
	req := Request{
		Role:            "worker",
		SeatModel:       "grok-4",
		KeepSession:     true,
		FallbackAllowed: true,
		UsedUpModels:    []string{"grok-4", "grok-3"},
	}
	if req.SeatModel != "grok-4" || !req.KeepSession || !req.FallbackAllowed {
		t.Fatalf("request = %+v", req)
	}
	want := []string{"grok-4", "grok-3"}
	if !reflect.DeepEqual(req.UsedUpModels, want) {
		t.Fatalf("used up models = %v, want %v", req.UsedUpModels, want)
	}
}

func TestRequestAnswerForm(t *testing.T) {
	if got := (Request{Role: "worker"}).AnswerForm(); got != "worker" {
		t.Fatalf("AnswerForm() = %q, want worker", got)
	}
	if got := (Request{Role: "worker", Answer: "judge"}).AnswerForm(); got != "judge" {
		t.Fatalf("AnswerForm() = %q, want judge", got)
	}
}
