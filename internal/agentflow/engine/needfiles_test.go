package engine

import (
	"context"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const workerNeedsState = `{"summary":"ported the truce step; the state needs a field","files_changed":["src/rules/truce.go"],"learnings":[],"needs_files":[{"path":"src/game/state.go","reason":"the truce needs a TruceTurns field on State"}]}`

// T20: a person or a session that steps in on a held task may add the files it asked for. It is tried
// again in the same copy, with what it wrote before.
func TestFilesCanBeAddedToAHeldTask(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, []model.TaskDef{truceTask()})
	c.setLimits(map[string]string{"follow_up_limit": "0"})
	ask := runner.Step{Reply: workerNeedsState, Edit: writeAt("src/rules/truce.go", "package rules\n")}
	c.fake.Script("worker", ask, ask, runner.Step{Reply: workerOK, Edit: writeAt("src/game/state.go", "package game\n")})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	if reason := c.waitHeld(t); !strings.Contains(reason, "src/game/state.go") {
		t.Fatalf("the reason does not name the file: %q", reason)
	}
	task := c.tasks[0].ID
	if _, err := c.eng.AllowFiles(ctx, "session", task, []string{"src/other.go"}); err == nil {
		t.Fatal("a file the worker did not ask for must be refused")
	}
	allowed, err := c.eng.AllowFiles(ctx, "session", task, nil)
	if err != nil || strings.Join(allowed, ",") != "src/game/state.go" {
		t.Fatalf("allow = %v %v", allowed, err)
	}
	c.waitComplete()
	if tk, _ := c.st.GetTask(ctx, task); strings.Join(tk.FilesTouched, ",") != "src/rules/truce.go,src/game/state.go" {
		t.Fatalf("files_touched = %v", tk.FilesTouched)
	}
	as := c.attempts(0)
	if len(as) != 3 || as[2].Worktree != as[0].Worktree {
		t.Fatalf("attempts = %+v, want the third in the same copy", as)
	}
}
