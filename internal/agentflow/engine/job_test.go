package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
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
	if got.State != "done" || got.Backend != "gpu" || got.Model != "m1" || got.Summary != "did it" {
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

// A verify job on a project whose repo is a clone with an origin remote and
// no feedback commands must pass at once, even when the checkout holds a
// toolchain file (go.mod) whose detected test would fail or take minutes:
// a verify job runs only the project's configured feedback commands.
func TestVerifyJobOnACloneWithNoFeedbackCommandsPassesAtOnce(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	writeFile(t, c.repo+"/go.mod", "module x\n\ngo 1.22\n")
	writeFile(t, c.repo+"/x_test.go", "package x\n\nimport \"testing\"\n\nfunc TestBad(t *testing.T) { t.Fatal(\"detected go test ran\") }\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "go")
	clone := t.TempDir()
	gitT(t, clone, "clone", "-q", c.repo, ".")
	p, err := c.st.GetProject(context.Background(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.RepoPath = clone
	if err := c.st.UpdateProject(context.Background(), "t", p); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	st, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, st.ID)
	if got.State != "done" || got.Passed == nil || !*got.Passed {
		t.Fatalf("job = %+v", got)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("the verify job took %s without feedback commands", el)
	}
}

// TimeoutSeconds bounds a verify job: a feedback command that would run far
// longer ends the job as failed with the deadline rather than running for ever.
func TestVerifyJobHonoursTimeoutSeconds(t *testing.T) {
	c := newChainRun(t, []string{"sleep 60"}, chainDefs()[:1])
	start := time.Now()
	st, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main", TimeoutSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, st.ID)
	if got.State != "failed" || !strings.Contains(got.Error, "deadline") {
		t.Fatalf("job = %+v", got)
	}
	if el := time.Since(start); el > 15*time.Second {
		t.Fatalf("a verify job with a 1s timeout ran for %s", el)
	}
}

func TestJobRejectsAnUnknownKind(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	if _, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "dance", Project: c.slug, Prompt: "x"}); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
}

func TestJobCallsCarryAStageIDTheSeatSweepKeepsOpen(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: jobReply, Delay: 300 * time.Millisecond})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	// While the job runs, its stage id counts as open for the orphan sweep.
	time.Sleep(100 * time.Millisecond)
	ids := c.eng.openJobStages()
	if len(ids) != 1 || ids[0] < jobStageBase {
		t.Fatalf("open job stages = %v", ids)
	}
	waitJob(t, c, st.ID)
	calls := c.fake.CallsFor("worker")
	if len(calls) != 1 || calls[0].Request.Job.Stage != ids[0] {
		t.Fatalf("calls = %+v, want stage %d", calls, ids[0])
	}
	if got := c.eng.openJobStages(); len(got) != 0 {
		t.Fatalf("a finished job still counts as open: %v", got)
	}
}

func TestJobStartsFromTheFreshOriginTip(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	up := t.TempDir()
	gitT(t, up, "clone", "-q", c.repo, ".")
	writeFile(t, up+"/fresh.txt", "new\n")
	gitT(t, up, "add", "-A")
	gitT(t, up, "commit", "-q", "-m", "ahead")
	gitT(t, c.repo, "remote", "add", "origin", up)
	c.fake.Script("worker", runner.Step{Reply: jobReply})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", c.repo, "cat-file", "-e", st.Base+":fresh.txt").Run(); err != nil {
		t.Fatalf("the checkout did not start from origin's tip: %v", err)
	}
	waitJob(t, c, st.ID)
}

func TestJobCanBeCancelled(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Block: true})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := c.eng.CancelJob(context.Background(), st.ID); err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, st.ID); got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("job = %+v", got)
	}
}

func TestCancelRunningVerifyJob(t *testing.T) {
	c := newChainRun(t, []string{"sleep 60"}, chainDefs()[:1])
	st, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main", TimeoutSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if got, _ := c.eng.GetJob(context.Background(), st.ID); got.State == "running" && len(c.eng.openJobStages()) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	if err := c.eng.CancelJob(context.Background(), st.ID); err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, st.ID)
	if got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("job = %+v", got)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("a cancelled verify job ended after %s", el)
	}
}

func queueSpec(c *chainRun, prompt string) JobSpec {
	return JobSpec{Project: c.slug, Prompt: prompt, Base: "main", Queue: true}
}

