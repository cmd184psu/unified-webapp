package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestQA2RecoveryProof(t *testing.T) {
	for _, tc := range []struct {
		name, edited string
	}{
		{"unchanged", ""},
		{"target", "T2"},
		{"dependency", "T1"},
		{"unrelated", "T3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proveQueueRecovery(t, tc.edited)
		})
	}
}

func proveQueueRecovery(t *testing.T, edited string) {
	ctx := context.Background()
	defs := chainDefs()
	for i := range defs {
		defs[i].FilesTouched = []string{defs[i].Key + ".txt"}
	}
	c := newChainRun(t, nil, defs)
	approved := model.EffortQueueAppr
	if _, err := c.st.UpdateEffort(ctx, "test", c.effort, store.EffortPatch{Status: &approved}); err != nil {
		t.Fatal(err)
	}
	c.script(2, reviewPass, nil)
	if err := c.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	runOne := func() {
		t.Helper()
		if err := c.eng.Runs().RunOne(ctx, "test", c.slug); err != nil {
			t.Fatal(err)
		}
	}
	waitAttempt := func(task, count int, outcome string) model.Attempt {
		t.Helper()
		var latest model.Attempt
		waitFor(t, fmt.Sprintf("attempt %d for %s ends %s", count, defs[task].Key, outcome), func() bool {
			all := c.attempts(task)
			if len(all) != count {
				return false
			}
			latest = all[count-1]
			return latest.Outcome == outcome
		})
		return latest
	}
	waitPaused := func() {
		t.Helper()
		waitFor(t, "run-one drained", func() bool {
			return c.eng.Runs().State(c.slug) == model.RunPaused
		})
	}
	workerCalls := func() int {
		n := 0
		for _, call := range c.fake.CallsFor("worker") {
			if filepath.Base(call.Request.Workdir) == "T2" {
				n++
			}
		}
		return n
	}
	runOne()
	waitAttempt(0, 1, model.OutcomePassed)
	waitPaused()
	effort, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	before := gitT(t, c.repo, "rev-parse", effort.IntegrationBranch)
	old, err := c.st.GetQueue(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}

	reviewerEntered := make(chan struct{})
	releaseReviewer := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(releaseReviewer) }) }
	defer release()
	c.fake.Script("reviewer", runner.Step{
		Reply: reviewPass,
		Match: func(r runner.Request) bool { return filepath.Base(r.Workdir) == "T2" },
		Edit: func(r runner.Request) error {
			close(reviewerEntered)
			select {
			case <-releaseReviewer:
				return nil
			case <-time.After(10 * time.Second):
				return errors.New("test did not release reviewer")
			}
		},
	})
	runOne()
	select {
	case <-reviewerEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("target never reached native review")
	}
	if edited == "" {
		release()
		waitAttempt(1, 1, model.OutcomePassed)
		waitPaused()
		if workerCalls() != 1 {
			t.Fatal("unchanged control repeated work")
		}
		return
	}
	def := defs[slices.IndexFunc(defs, func(d model.TaskDef) bool { return d.Key == edited })]
	def.Prompt += " approved clarification"
	draft, err := c.eng.EditTask(ctx, "test", c.effort, def)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Status != model.QueueDraft || draft.Hash == old.Hash {
		t.Fatalf("edit did not invalidate old approval: status=%s; hash changed=%v", draft.Status, draft.Hash != old.Hash)
	}
	if _, err := c.st.ApprovedQueueHash(ctx, c.effort); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("draft has an approved hash: %v", err)
	}
	if _, err := c.eng.ApproveQueue(ctx, "test", c.effort, old.Hash); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("obsolete approval was not rejected: %v", err)
	}
	newQueue, err := c.eng.ApproveQueue(ctx, "test", c.effort, draft.Hash)
	if err != nil || newQueue.Status != model.QueueApproved || newQueue.Hash != draft.Hash {
		t.Fatalf("new approval was not pinned: status=%s err=%v", newQueue.Status, err)
	}
	release()
	if edited == "T3" {
		// Stage invalidation is scoped to effective inputs: an edit to a task the
		// target neither is nor depends on leaves its in-flight review valid.
		waitAttempt(1, 1, model.OutcomePassed)
		waitPaused()
		if workerCalls() != 1 {
			t.Fatal("an unrelated edit repeated work")
		}
		return
	}
	discarded := waitAttempt(1, 1, model.OutcomeAbandoned)
	waitPaused()
	stages, err := c.st.ListAttemptStages(ctx, discarded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 3 ||
		stages[0].Role != "worker" || stages[0].Outcome != OutcomePass ||
		stages[1].Role != "verify" || !verifyPassed(stages[1]) ||
		stages[2].Role != "reviewer" || stages[2].Outcome != OutcomeDiscarded ||
		stages[2].QueueHash != old.Hash {
		t.Fatal("old chain must stop at the stale review after a green verify")
	}
	if after := gitT(t, c.repo, "rev-parse", effort.IntegrationBranch); after != before {
		t.Fatal("stale review changed integration")
	}
	if len(c.attempts(2)) != 0 {
		t.Fatal("unrelated task ran during target's run-one")
	}
	if workerCalls() != 1 {
		t.Fatal("a worker ran before recovery was admitted")
	}
	const expectedPatch = "work of T2\n"
	readPatch := func(worktree string) error {
		got, err := os.ReadFile(filepath.Join(worktree, "T2.txt"))
		if err != nil {
			return err
		}
		if string(got) != expectedPatch {
			return errors.New("retained patch differs from original worker output")
		}
		return nil
	}
	if err := readPatch(discarded.Worktree); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{
		Reply: workerOK,
		Match: func(r runner.Request) bool { return filepath.Base(r.Workdir) == "T2" },
		Edit: func(r runner.Request) error {
			return readPatch(r.Workdir)
		},
	})
	runOne()
	accepted := waitAttempt(1, 2, model.OutcomePassed)
	waitPaused()
	if accepted.Worktree != discarded.Worktree || workerCalls() != 2 {
		t.Fatal("native retry should retain the patch but call the worker again")
	}
	stages, err = c.st.ListAttemptStages(ctx, accepted.ID)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, st := range stages {
		roles = append(roles, st.Role)
		if st.QueueHash != newQueue.Hash || st.Outcome != OutcomePass {
			t.Fatalf("retry %s lacks a fresh approved pass: %s", st.Role, st.Outcome)
		}
	}
	if !slices.Equal(roles, []string{"worker", "verify", "reviewer", "merge"}) {
		t.Fatalf("retry roles = %v", roles)
	}
	if got := gitT(t, c.repo, "show", effort.IntegrationBranch+":T2.txt"); got+"\n" != expectedPatch {
		t.Fatal("accepted merge lost retained work")
	}
	t.Log("old review discarded without merge; obsolete approval rejected; second worker reused bytes before fresh verify, review and merge")
}
