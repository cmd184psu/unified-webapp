package seat

import (
	"fmt"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestMessageTenTasksDistinctShapes(t *testing.T) {
	a := &Adapter{}
	session := "owner-seat"
	shapes := map[string]bool{}
	for i := 0; i < 10; i++ {
		req := runner.Request{
			Role: "worker",
			Job:  runner.Job{Project: "demo.app", Effort: 7, Task: fmt.Sprintf("T%03d", i+1), Stage: int64(i + 1)},
		}
		msg := BuildStageMessage(req, "/tmp/queue.md", i)
		if !a.AllowMessage(session, msg) {
			t.Fatalf("task %d: message not allowed", i)
		}
		sh := Shape(msg)
		if shapes[sh] {
			t.Fatalf("task %d: duplicate shape %q", i, sh)
		}
		shapes[sh] = true
	}
	if len(shapes) != 10 {
		t.Fatalf("got %d distinct shapes, want 10", len(shapes))
	}
}

func TestBuildStageMessageResultPathFirstAndLast(t *testing.T) {
	path := "/opt/app/data/agentflow/stages/1270/queue/RESULT.json"
	req := runner.Request{
		Role: "worker",
		Job:  runner.Job{Project: "demo.app", Effort: 139, Task: "T001"},
	}
	for i := range stageMessageVariants {
		msg := BuildStageMessage(req, path, i)
		if !strings.HasPrefix(msg, "the result file `"+path+"`") {
			t.Fatalf("variant %d: message does not start with the result file path: %q", i, msg)
		}
		if !strings.HasSuffix(msg, "the result file `"+path+"`") {
			t.Fatalf("variant %d: message does not end with the result file path: %q", i, msg)
		}
		if strings.Contains(strings.ToLower(msg), "queue file") {
			t.Fatalf("variant %d: message mentions queue file: %q", i, msg)
		}
	}
}