func TestQueuedJobsRunOneAtATimeInOrder(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	resume(t, c)
	d := 150 * time.Millisecond
	c.fake.Script("worker", runner.Step{Reply: jobReply, Delay: d}, runner.Step{Reply: jobReply, Delay: d}, runner.Step{Reply: jobReply, Delay: d})
	start := time.Now()
	var ids []string
	for _, p := range []string{"first", "second", "third"} {
		st, err := c.eng.StartJob(context.Background(), queueSpec(c, p))
		if err != nil || st.State != "queued" {
			t.Fatalf("enqueue %s = %+v %v", p, st, err)
		}
		ids = append(ids, st.ID)
	}
	for _, id := range ids {
		if got := waitJob(t, c, id); got.State != "done" {
			t.Fatalf("job %s = %+v", id, got)
		}
	}
	if el := time.Since(start); el < 3*d {
		t.Fatalf("three queued jobs finished in %s: they overlapped", el)
	}
	var order []string
	for _, call := range c.fake.CallsFor("worker") {
		order = append(order, call.Prompt)
	}
	if strings.Join(order, ",") != "first,second,third" {
		t.Fatalf("order = %v", order)
	}
}

func TestQueuedFailureDoesNotStopTheQueue(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	resume(t, c)
	c.fake.Script("worker", runner.Step{ErrClass: runner.ErrCrash}, runner.Step{Reply: jobReply})
	a, _ := c.eng.StartJob(context.Background(), queueSpec(c, "a"))
	b, _ := c.eng.StartJob(context.Background(), queueSpec(c, "b"))
	if got := waitJob(t, c, a.ID); got.State != "failed" {
		t.Fatalf("a = %+v", got)
	}
	if got := waitJob(t, c, b.ID); got.State != "done" {
		t.Fatalf("b = %+v", got)
	}
}

func TestQueuedJobCanBeCancelledBeforeItRuns(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true})
	a, _ := c.eng.StartJob(context.Background(), queueSpec(c, "a"))
	b, _ := c.eng.StartJob(context.Background(), queueSpec(c, "b"))
	for i := 0; i < 100; i++ {
		if got, _ := c.eng.GetJob(context.Background(), a.ID); got.State == "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if err := c.eng.CancelJob(context.Background(), b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.eng.GetJob(context.Background(), b.ID); got.State != "failed" || !strings.Contains(got.Error, "cancelled") {
		t.Fatalf("b = %+v", got)
	}
	if err := c.eng.CancelJob(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, c, a.ID)
	if n := len(c.fake.CallsFor("worker")); n != 1 {
		t.Fatalf("the cancelled queued job still ran: %d worker calls", n)
	}
}

func TestQueueWaitsWhileTheEngineIsHeld(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: jobReply})
	c.eng.mu.Lock()
	c.eng.holding = true
	c.eng.mu.Unlock()
	st, _ := c.eng.StartJob(context.Background(), queueSpec(c, "a"))
	time.Sleep(300 * time.Millisecond)
	if got, _ := c.eng.GetJob(context.Background(), st.ID); got.State != "queued" {
		t.Fatalf("a held engine started a queued job: %+v", got)
	}
	c.eng.mu.Lock()
	c.eng.holding = false
	c.eng.mu.Unlock()
	c.eng.jobTick(context.Background())
	if got := waitJob(t, c, st.ID); got.State != "done" {
		t.Fatalf("job = %+v", got)
	}
}

// resume lifts the test engine's start-up hold, the state a running service is in.
func resume(t *testing.T, c *chainRun) {
	t.Helper()
	if err := c.eng.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// jobClock is a settable clock for queue-timeout tests; safe to move while the
// engine's goroutines read it. It starts on a whole millisecond so a job with no
// wait sees a zero wait.
type jobClock struct {
	mu  sync.Mutex
	now time.Time
}

func newJobClock() *jobClock {
	return &jobClock{now: time.UnixMilli(time.Now().UnixMilli())}
}

func (c *jobClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *jobClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func enqueueHeld(t *testing.T, c *chainRun, sp JobSpec) JobStatus {
	t.Helper()
	st, err := c.eng.StartJob(context.Background(), sp)
	if err != nil || st.State != "queued" {
		t.Fatalf("enqueue = %+v %v", st, err)
	}
	return st
}

func releaseAndTick(c *chainRun) {
	c.eng.mu.Lock()
	c.eng.holding = false
	c.eng.mu.Unlock()
	c.eng.jobTick(context.Background())
}

func TestQueuedJobTimesOutWhileWaiting(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Reply: jobReply})
	clk := newJobClock()
	c.eng.deps.Clock = clk.Now
	st := enqueueHeld(t, c, JobSpec{Project: c.slug, Prompt: "a", Base: "main", Queue: true, TimeoutSeconds: 5})
	clk.Advance(5 * time.Second)
	releaseAndTick(c)
	got := waitJob(t, c, st.ID)
	if got.State != "failed" {
		t.Fatalf("job state = %q, want failed", got.State)
	}
	if got.Error != "timed out waiting in the queue" || got.Finished == 0 {
		t.Fatalf("job = %+v", got)
	}
	if n := len(c.fake.CallsFor("worker")); n != 0 {
		t.Fatalf("a job that timed out in the queue still ran: %d worker calls", n)
	}
}

