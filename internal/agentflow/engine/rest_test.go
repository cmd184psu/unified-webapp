package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// A runner error saying a backend's model does not exist (or the account lacks
// access to it) rests the model like "Model unavailable:" does and raises one
// attention item naming the backend.
func TestMissingModelRestsAndRaisesAttention(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Add(time.Minute)
	c := newChainRun(t, nil, chainDefs()[:1])
	c.eng.deps.Clock = func() time.Time { return now }
	c.addBackend("muse", 2, false, false, "muse-spark", "kimi-test")
	c.candidates("global", "", "worker", "muse/muse-spark", "muse/kimi-test")
	missing := func(model string) runner.Step {
		return runner.Step{
			Match:    func(req runner.Request) bool { return req.Model == model },
			ErrClass: runner.ErrCrash,
			Err:      errors.New(model + " does not exist or you lack access"),
		}
	}
	c.fake.Script("worker", missing("muse-spark"), missing("kimi-test"))
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "models rest", func() bool {
		ts, err := c.st.ListTasks(ctx, c.effort)
		return err == nil && len(ts) == 1 && strings.Contains(ts[0].WaitingReason, "resting until")
	})
	rests, err := c.st.ModelRests(ctx)
	if err != nil || len(rests) != 2 {
		t.Fatalf("model rests = %+v, err = %v, want muse-spark and kimi-test resting", rests, err)
	}
	for _, r := range rests {
		if r.Reason != "model does not exist" {
			t.Fatalf("rest reason = %q on %s/%s, want model does not exist", r.Reason, r.Backend, r.Model)
		}
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "model_missing" && it.Effort == 0 && it.Backend == "muse" &&
			strings.Contains(it.Message, "muse") {
			found = true
		}
	}
	if !found {
		t.Fatalf("model_missing attention item naming the muse backend missing: %+v", items)
	}
}
