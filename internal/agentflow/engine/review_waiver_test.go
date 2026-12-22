package engine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func repairWith(n int) string {
	return fmt.Sprintf(`{"verdict":"repair","summary":"edge case %d","issues":[{"description":"case number %d is not handled","severity":"major","file":"src/f%d.go","line":%d}],"repair_prompt":"handle case %d"}`, n, n, n, n, n)
}

// A task whose verify keeps passing but whose reviewer keeps finding new edge
// cases goes on after review_repair_limit repairs, with the findings recorded.
func TestReviewRepairWaivedAfterTheLimit(t *testing.T) {
	ctx := t.Context()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"review_repair_limit": "3", "resolver_mode": "off"})
	steps := []runner.Step{}
	for i := 0; i < 5; i++ {
		steps = append(steps, runner.Step{Reply: workerOK, Edit: writeWork})
	}
	c.fake.Script("worker", steps...)
	c.fake.Script("reviewer", runner.Step{Reply: repairWith(1)}, runner.Step{Reply: repairWith(2)}, runner.Step{Reply: repairWith(3)}, runner.Step{Reply: repairWith(4)})
	c.run()
	// Four worker and review rounds take about as long as waitFor allows.
	for end := time.Now().Add(time.Minute); c.taskStatus() != model.StatusPassed && time.Now().Before(end); {
		time.Sleep(25 * time.Millisecond)
	}
	waitFor(t, "the task to pass on the waived review", func() bool { return c.taskStatus() == model.StatusPassed })
	if n := len(c.attempts(0)); n != 4 {
		t.Fatalf("attempts = %d, want 4 (three failed reviews, then the waiver)", n)
	}
	evs, err := c.eng.effortEvents(ctx, c.effort, eventReviewWaived)
	if err != nil || len(evs) != 1 || !strings.Contains(evs[0].DetailJSON, "case number 4") {
		t.Fatalf("review.waived events = %+v, %v", evs, err)
	}
}

// With the limit at 0 a repair verdict is never waived.
func TestReviewRepairNotWaivedWhenTheLimitIsZero(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"review_repair_limit": "0", "resolver_mode": "off", "stuck_threshold": "5", "max_attempts": "6"})
	steps := []runner.Step{}
	for i := 0; i < 6; i++ {
		steps = append(steps, runner.Step{Reply: workerOK, Edit: writeWork})
	}
	c.fake.Script("worker", steps...)
	c.fake.Script("reviewer", runner.Step{Reply: repairWith(1)}, runner.Step{Reply: repairWith(2)}, runner.Step{Reply: repairWith(3)}, runner.Step{Reply: repairWith(4)})
	c.run()
	waitFor(t, "four attempts", func() bool { return len(c.attempts(0)) >= 4 })
	time.Sleep(300 * time.Millisecond)
	if c.taskStatus() == model.StatusPassed {
		t.Fatal("a repair verdict passed the task with review_repair_limit 0")
	}
}
