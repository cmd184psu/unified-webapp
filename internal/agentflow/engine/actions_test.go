package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// haltedRun builds a run whose first task is stuck: it changes nothing twice,
// so verify fails with the same fingerprint at stuck_threshold 2.
func haltedRun(t *testing.T, defs []model.TaskDef) *chainRun {
	t.Helper()
	c := newChainRun(t, nil, defs)
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK})
	if got := c.runAttempts(2); got[1] != model.StatusStuck {
		t.Fatalf("setup: status = %s, want stuck", got[1])
	}
	return c
}

func (c *chainRun) event(subjectType string, id int64, action string) (store.Event, bool) {
	c.t.Helper()
	evs, err := c.st.ListEvents(context.Background(), subjectType, strconv.FormatInt(id, 10), 100)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Action == action {
			return ev, true
		}
	}
	return store.Event{}, false
}

func (c *chainRun) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (c *chainRun) branchExists(name string) bool {
	return gitT(c.t, c.repo, "branch", "--list", name) != ""
}

// AT9, ST4, AC-QA2 (edit half): every operator action on halted work has its
// status effect and writes an events row naming the actor.
func TestC9_ActionsChangeStatusAndAreAudited(t *testing.T) {
	ctx := context.Background()
	taskBranch := func(c *chainRun) string { return gitsvc.TaskBranch(effortName(c.effort), "T1") }
	rows := []struct {
		name                     string
		defs                     []model.TaskDef
		halt                     bool
		act                      func(c *chainRun) error
		subject, action          string
		subjectID                func(c *chainRun) int64
		check                    func(t *testing.T, c *chainRun)
		worktreeKept, branchKept bool
	}{
		{
			name: "retry keeps the worktree", defs: chainDefs()[:1], halt: true,
			act:     func(c *chainRun) error { return c.eng.Retry(ctx, "alice", c.tasks[0].ID, false) },
			subject: "task", action: "task.reset", subjectID: func(c *chainRun) int64 { return c.tasks[0].ID },
			check: func(t *testing.T, c *chainRun) {
				if st := c.taskStatus(); st != model.StatusReady {
					t.Fatalf("status = %s, want ready", st)
				}
				if r := c.task0().WaitingReason; r != "" {
					t.Fatalf("waiting reason = %q", r)
				}
			},
			worktreeKept: true, branchKept: true,
		},
		{
			name: "clean retry removes worktree, branch and base commit", defs: chainDefs()[:1], halt: true,
			act:     func(c *chainRun) error { return c.eng.Retry(ctx, "alice", c.tasks[0].ID, true) },
			subject: "task", action: "task.reset", subjectID: func(c *chainRun) int64 { return c.tasks[0].ID },
			check: func(t *testing.T, c *chainRun) {
				if st := c.taskStatus(); st != model.StatusReady {
					t.Fatalf("status = %s, want ready", st)
				}
				if !c.exists(c.eng.baseCommitFile(c.tasks[0].ID)) {
					t.Fatal("base_commit missing after a clean retry")
				}
				// The first attempt after a clean retry is a normal one again.
				c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
				c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
				if err := c.eng.Runs().RunOne(ctx, "t", c.slug); err != nil {
					t.Fatal(err)
				}
				waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
				if as := c.attempts(0); len(as) != 3 || as[2].Kind != model.AttemptNormal {
					t.Fatalf("attempts = %+v", as)
				}
			},
			worktreeKept: true, branchKept: true,
		},
		{
			name: "override unblocks the dependent", defs: chainDefs()[:2], halt: true,
			act:     func(c *chainRun) error { return c.eng.Override(ctx, "alice", c.tasks[0].ID, "fixed by hand", "") },
			subject: "task", action: "task.override", subjectID: func(c *chainRun) int64 { return c.tasks[0].ID },
			check: func(t *testing.T, c *chainRun) {
				set, _ := c.st.EffectiveSettings(ctx, c.slug)
				st, err := c.st.TaskStatuses(ctx, c.effort, c.eng.limitsFor(set))
				if err != nil || st["T1"] != model.StatusOverridden || st["T2"] != model.StatusReady {
					t.Fatalf("statuses = %v (%v)", st, err)
				}
			},
		},
		{
			name: "override of the last open task completes the effort", defs: chainDefs()[:1], halt: true,
			act:     func(c *chainRun) error { return c.eng.Override(ctx, "alice", c.tasks[0].ID, "fixed by hand", "") },
			subject: "task", action: "task.override", subjectID: func(c *chainRun) int64 { return c.tasks[0].ID },
			check: func(t *testing.T, c *chainRun) {
				if ef, err := c.st.GetEffort(ctx, c.effort); err != nil || ef.Status != model.EffortComplete {
					t.Fatalf("effort = %+v (%v)", ef, err)
				}
			},
		},
		{
			name: "edit in an approved queue returns it to draft", defs: chainDefs()[:1],
			act: func(c *chainRun) error {
				def := c.tasks[0].TaskDef
				def.Prompt = "do it differently"
				q, err := c.eng.EditTask(ctx, "alice", c.effort, def)
				if err == nil && q.Status != model.QueueDraft {
					err = errors.New("queue is " + q.Status)
				}
				return err
			},
			subject: "effort", action: "queue.edit_task", subjectID: func(c *chainRun) int64 { return c.effort },
			check: func(t *testing.T, c *chainRun) {
				if _, err := c.st.ApprovedQueueHash(ctx, c.effort); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("approved hash after edit: %v", err)
				}
			},
		},
		{
			name: "abandon removes the effort's worktrees and branches", defs: chainDefs()[:1], halt: true,
			act:     func(c *chainRun) error { return c.eng.AbandonEffort(ctx, "alice", c.effort) },
			subject: "effort", action: "effort.abandon", subjectID: func(c *chainRun) int64 { return c.effort },
			check: func(t *testing.T, c *chainRun) {
				if ef, err := c.st.GetEffort(ctx, c.effort); err != nil || ef.Status != model.EffortAbandoned {
					t.Fatalf("effort = %+v (%v)", ef, err)
				}
				if _, err := c.st.ActiveEffort(ctx, c.slug); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("active effort after abandon: %v", err)
				}
				if st := c.eng.Runs().State(c.slug); st != model.RunStopped {
					t.Fatalf("run state = %s", st)
				}
				if c.branchExists("af/effort-" + effortName(c.effort)) {
					t.Fatal("integration branch survived")
				}
				if c.exists(c.eng.deps.Git.WorktreeRoot() + "/" + c.slug + "/" + effortName(c.effort) + "/_integration") {
					t.Fatal("integration worktree survived")
				}
			},
		},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			var c *chainRun
			if r.halt {
				c = haltedRun(t, r.defs)
			} else {
				c = newChainRun(t, nil, r.defs)
			}
			wt := ""
			if r.halt {
				wt = c.attempts(0)[0].Worktree
				if !c.exists(wt) || !c.branchExists(taskBranch(c)) {
					t.Fatal("setup: halted task has no worktree or branch")
				}
			}
			if err := r.act(c); err != nil {
				t.Fatal(err)
			}
			ev, ok := c.event(r.subject, r.subjectID(c), r.action)
			if !ok || ev.Actor != "alice" {
				t.Fatalf("%s event = %+v, found %v", r.action, ev, ok)
			}
			if r.halt && r.action != "effort.abandon" && r.worktreeKept != (c.exists(wt) && c.branchExists(taskBranch(c))) {
				t.Fatalf("worktree kept = %v, want %v", c.exists(wt), r.worktreeKept)
			}
			if r.halt && r.action == "effort.abandon" && (c.exists(wt) || c.branchExists(taskBranch(c))) {
				t.Fatal("task worktree or branch survived an abandon")
			}
			r.check(t, c)
		})
	}
}

