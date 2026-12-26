package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCanceledStateAndIssueDates(t *testing.T) {
	completedAt := -1
	canceledAt := -1
	for i, state := range AllStates {
		switch state {
		case StateCompleted:
			completedAt = i
		case StateCanceled:
			canceledAt = i
		}
	}
	if completedAt < 0 {
		t.Fatalf("AllStates does not contain %q", StateCompleted)
	}
	if canceledAt < 0 {
		t.Fatalf("AllStates does not contain %q", StateCanceled)
	}
	if canceledAt != completedAt+1 {
		t.Fatalf("AllStates order: completed at %d, canceled at %d, want canceled directly after completed", completedAt, canceledAt)
	}

	data, err := json.Marshal(Issue{})
	if err != nil {
		t.Fatalf("marshal Issue: %v", err)
	}
	for _, key := range []string{`"completedAt"`, `"canceledAt"`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("marshaled Issue does not contain key %s: %s", key, data)
		}
	}
}
