package engine

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (c *chainRun) addAccountBackend(name, account string, models ...string) {
	c.t.Helper()
	b := store.Backend{Name: name, Host: "http://127.0.0.1:11434", APIType: "ollama", Account: account, Slots: 1}
	for _, m := range models {
		b.Models = append(b.Models, store.BackendModel{Model: m})
	}
	if err := c.st.CreateBackend(context.Background(), "t", b); err != nil {
		c.t.Fatal(err)
	}
}

func setJobLimits(t *testing.T, c *chainRun, perAccount, node int) {
	t.Helper()
	patch := map[string]string{}
	if perAccount > 0 {
		patch["job_per_account_limit"] = strconv.Itoa(perAccount)
	}
	if node > 0 {
		patch["job_node_limit"] = strconv.Itoa(node)
	}
	if err := c.st.UpdateSettings(context.Background(), "t", patch); err != nil {
		t.Fatal(err)
	}
}

func jobSpecFor(c *chainRun, prompt, backend, model string) JobSpec {
	return JobSpec{Project: c.slug, Prompt: prompt, Base: "main", Queue: true, Backend: backend, Model: model}
}

func jobState(t *testing.T, c *chainRun, id string) JobStatus {
	t.Helper()
	st, err := c.eng.GetJob(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func waitJobState(t *testing.T, c *chainRun, id, want string) JobStatus {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		st := jobState(t, c, id)
		if st.State == want {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s never reached state %q (last %+v)", id, want, jobState(t, c, id))
	return JobStatus{}
}

func cancelRunningJobs(t *testing.T, c *chainRun, ids []string) {
	t.Helper()
	for _, id := range ids {
		if st := jobState(t, c, id); st.State == "running" {
			if err := c.eng.CancelJob(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range ids {
		waitJob(t, c, id)
	}
}

// Four queued jobs run at once on four free seats; the fifth waits until one
// of the four finishes.
func TestJobConcurrentFourAtOnceAndFifthWaits(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addAccountBackend("b1", "", "m1")
	c.addAccountBackend("b2", "", "m1")
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2", "b1/m1", "b2/m1")
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true})

	var ids []string
	for i := 0; i < 5; i++ {
		st, err := c.eng.StartJob(context.Background(), queueSpec(c, fmt.Sprintf("p%d", i)))
		if err != nil || st.State != "queued" {
			t.Fatalf("enqueue %d = %+v %v", i, st, err)
		}
		ids = append(ids, st.ID)
	}
	waitFor(t, "four queued jobs running", func() bool {
		n := 0
		for _, id := range ids {
			if jobState(t, c, id).State == "running" {
				n++
			}
		}
		return n == 4
	})
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, ids[4]); got.State != "queued" {
		t.Fatalf("fifth job = %+v, want queued while four run", got)
	}
	var cancelID string
	for _, id := range ids[:4] {
		if jobState(t, c, id).State == "running" {
			cancelID = id
			break
		}
	}
	if err := c.eng.CancelJob(context.Background(), cancelID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, ids[4], "running")
	cancelRunningJobs(t, c, ids)
}

// Two backends with the same account label share the per-account limit; an
// unlabelled backend counts as its own account and is not held back.
func TestJobPerAccountLimitSharedByLabelButNotUnlabelled(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addAccountBackend("a", "shared", "m1")
	c.addAccountBackend("b", "shared", "m1")
	c.addAccountBackend("c", "", "m1")
	setJobLimits(t, c, 1, 10)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true})

	a, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "a", "a", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "b", "b", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	cc, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "c", "c", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, a.ID, "running")
	waitJobState(t, c, cc.ID, "running")
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, b.ID); got.State != "queued" {
		t.Fatalf("job on the same account label = %+v, want queued", got)
	}
	if err := c.eng.CancelJob(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, b.ID, "running")
	cancelRunningJobs(t, c, []string{a.ID, b.ID, cc.ID})
}