// Abandon cleanup: an abandoned effort runs the same cleanup pass as a merged
// one, including its branches and worktrees.
func TestC9_AbandonEffortRunsCleanup(t *testing.T) {
	ctx := context.Background()
	c := haltedRun(t, chainDefs()[:1])
	wt := c.attempts(0)[0].Worktree
	taskBranch := "af-task/effort-" + effortName(c.effort) + "/T1"
	if err := c.eng.AbandonEffort(ctx, "alice", c.effort); err != nil {
		t.Fatal(err)
	}
	if ef, err := c.st.GetEffort(ctx, c.effort); err != nil || ef.Status != model.EffortAbandoned {
		t.Fatalf("effort = %+v (%v)", ef, err)
	}
	if c.exists(wt) || c.branchExists(taskBranch) {
		t.Fatal("task worktree or branch survived abandon cleanup")
	}
	if c.exists(c.eng.deps.Git.WorktreeRoot() + "/" + c.slug + "/" + effortName(c.effort) + "/_integration") {
		t.Fatal("integration worktree survived abandon cleanup")
	}
}

// Abandon cleanup honours cleanup_after_merge: when it is off the pass is
// skipped and recorded as cleanup.skipped.
func TestC9_AbandonEffortCleanupSkippedWhenOff(t *testing.T) {
	ctx := context.Background()
	c := haltedRun(t, chainDefs()[:1])
	if err := c.st.UpdateSettings(ctx, "t", map[string]string{"cleanup_after_merge": "off", "cleaner_mode": "live"}); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.AbandonEffort(ctx, "alice", c.effort); err != nil {
		t.Fatal(err)
	}
	var cnt int
	if err := c.st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE subject_type='effort' AND subject_id=? AND action=?`, strconv.FormatInt(c.effort, 10), eventCleanupSkipped).Scan(&cnt); err != nil || cnt == 0 {
		t.Fatalf("cleanup.skipped event missing: cnt=%d err=%v", cnt, err)
	}
}

// A second abandon changes nothing: the pass is idempotent.
func TestC9_AbandonEffortSecondChangesNothing(t *testing.T) {
	ctx := context.Background()
	c := haltedRun(t, chainDefs()[:1])
	if err := c.eng.AbandonEffort(ctx, "alice", c.effort); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.AbandonEffort(ctx, "alice", c.effort); err != nil {
		t.Fatalf("second abandon: %v", err)
	}
	if ef, err := c.st.GetEffort(ctx, c.effort); err != nil || ef.Status != model.EffortAbandoned {
		t.Fatalf("effort = %+v (%v)", ef, err)
	}
}

// AT9: only halted tasks can be retried or overridden.
func TestC9_ActionsRefuseTasksThatAreNotHalted(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	ctx := context.Background()
	if err := c.eng.Retry(ctx, "alice", c.tasks[0].ID, false); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Retry = %v, want ErrConflict", err)
	}
	if err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "x", ""); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Override = %v, want ErrConflict", err)
	}
}

// Override with deliver merges a clean, already verified commit.
func TestC9_OverrideDeliversVerifiedWork(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:2])
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
	got := c.runAttempts(2)
	if len(got) < 2 || got[1] != model.StatusExhausted {
		t.Fatalf("statuses = %v, want exhausted", got)
	}
	// Make the last attempt's tree a clean, already verified commit: commit the
	// verified work out of band so HEAD moves and the tree is clean.
	lastAtt := c.attempts(0)[len(c.attempts(0))-1]
	wt := lastAtt.Worktree
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "verified work")
	// Recompute and persist the verify stage's input hash for the committed tree.
	stages, err := c.st.ListAttemptStages(ctx, lastAtt.ID)
	if err != nil {
		t.Fatal(err)
	}
	lastVerifyIdx := -1
	for i, st := range stages {
		if st.Role == "verify" {
			lastVerifyIdx = i
		}
	}
	if lastVerifyIdx < 0 {
		t.Fatal("no verify stage")
	}
	vs := stages[lastVerifyIdx]
	cur, err := c.eng.stageInputHash(ctx, c.slug, vs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.DB().ExecContext(ctx, `UPDATE stages SET input_hash = ? WHERE id = ?`, cur, vs.ID); err != nil {
		t.Fatal(err)
	}

	// Stop the project before delivering: the delivery merge must still finish
	// and unblock the dependent even on a stopped run.
	if err := c.eng.Runs().Stop(ctx, "t", c.slug); err != nil {
		t.Fatal(err)
	}
	// Override with deliver should queue the merge; wait for it to land.
	if err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "deliver the work", "deliver"); err != nil {
		t.Fatalf("Override with deliver = %v", err)
	}
	waitFor(t, "delivered file", func() bool {
		ef, err := c.st.GetEffort(ctx, c.effort)
		if err != nil {
			return false
		}
		out, err := exec.Command("git", "-c", "user.name=u", "-c", "user.email=u@example.com", "-C", c.repo, "show", ef.IntegrationBranch+":T1.txt").CombinedOutput()
		if err != nil {
			return false
		}
		return strings.Contains(string(out), "work of T1")
	})
	// Normal attempt completion: the attempt closes as passed.
	waitFor(t, "attempt closed", func() bool {
		as := c.attempts(0)
		return len(as) > 0 && as[len(as)-1].Outcome != ""
	})
	as := c.attempts(0)
	last := as[len(as)-1]
	if last.Outcome != model.OutcomePassed {
		t.Fatalf("last attempt outcome = %q, want passed", last.Outcome)
	}
	// Dependent becomes ready after the merge.
	set, _ := c.st.EffectiveSettings(ctx, c.slug)
	st, err := c.st.TaskStatuses(ctx, c.effort, c.eng.limitsFor(set))
	if err != nil {
		t.Fatal(err)
	}
	if st[c.tasks[1].Key] != model.StatusReady {
		t.Fatalf("dependent status = %v, want ready", st[c.tasks[1].Key])
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	content := gitT(t, c.repo, "show", ef.IntegrationBranch+":T1.txt")
	if !strings.Contains(content, "work of T1") {
		t.Fatalf("delivered file content = %q, want work of T1", content)
	}
}

// Override deliver refuses when prerequisites are not met.
func TestC9_OverrideDeliverRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("no passing verification", func(t *testing.T) {
		c := haltedRun(t, chainDefs()[:1])
		err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "manual", "deliver")
		if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "delivery requires a passing verification") {
			t.Fatalf("no-pass deliver = %v, want ErrConflict naming passing verification", err)
		}
	})
	t.Run("dirty worktree", func(t *testing.T) {
		c := newChainRun(t, nil, chainDefs()[:2])
		c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
		c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
		c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
		got := c.runAttempts(2)
		if len(got) < 2 || got[1] != model.StatusExhausted {
			t.Fatalf("statuses = %v, want exhausted", got)
		}
		err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "manual", "deliver")
		if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "delivery requires a clean worktree") {
			t.Fatalf("dirty deliver = %v, want ErrConflict naming a clean worktree", err)
		}
	})
	t.Run("clean HEAD differs from verified input", func(t *testing.T) {
		c := newChainRun(t, nil, chainDefs()[:2])
		c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
		c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
		c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
		got := c.runAttempts(2)
		if len(got) < 2 || got[1] != model.StatusExhausted {
			t.Fatalf("statuses = %v, want exhausted", got)
		}
		lastAtt := c.attempts(0)[len(c.attempts(0))-1]
		wt := lastAtt.Worktree
		gitT(t, wt, "add", "-A")
		gitT(t, wt, "commit", "-q", "-m", "verified work")
		err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "manual", "deliver")
		if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "delivery requires HEAD to be the verified commit") {
			t.Fatalf("head mismatch deliver = %v, want ErrConflict naming the verified commit", err)
		}
	})
}

// Override with undelivered work and a dependent refuses without an action.
func TestC9_OverrideRefusesUndeliveredWorkWithoutAction(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:2])
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
	got := c.runAttempts(2)
	if len(got) < 2 || got[1] != model.StatusExhausted {
		t.Fatalf("statuses = %v, want exhausted", got)
	}
	// A reason-only call must not treat the reason as an action, even when it
	// contains an action word. Without an explicit action and with a dependent,
	// the override must still be refused.
	if err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "skip manually", ""); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Override = %v, want ErrConflict", err)
	}
	if err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "manual", "skip"); err != nil {
		t.Fatal(err)
	}
	// dependent prompt shows the marker
	dep, err := c.st.GetTask(ctx, c.tasks[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dep.Prompt, "work not delivered") {
		t.Fatalf("dependent prompt lacks marker: %q", dep.Prompt)
	}
	// progress shows the marker
	entries, err := c.st.ListProgress(ctx, c.tasks[0].ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if strings.Contains(e, "work not delivered") {
			found = true
		}
	}
	if !found {
		t.Fatalf("progress lacks marker: %v", entries)
	}
	// The marker reaches the release notes file.
	p, err := c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.eng.ensureIntegration(ctx, p, c.effort); err != nil {
		t.Fatal(err)
	}
	ef, err = c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	p, err = c.st.GetProject(ctx, c.slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.eng.writeReleaseNotes(ctx, p, ef); err != nil {
		t.Fatal(err)
	}
	notes := gitT(t, c.repo, "show", ef.IntegrationBranch+":docs/releases/"+releaseNotesFileName(ef))
	if !strings.Contains(notes, "work not delivered") {
		t.Fatalf("release notes lack marker: %q", notes)
	}
}

// Override with cancel leaves task and work unchanged.
func TestC9_OverrideCancelLeavesState(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:2])
	c.setLimits(map[string]string{"max_attempts": "2", "stuck_threshold": "2"})
	c.fake.Script("worker", runner.Step{Reply: workerOK}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: `{"verdict":"repair","summary":"no","issues":[{"description":"wrong","severity":"major"}],"repair_prompt":"fix it"}`})
	got := c.runAttempts(2)
	if len(got) < 2 || got[1] != model.StatusExhausted {
		t.Fatalf("statuses = %v, want exhausted", got)
	}
	// capture branch tip and worktree before
	tb := gitsvc.TaskBranch(effortName(c.effort), "T1")
	beforeBranch := gitT(t, c.repo, "rev-parse", tb)
	beforeWorktree := c.attempts(0)[0].Worktree
	// cancel should not change status, branch or worktree
	if err := c.eng.Override(ctx, "alice", c.tasks[0].ID, "manual", "cancel"); err != nil {
		t.Fatalf("Override cancel = %v", err)
	}
	set, _ := c.st.EffectiveSettings(ctx, c.slug)
	st, err := c.st.TaskStatuses(ctx, c.effort, c.eng.limitsFor(set))
	if err != nil {
		t.Fatal(err)
	}
	if st[c.tasks[0].Key] != model.StatusExhausted {
		t.Fatalf("task status = %v, want exhausted (unchanged)", st[c.tasks[0].Key])
	}
	afterBranch := gitT(t, c.repo, "rev-parse", tb)
	if beforeBranch != afterBranch {
		t.Fatalf("branch changed: %s -> %s", beforeBranch, afterBranch)
	}
	if !c.exists(beforeWorktree) {
		t.Fatalf("cancel should have kept the worktree")
	}
}
