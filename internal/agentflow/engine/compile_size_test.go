package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A compiler reply with a task of three or more files is refused and names that task.
func TestV01CompileTaskSize(t *testing.T) {
	e := &Engine{}
	check := func(raw string) error {
		return e.checkCompileTaskSize(context.Background(), 1, json.RawMessage(raw))
	}
	if err := check(`{"tasks":[{"id":"T001","files_touched":["a.go","a_test.go"]},{"id":"T002","files_touched":["b.go"]}]}`); err != nil {
		t.Fatalf("two files refused: %v", err)
	}
	err := check(`{"tasks":[{"id":"T001","files_touched":["a.go"]},{"id":"T002","files_touched":["b.go","c.go","c_test.go"]}]}`)
	if err == nil {
		t.Fatal("a three-file task was accepted")
	}
	if !strings.Contains(err.Error(), "T002") || strings.Contains(err.Error(), "T001") {
		t.Fatalf("message should name only T002: %v", err)
	}
}
