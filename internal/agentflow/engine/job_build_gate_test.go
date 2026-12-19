package engine

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func setJobBuildLimit(t *testing.T, c *chainRun, limit int) {
	t.Helper()
	if err := c.st.UpdateSettings(context.Background(), "t", map[string]string{"job_build_limit": strconv.Itoa(limit)}); err != nil {
		t.Fatal(err)
	}
}

// Every job reports its type: model for a model job, build for a verify job,
// in GetJob and in ListJobs.
func TestJobStatusReportsType(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: jobReply})

	m, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != "model" {
		t.Fatalf("start model job type = %q, want model", m.Type)
	}
	if got := waitJob(t, c, m.ID); got.Type != "model" {
		t.Fatalf("model job type = %q, want model", got.Type)
	}

	v, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Type != "build" {
		t.Fatalf("start verify job type = %q, want build", v.Type)
	}
	if got := waitJob(t, c, v.ID); got.Type != "build" {
		t.Fatalf("verify job type = %q, want build", got.Type)
	}
	byID := map[string]string{}
	for _, st := range c.eng.ListJobs(context.Background()) {
		byID[st.ID] = st.Type
	}
	if byID[m.ID] != "model" || byID[v.ID] != "build" {
		t.Fatalf("list job types = %v, want model/build", byID)
	}
}

// With job_build_limit 2 and three queued verify jobs, two run, the third
// waits queued, and it starts when one of the two ends.
func TestJobBuildGateTwoRunThirdWaitsAndStartsWhenOneEnds(t *testing.T) {
	c := newChainRun(t, []string{"sleep 1"}, chainDefs()[:1])
	setJobBuildLimit(t, c, 2)
	resume(t, c)

	var ids []string
	for i := 0; i < 3; i++ {
		st, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main", Queue: true})
		if err != nil || st.State != "queued" || st.Type != "build" {
			t.Fatalf("enqueue verify %d = %+v %v", i, st, err)
		}
		ids = append(ids, st.ID)
	}
	waitFor(t, "two build jobs running under job_build_limit 2", func() bool {
		n := 0
		for _, id := range ids {
			if jobState(t, c, id).State == "running" {
				n++
			}
		}
		return n == 2
	})
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, ids[2]); got.State != "queued" {
		t.Fatalf("third build job = %+v, want queued while two run", got)
	}
	// The third starts once one of the first two ends, not before.
	waitJobState(t, c, ids[2], "running")
	for _, id := range ids {
		if got := waitJob(t, c, id); got.State != "done" || got.Passed == nil || !*got.Passed {
			t.Fatalf("build job %s = %+v, want done passed", id, got)
		}
	}
}

// A full build gate does not block a model job behind it.
func TestJobBuildGateFullDoesNotBlockModelJob(t *testing.T) {
	c := newChainRun(t, []string{"sleep 1"}, chainDefs()[:1])
	setJobBuildLimit(t, c, 2)
	setJobLimits(t, c, 10, 10)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true})

	var builds []string
	for i := 0; i < 2; i++ {
		st, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main", Queue: true})
		if err != nil {
			t.Fatal(err)
		}
		builds = append(builds, st.ID)
	}
	for _, id := range builds {
		waitJobState(t, c, id, "running")
	}
	m, err := c.eng.StartJob(context.Background(), queueSpec(c, "model behind builds"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, m.ID, "running")
	if err := c.eng.CancelJob(context.Background(), m.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, c, m.ID)
	for _, id := range builds {
		waitJob(t, c, id)
	}
}

// A verify job started directly while the build gate is full is queued
// instead of running or failing, and keeps the queued response shape.
func TestVerifyJobDirectStartWhenBuildGateFullIsQueued(t *testing.T) {
	c := newChainRun(t, []string{"sleep 1"}, chainDefs()[:1])
	setJobBuildLimit(t, c, 1)
	resume(t, c)

	first, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil || first.State != "running" {
		t.Fatalf("first direct verify = %+v %v", first, err)
	}
	second, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if second.State != "queued" || second.Type != "build" {
		t.Fatalf("second direct verify = %+v, want queued build", second)
	}
	if got := waitJob(t, c, first.ID); got.State != "done" {
		t.Fatalf("first = %+v", got)
	}
	if got := waitJob(t, c, second.ID); got.State != "done" || got.Passed == nil || !*got.Passed {
		t.Fatalf("second = %+v", got)
	}
}

// Cancelling a build job that waits for a build slot works.
func TestCancelWaitingBuildJob(t *testing.T) {
	c := newChainRun(t, []string{"sleep 1"}, chainDefs()[:1])
	setJobBuildLimit(t, c, 1)
	resume(t, c)

	first, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, first.ID, "running")
	waiting, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil || waiting.State != "queued" {
		t.Fatalf("waiting verify = %+v %v", waiting, err)
	}
	if err := c.eng.CancelJob(context.Background(), waiting.ID); err != nil {
		t.Fatal(err)
	}
	got := jobState(t, c, waiting.ID)
	if got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("cancelled waiting build job = %+v", got)
	}
	if got := waitJob(t, c, first.ID); got.State != "done" {
		t.Fatalf("first = %+v", got)
	}
}

// A running build job counts against job_node_limit: a queued model job waits
// while the build occupies the only node slot.
func TestRunningBuildJobCountsAgainstNodeLimit(t *testing.T) {
	c := newChainRun(t, []string{"sleep 1"}, chainDefs()[:1])
	setJobLimits(t, c, 10, 1)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Reply: jobReply})

	build, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, build.ID, "running")
	model, err := c.eng.StartJob(context.Background(), queueSpec(c, "model"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, model.ID); got.State != "queued" {
		t.Fatalf("model job = %+v, want queued while build job holds the node slot", got)
	}
	waitJob(t, c, build.ID)
	if got := waitJob(t, c, model.ID); got.State != "done" {
		t.Fatalf("model job = %+v, want done after build ends", got)
	}
}
