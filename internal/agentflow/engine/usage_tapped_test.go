package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestParseUsageReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	got, ok := parseUsageReset("Key limit exceeded (daily limit). $250.06 of $250.00 used; resets 2026-12-22T00:00:00.000Z.", now)
	if !ok || !got.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("got %v, %v", got, ok)
	}
	if _, ok := parseUsageReset("Key limit exceeded", now); ok {
		t.Error("no timestamp: nothing to parse")
	}
	if _, ok := parseUsageReset("resets 2026-12-20T00:00:00Z", now); ok {
		t.Error("a past reset is ignored")
	}
	if got, _ := parseUsageReset("resets 2030-01-01T00:00:00Z", now); !got.Equal(now.Add(maxRateLimitRest)) {
		t.Errorf("a far reset is clamped, got %v", got)
	}
}

// UNIFIED-197: a worker whose backend is used up rests every model of that backend until the stated
// reset, the stage goes to the other backend, and no infra retry is spent.
func TestUsageTappedRestsTheWholeBackendUntilReset(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	reset := time.Now().UTC().Add(5 * time.Hour).Truncate(time.Second)
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrUsageTapped, Err: errors.New("Key limit exceeded (daily limit); resets " + reset.Format(time.RFC3339))},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	rests, err := c.st.ModelRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range rests {
		if r.Backend == "gpu" {
			seen[r.Model] = true
			if got := time.UnixMilli(r.Until); !got.Equal(reset) {
				t.Errorf("%s rests until %v, want the stated reset %v", r.Model, got, reset)
			}
		}
	}
	if !seen["m1"] || !seen["m2"] {
		t.Fatalf("every model of gpu must rest, got %v (rests %+v)", seen, rests)
	}
	if ins, err := c.st.TaskInputs(ctx, c.effort); err != nil || len(ins[0].InfraIDs) != 0 {
		t.Errorf("a usage-tapped stage must cost no infra retry: %+v, %v", ins, err)
	}
}