func TestQueuedJobStartsWithTheRemainingTimeout(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Block: true})
	clk := newJobClock()
	c.eng.deps.Clock = clk.Now
	st := enqueueHeld(t, c, JobSpec{Project: c.slug, Prompt: "a", Base: "main", Queue: true, TimeoutSeconds: 5})
	clk.Advance(2600 * time.Millisecond)
	start := time.Now()
	releaseAndTick(c)
	got := waitJob(t, c, st.ID)
	if got.State != "failed" || !strings.Contains(got.Error, "deadline") {
		t.Fatalf("job = %+v", got)
	}
	if n := len(c.fake.CallsFor("worker")); n != 1 {
		t.Fatalf("worker calls = %d, want 1", n)
	}
	if el := time.Since(start); el > 4*time.Second {
		t.Fatalf("a queued job with 2.4s of its 5s timeout left ran for %s", el)
	}
}

// A job that holds a seat lowers the free slots and modelFree of that seat in ownView/newView,
// so the dispatcher gives no build step to the seat while the job holds it.
func TestJobReservesItsSeat(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	if err := c.eng.AddBackend(ctx, "t", store.Backend{Name: "solo", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "m1", MaxConcurrent: 1}}}); err != nil {
		t.Fatal(err)
	}
	c.candidates("global", "", "worker", "solo/m1")
	c.fake.Script("worker", runner.Step{Block: true})
	st, err := c.eng.StartJob(ctx, JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = c.eng.CancelJob(ctx, st.ID)
		waitJob(t, c, st.ID)
	}()
	waitFor(t, "the job to hold solo/m1", func() bool {
		return c.eng.jobLeaseSeat(st.ID) == modelKey("solo", "m1")
	})
	views := []struct {
		name string
		get  func(context.Context) (*view, error)
	}{
		{"ownView", c.eng.ownView},
		{"newView", c.eng.newView},
	}
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range views {
		v, err := tc.get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := v.free["solo"]; got != 0 {
			t.Fatalf("%s free slots on solo = %d, want 0 while the job holds its seat", tc.name, got)
		}
		if got := v.modelFree[modelKey("solo", "m1")]; got != 0 {
			t.Fatalf("%s modelFree solo/m1 = %d, want 0 while the job holds its seat", tc.name, got)
		}
		pk, why := pickWorker(v, p, []store.Candidate{{Role: "worker", Backend: "solo", Model: "m1"}}, nil, 0, workerRequirements{})
		if pk.Backend != "" || !strings.Contains(why, noOneFree) {
			t.Fatalf("%s: pickWorker on the seat the job holds = %+v %q, want the seat busy", tc.name, pk, why)
		}
	}
}

// A job given up on one seat with a cancelled queue-seat.json in its job dir starts fresh on the next
// candidate: the file is removed before the next call and the job succeeds there.
func TestJobGivenUpOnOneSeatRunsOnNext(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	var stale atomic.Bool
	c.fake.Script("worker",
		runner.Step{ErrClass: runner.ErrCrash, Edit: func(req runner.Request) error {
			return os.WriteFile(filepath.Join(req.StageDir, "queue-seat.json"), []byte(`{"cancelled":true}`), 0o600)
		}},
		runner.Step{Reply: jobReply, Edit: func(req runner.Request) error {
			if _, err := os.Stat(filepath.Join(req.StageDir, "queue-seat.json")); err == nil {
				stale.Store(true)
			}
			return nil
		}},
	)
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, c, st.ID)
	if got.State != "done" || got.Backend != "gpu" || got.Model != "m2" {
		t.Fatalf("job = %+v, want done on gpu/m2", got)
	}
	if stale.Load() {
		t.Fatal("the cancelled queue-seat.json was still in the job dir when the next candidate was called")
	}
	if _, err := os.Stat(filepath.Join(c.eng.jobDir(st.ID), "queue-seat.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queue-seat.json after the job = %v, want it removed", err)
	}
	calls := c.fake.CallsFor("worker")
	if len(calls) != 2 || calls[0].Request.Model != "m1" || calls[1].Request.Model != "m2" {
		t.Fatalf("calls = %+v, want gpu/m1 then gpu/m2", calls)
	}
}

