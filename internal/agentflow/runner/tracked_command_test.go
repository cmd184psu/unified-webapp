package runner_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// TestTrackedCommandJSONShape pins the field names the memory limit notice and
// the web page read: Place and Cancel are not serialised.
func TestTrackedCommandJSONShape(t *testing.T) {
	c := runner.TrackedCommand{
		PID:     42,
		Kind:    "build",
		Project: "proj",
		Task:    "T1",
		Role:    "worker",
		Command: "go build ./...",
		Build:   "b1",
		Started: time.Unix(0, 0).UTC(),
		Place:   "not-json",
		Cancel:  context.CancelCauseFunc(func(error) {}),
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal TrackedCommand: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal TrackedCommand: %v", err)
	}
	want := []string{"pid", "kind", "project", "task", "role", "command", "build", "started"}
	if len(got) != len(want) {
		t.Fatalf("json has %d fields %v, want %v", len(got), got, want)
	}
	for _, key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("json is missing field %q: %s", key, b)
		}
	}
	if strings.Contains(string(b), "not-json") {
		t.Errorf("Place must not be serialised: %s", b)
	}
}
