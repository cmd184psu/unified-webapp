package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// Beam's provider answers a spent daily allowance with
//
//	"Your organization has used its daily output token allowance of 1000000
//	 tokens. It renews at 00:00 UTC (2026-12-17T00:00:00Z)."
//
// The model used to rest for at most rateLimitRestMax (an hour) and be probed
// again every hour until the renewal. A stated renewal is now honoured.
func TestRateLimitRenewalIsParsed(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		msg  string
		want time.Time
		ok   bool
	}{
		{"beam daily allowance",
			"runner: rate_limit: Your organization has used its daily output token allowance of 1000000 tokens. It renews at 00:00 UTC (2026-12-17T00:00:00Z). View your usage",
			time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), true},
		{"no timestamp", "runner: rate_limit: slow down", time.Time{}, false},
		{"already past", "renews at 00:00 UTC (2026-12-15T00:00:00Z)", time.Time{}, false},
		{"absurdly far is clamped to two days", "renews at 00:00 UTC (2027-12-17T00:00:00Z)", now.Add(maxRateLimitRest), true},
		{"a timestamp not about renewal is ignored", "created 2026-12-17T00:00:00Z, rate limited", time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseRateLimitRenewal(tc.msg, now)
			if ok != tc.ok || !got.Equal(tc.want) {
				t.Errorf("parseRateLimitRenewal = %v, %v; want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// A rate-limited worker whose error states a renewal rests until then, not for
// the doubling backoff, and still costs no infra retry.
func TestRateLimitedModelRestsUntilStatedRenewal(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("gpu2", 1, false, false, "m3", "m4")
	c.candidates("global", "", "worker", "gpu/m1", "gpu2/m3")
	c.candidates("global", "", "reviewer", "gpu/m2", "gpu2/m4")
	renews := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Second)
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrRateLimit, Err: errors.New(fmt.Sprintf(
			"Your organization has used its daily output token allowance of 1000000 tokens. It renews at 00:00 UTC (%s).", renews.Format(time.RFC3339)))},
		runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	ctx := context.Background()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })

	rs, err := c.st.ModelRests(ctx)
	if err != nil || len(rs) != 1 || rs[0].Model != "m1" {
		t.Fatalf("rests = %+v, %v: want m1 resting", rs, err)
	}
	if got := time.UnixMilli(rs[0].Until); !got.Equal(renews) {
		t.Errorf("m1 rests until %v, want the stated renewal %v", got, renews)
	}
	if ins, err := c.st.TaskInputs(ctx, c.effort); err != nil || len(ins[0].InfraIDs) != 0 {
		t.Fatalf("a rate limit spent infra retries %v (%v)", ins[0].InfraIDs, err)
	}
}