// An infrastructure fault retries the job on the next candidate and is reported once when every
// candidate fails; a blocked reply is the job's own reason and is not retried.
func TestJobInfraFaultRetriedElsewhereReportedOnce(t *testing.T) {
	t.Run("infra fault on the first candidate succeeds on the second", func(t *testing.T) {
		c := newChainRun(t, nil, chainDefs()[:1])
		c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
		c.fake.Script("worker", runner.Step{ErrClass: runner.ErrCrash, Err: errors.New("seat fault")}, runner.Step{Reply: jobReply})
		st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
		if err != nil {
			t.Fatal(err)
		}
		got := waitJob(t, c, st.ID)
		if got.State != "done" || got.Backend != "gpu" || got.Model != "m2" {
			t.Fatalf("job = %+v, want done on gpu/m2", got)
		}
		calls := c.fake.CallsFor("worker")
		if len(calls) != 2 || calls[0].Request.Model != "m1" || calls[1].Request.Model != "m2" {
			t.Fatalf("calls = %+v, want gpu/m1 then gpu/m2", calls)
		}
	})
	t.Run("every candidate fails with an infra fault: reported once", func(t *testing.T) {
		c := newChainRun(t, nil, chainDefs()[:1])
		c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
		c.fake.Script("worker",
			runner.Step{ErrClass: runner.ErrCrash, Err: errors.New("seat fault")},
			runner.Step{ErrClass: runner.ErrCrash, Err: errors.New("seat fault")},
		)
		st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
		if err != nil {
			t.Fatal(err)
		}
		got := waitJob(t, c, st.ID)
		if got.State != "failed" {
			t.Fatalf("job = %+v, want failed", got)
		}
		if n := strings.Count(got.Error, "seat fault"); n != 1 {
			t.Fatalf("job error = %q, want the fault reported once, got it %d time(s)", got.Error, n)
		}
		if n := len(c.fake.CallsFor("worker")); n != 2 {
			t.Fatalf("worker calls = %d, want both candidates tried", n)
		}
	})
	t.Run("blocked reply from the first candidate is reported without trying the second", func(t *testing.T) {
		c := newChainRun(t, nil, chainDefs()[:1])
		c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
		c.fake.Script("worker",
			runner.Step{Reply: `{"summary":"stopped","files_changed":[],"blocked":"needs a decision"}`},
			runner.Step{Reply: jobReply},
		)
		st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
		if err != nil {
			t.Fatal(err)
		}
		got := waitJob(t, c, st.ID)
		if got.State != "failed" || !strings.Contains(got.Error, "blocked") || !strings.Contains(got.Error, "needs a decision") {
			t.Fatalf("job = %+v, want failed with the blocked reply reported", got)
		}
		calls := c.fake.CallsFor("worker")
		if len(calls) != 1 || calls[0].Request.Model != "m1" {
			t.Fatalf("calls = %+v, want only gpu/m1", calls)
		}
	})
}

func TestQueuedJobWithoutWaitKeepsItsTimeout(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Reply: jobReply})
	clk := newJobClock()
	c.eng.deps.Clock = clk.Now
	st := enqueueHeld(t, c, JobSpec{Project: c.slug, Prompt: "a", Base: "main", Queue: true, TimeoutSeconds: 2})
	start := time.Now()
	releaseAndTick(c)
	got := waitJob(t, c, st.ID)
	if got.State != "failed" || !strings.Contains(got.Error, "deadline") {
		t.Fatalf("queued job = %+v", got)
	}
	if el := time.Since(start); el < 1500*time.Millisecond || el > 5*time.Second {
		t.Fatalf("a queued job with no wait kept %s instead of its full 2s timeout", el)
	}
	direct, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "b", Base: "main", TimeoutSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	if dg := waitJob(t, c, direct.ID); dg.State != "done" || dg.Backend != "gpu" || dg.Model != "m1" {
		t.Fatalf("direct job = %+v", dg)
	}
}
