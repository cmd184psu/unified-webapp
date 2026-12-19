package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const jobReply = `{"summary":"did it","files_changed":["a.txt"],"learnings":[]}`

func waitJob(t *testing.T, c *chainRun, id string) JobStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := c.eng.WaitJob(ctx, id, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestJobRunsOnTheProjectsWorkerAndReportsDone(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: jobReply})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "make a.txt", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, st.ID)
	if got.State != "done" || got.Backend != "gpu" || got.Model != "m1" || got.Summary != "did it" || got.Worktree == "" {
		t.Fatalf("job = %+v", got)
	}
}

func TestJobNamedBackendAndModelOverrideTheWorkerList(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("reserve", 1, false, false, "other")
	c.fake.Script("worker", runner.Step{Reply: jobReply})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main", Backend: "reserve", Model: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, st.ID); got.State != "done" || got.Backend != "reserve" || got.Model != "other" {
		t.Fatalf("job = %+v", got)
	}
}

func TestJobNamingAnUnknownModelFailsAtOnce(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	_, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main", Backend: "gpu", Model: "nope"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
}

func TestJobBusySeatMovesOnToTheNextCandidate(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.fake.Script("worker", runner.Step{ErrClass: runner.ErrSeatBusy}, runner.Step{Reply: jobReply})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, st.ID); got.State != "done" || got.Model != "m2" {
		t.Fatalf("job = %+v", got)
	}
}

func TestJobFailureIsReportedNotLost(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{ErrClass: runner.ErrCrash})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, st.ID); got.State != "failed" || got.Error == "" {
		t.Fatalf("job = %+v", got)
	}
}

func TestVerifyJobRunsTheProjectsChecksWithoutAModel(t *testing.T) {
	c := newChainRun(t, []string{"sh check.sh"}, chainDefs()[:1])
	gitT(t, c.repo, "checkout", "-q", "-b", "both")
	writeFile(t, c.repo+"/a.txt", "a\n")
	writeFile(t, c.repo+"/b.txt", "b\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "both")
	gitT(t, c.repo, "checkout", "-q", "main")

	ok, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, ok.ID); got.State != "done" || got.Passed == nil || !*got.Passed || got.Backend != "" {
		t.Fatalf("main = %+v", got)
	}
	bad, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "both"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, bad.ID)
	if got.State != "done" || got.Passed == nil || *got.Passed || !strings.Contains(got.Summary, "both a.txt and b.txt exist") {
		t.Fatalf("both = %+v", got)
	}
}

func TestJobRejectsAnUnknownKind(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	if _, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "dance", Project: c.slug, Prompt: "x"}); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
}