// The node limit holds across different accounts.
func TestJobNodeLimitHoldsAcrossAccounts(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addAccountBackend("a", "acct-a", "m1")
	c.addAccountBackend("b", "acct-b", "m1")
	c.addAccountBackend("c", "acct-c", "m1")
	setJobLimits(t, c, 10, 2)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true})

	a, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "a", "a", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "b", "b", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	cc, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "c", "c", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two jobs running under the node limit", func() bool {
		n := 0
		for _, id := range []string{a.ID, b.ID, cc.ID} {
			if jobState(t, c, id).State == "running" {
				n++
			}
		}
		return n == 2
	})
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, cc.ID); got.State != "queued" {
		t.Fatalf("third job = %+v, want queued under node limit 2", got)
	}
	if err := c.eng.CancelJob(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, cc.ID, "running")
	cancelRunningJobs(t, c, []string{a.ID, b.ID, cc.ID})
}

// A job blocked by a full account does not block a younger job on another
// account.
func TestJobBlockedOnFullAccountDoesNotBlockYoungerOnAnother(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addAccountBackend("a", "acct-a", "m1")
	c.addAccountBackend("b", "acct-b", "m1")
	setJobLimits(t, c, 1, 10)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true}, runner.Step{Block: true})

	first, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "first", "a", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, first.ID, "running")
	blocked, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "blocked", "a", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	younger, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "younger", "b", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, younger.ID, "running")
	time.Sleep(150 * time.Millisecond)
	if got := jobState(t, c, blocked.ID); got.State != "queued" {
		t.Fatalf("blocked job = %+v, want queued", got)
	}
	cancelRunningJobs(t, c, []string{first.ID, blocked.ID, younger.ID})
}

// When the first-choice account is full, the job tries the next candidate in
// the existing pick order before waiting.
func TestJobFullFirstChoiceAccountFallsThroughToNextCandidate(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addAccountBackend("a", "shared", "m1")
	c.addAccountBackend("b", "shared", "m1")
	c.addAccountBackend("c", "own", "m1")
	c.candidates("global", "", "worker", "a/m1", "c/m1")
	setJobLimits(t, c, 1, 10)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true})

	first, err := c.eng.StartJob(context.Background(), jobSpecFor(c, "first", "a", "m1"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, first.ID, "running")
	second, err := c.eng.StartJob(context.Background(), queueSpec(c, "second"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, second.ID, "running")
	waitFor(t, "second job call on backend c", func() bool {
		calls := c.fake.CallsFor("worker")
		return len(calls) == 2 && calls[1].Request.Backend.Name == "c"
	})
	cancelRunningJobs(t, c, []string{first.ID, second.ID})
}

// Cancelling a running job frees its place for the next queued job.
func TestJobCancelFreesPlace(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	setJobLimits(t, c, 10, 1)
	resume(t, c)
	c.fake.Script("worker", runner.Step{Block: true}, runner.Step{Block: true})

	first, err := c.eng.StartJob(context.Background(), queueSpec(c, "first"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, first.ID, "running")
	second, err := c.eng.StartJob(context.Background(), queueSpec(c, "second"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := jobState(t, c, second.ID); got.State != "queued" {
		t.Fatalf("second job = %+v, want queued", got)
	}
	if err := c.eng.CancelJob(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, second.ID, "running")
	cancelRunningJobs(t, c, []string{first.ID, second.ID})
}

// A seat whose screen shows it is in use elsewhere is released and the job moves
// on to the next candidate, like a busy seat.
func TestJobInUseSeatMovesOnToTheNextCandidate(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.candidates("global", "", "worker", "gpu/m1", "gpu/m2")
	c.fake.Script("worker", runner.Step{ErrClass: runner.ErrSeatInUse}, runner.Step{Reply: jobReply})
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Prompt: "x", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, c, st.ID); got.State != "done" || got.Model != "m2" {
		t.Fatalf("job = %+v", got)
	}
}

// A failed job frees its place for the next queued job.
func TestJobFailureFreesPlace(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	setJobLimits(t, c, 10, 1)
	resume(t, c)
	c.fake.Script("worker", runner.Step{ErrClass: runner.ErrCrash, Delay: 200 * time.Millisecond}, runner.Step{Block: true})

	first, err := c.eng.StartJob(context.Background(), queueSpec(c, "first"))
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, c, first.ID, "running")
	second, err := c.eng.StartJob(context.Background(), queueSpec(c, "second"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := jobState(t, c, second.ID); got.State != "queued" {
		t.Fatalf("second job = %+v, want queued", got)
	}
	waitJobState(t, c, first.ID, "failed")
	waitJobState(t, c, second.ID, "running")
	cancelRunningJobs(t, c, []string{first.ID, second.ID})
}
