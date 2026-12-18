package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

const (
	reviewPhasePlayers1 = `{"verdict":"repair","summary":"no","issues":[{"description":"PhasePlayers is never enabled after the players step","severity":"major","file":"src/engine/turn.go","line":40}],"repair_prompt":"enable PhasePlayers"}`
	reviewPhasePlayers2 = `{"verdict":"repair","summary":"still no","issues":[{"description":"the players step still never enables PhasePlayers","severity":"major","file":"src/engine/turn.go","line":44}],"repair_prompt":"enable it"}`
	resolverClarify     = `{"decision":"override_finding","reason":"PhasePlayers can only be enabled by the last players sub-step, which task T011 writes.","evidence":["src/engine/turn.go:40","EngineTests/TurnTests.cs:88"],"finding":"PhasePlayers is never enabled after the players step"}`
)

func TestSameFinding(t *testing.T) {
	a := schema.Issue{File: "src/engine/turn.go", Line: 40, Description: "PhasePlayers is never enabled after the players step"}
	b := schema.Issue{File: "src/engine/turn.go", Line: 44, Description: "the players step still never enables PhasePlayers"}
	if !sameFinding(a, b) {
		t.Fatal("the same finding in other words")
	}
	if sameFinding(a, schema.Issue{File: "src/engine/turn.go", Line: 200, Description: a.Description}) {
		t.Fatal("a line far away is another finding")
	}
	if sameFinding(a, schema.Issue{File: "src/engine/turn.go", Line: 41, Description: "the save loader drops the truce counter"}) {
		t.Fatal("other words are another finding")
	}
}

func TestAttentionClearsResolverNoticeWhenTaskResumes(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	task := c.tasks[0]
	prior, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishAttempt(ctx, prior.ID, model.OutcomeBlocked, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.noteEffort(ctx, "test", eventTaskResolved, c.effort, resolvedEvent{
		Task: task.Key, AfterAttempt: prior.ID, Decision: "escalate", Reason: "needs input",
	}); err != nil {
		t.Fatal(err)
	}
	effort, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	effort.Status = model.EffortRunning
	limits := model.Limits{}
	notices := func() int {
		t.Helper()
		items, err := c.eng.effortAttention(ctx, c.slug, effort, limits)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, item := range items {
			if item.Task == task.Key && item.Kind == "task_resolved" {
				count++
			}
		}
		return count
	}
	if got := notices(); got != 1 {
		t.Fatalf("halted task has %d resolver notices, want 1", got)
	}
	if err := c.st.ResetTask(ctx, "test", task.ID, false, limits); err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.StartAttempt(ctx, task.ID, model.AttemptNormal, t.TempDir(), "m1"); err != nil {
		t.Fatal(err)
	}
	if got := notices(); got != 0 {
		t.Fatalf("running task has %d resolver notices, want 0", got)
	}
	events, err := c.eng.effortEvents(ctx, c.effort, eventTaskResolved)
	if err != nil || len(readResolved(events, task.Key)) != 1 {
		t.Fatalf("resolver history must remain available: %v", err)
	}
}

// AF-13 3b (fs3-engine/10, T010): the reviewer raises the same finding twice in other words, so
// the loop stops after two attempts (not all of them), the resolver decides the finding is out of
// scope, the task's prompt says so, and the next attempt passes.
func TestAF13_ARepeatedFindingGoesToTheResolverAndTheTaskContinues(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
	c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
	c.setLimits(map[string]string{"resolver_mode": "auto"})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: resolverClarify}, runner.Step{Reply: reviewPass})
	c.run()
	c.waitComplete()
	as := c.attempts(0)
	if len(as) != 3 {
		t.Fatalf("attempts = %d, want 3 (two repeats, then the resolved one)", len(as))
	}
	if as[0].Fingerprint != as[1].Fingerprint {
		t.Fatalf("the reworded finding should share the fingerprint: %q %q", as[0].Fingerprint, as[1].Fingerprint)
	}
	evs, _ := c.eng.effortEvents(ctx, c.effort, eventTaskResolved)
	if len(evs) != 1 || !strings.Contains(evs[0].DetailJSON, "override_finding") || !strings.Contains(evs[0].DetailJSON, "claude-sonnet-5-5") {
		t.Fatalf("resolved events = %+v", evs)
	}
	tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
	if !strings.Contains(tk.Prompt, "Out of scope for this task") || !strings.Contains(tk.Prompt, "PhasePlayers is never enabled") {
		t.Fatalf("task prompt = %q", tk.Prompt)
	}
	calls := c.fake.CallsFor("reviewer")
	if p := calls[2].Prompt; !strings.Contains(p, "# Resolver") || !strings.Contains(p, "PhasePlayers") || calls[2].Request.Workdir != as[1].Worktree {
		t.Fatalf("resolver call: workdir %s, prompt %.300q", calls[2].Request.Workdir, p)
	}
	if p := c.fake.CallsFor("worker")[2].Prompt; !strings.Contains(p, "Out of scope for this task") {
		t.Fatalf("the next worker is not shown the decision")
	}
}

// A second failure streak after a resolver decision goes to the owner, not to the resolver again.
func TestAF13_ASecondStreakAfterAResolutionEscalates(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
	c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
	// This test is about the escalation, so a late repair must not be waived.
	c.setLimits(map[string]string{"resolver_mode": "auto", "review_repair_limit": "0"})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: resolverClarify},
		runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2})
	c.run()
	waitFor(t, "the escalation", func() bool {
		tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
		return strings.Contains(tk.WaitingReason, "needs a human (resolver)")
	})
	if n := len(c.fake.CallsFor("reviewer")); n != 5 {
		t.Fatalf("reviewer-role calls = %d, want 5 (no second resolver run)", n)
	}
}

// AF-13 item 6: in advise mode (the default) the decision is recorded and shown, nothing is
// applied and the task stays halted; applying it amends the task and the next attempt passes.
func TestAF13_AdviseModeWaitsForTheOwnerToApply(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
	c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: resolverClarify}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "the advice", func() bool {
		tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
		return strings.Contains(tk.WaitingReason, "advises override_finding")
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(c.attempts(0)); n != 2 {
		t.Fatalf("attempts = %d: advice must not retry the task", n)
	}
	tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
	if strings.Contains(tk.Prompt, "Out of scope") {
		t.Fatal("advice must not amend the task before it is applied")
	}
	rs, _ := c.eng.Resolutions(ctx, c.effort, "T1")
	if len(rs) != 1 || !rs[0].Pending || rs[0].Applied {
		t.Fatalf("resolutions = %+v", rs)
	}
	if _, err := c.eng.ApplyResolution(ctx, "owner", tk.ID); err != nil {
		t.Fatal(err)
	}
	c.waitComplete()
	tk, _ = c.st.GetTask(ctx, tk.ID)
	if !strings.Contains(tk.Prompt, "Out of scope for this task") || len(c.attempts(0)) != 3 {
		t.Fatalf("after apply: prompt %q, attempts %d", tk.Prompt, len(c.attempts(0)))
	}
	if rs, _ := c.eng.Resolutions(ctx, c.effort, "T1"); len(rs) != 1 || rs[0].Pending || !rs[0].Applied {
		t.Fatalf("resolutions after apply = %+v", rs)
	}
	if _, err := c.eng.ApplyResolution(ctx, "owner", tk.ID); err == nil {
		t.Fatal("nothing is left to apply")
	}
}

// FR4, AC4: a finding on T1 that needs a file T2 lists cannot widen T1 while T2 has not
// passed; the deferral names T2 and the finding is parked on T2, and applying the advice
// by hand refuses the same way.
func TestFR4_AnUnpassedTasksFileIsRefusedAndTheFindingIsParkedOnIt(t *testing.T) {
	ctx := context.Background()
	allow := `{"decision":"allow_files","reason":"the finding needs the helper","evidence":["src/extra.go:1"],"finding":"the helper is missing","files":[{"path":"src/extra.go","reason":"helper"}]}`
	for _, autoAllow := range []string{"off", "on"} {
		t.Run("auto_allow_files "+autoAllow, func(t *testing.T) {
			defs := chainDefs()[:2]
			defs[1].DependsOn = nil // T2 is unrelated to T1, so it still owns the file
			defs[1].FilesTouched = []string{"src/extra.go"}
			c := newChainRun(t, nil, defs)
			if err := c.st.SetNeedsRepair(ctx, c.tasks[1].ID, "held for the test"); err != nil {
				t.Fatal(err)
			}
			c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
			c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
			c.setLimits(map[string]string{"resolver_mode": "auto", "auto_allow_files": autoAllow})
			c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
			c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: allow}, runner.Step{Reply: reviewPass})
			c.run()
			waitFor(t, "the deferral", func() bool {
				tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
				return strings.Contains(tk.WaitingReason, "parked on T2")
			})
			time.Sleep(200 * time.Millisecond)
			tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
			for _, f := range tk.FilesTouched {
				if f == "src/extra.go" {
					t.Fatalf("T1 widened to a file T2 lists: %v", tk.FilesTouched)
				}
			}
			if n := len(c.attempts(0)); n != 2 {
				t.Fatalf("attempts = %d: a refused ruling must not retry the task", n)
			}
			owner, _ := c.st.GetTask(ctx, c.tasks[1].ID)
			if !strings.Contains(owner.Prompt, "Deferred from T1") || !strings.Contains(owner.Prompt, "the helper is missing") || !strings.Contains(owner.Prompt, "src/extra.go") {
				t.Fatalf("the finding is not parked on T2: %q", owner.Prompt)
			}
			deferred := func() [][]byte {
				t.Helper()
				evs, err := c.eng.effortEvents(ctx, c.effort, eventTaskDeferred)
				if err != nil {
					t.Fatal(err)
				}
				out := make([][]byte, 0, len(evs))
				for _, ev := range evs {
					out = append(out, []byte(ev.DetailJSON))
				}
				return out
			}
			evs := deferred()
			if len(evs) != 1 || !strings.Contains(string(evs[0]), `"owner":"T2"`) || !strings.Contains(string(evs[0]), `"task":"T1"`) || !strings.Contains(string(evs[0]), "src/extra.go") {
				t.Fatalf("deferred events = %q", evs)
			}
			if _, err := c.eng.ApplyResolution(ctx, "owner", tk.ID); err != nil {
				t.Fatal(err)
			}
			tk, _ = c.st.GetTask(ctx, tk.ID)
			for _, f := range tk.FilesTouched {
				if f == "src/extra.go" {
					t.Fatal("applying the advice widened T1 to a file T2 lists")
				}
			}
			if n := len(deferred()); n != 1 {
				t.Fatalf("deferred events after apply = %d, want the same one deferral", n)
			}
			if n := len(c.attempts(0)); n != 2 {
				t.Fatalf("attempts after apply = %d, want 2", n)
			}
		})
	}
}

// R4: when the unfinished task that lists a file depends on the needing task,
// directly or through another task, the file is allowed automatically: it is added
// to the needing task's files_touched and nothing is parked.
func TestResolverR4_ADependentOwnersFileIsAllowedAutomatically(t *testing.T) {
	ctx := context.Background()
	allow := `{"decision":"allow_files","reason":"the finding needs the helper","evidence":["src/extra.go:1"],"finding":"the helper is missing","files":[{"path":"src/extra.go","reason":"helper"}]}`
	cases := []struct {
		name string
		defs func() []model.TaskDef
	}{
		{"direct", func() []model.TaskDef {
			defs := chainDefs()[:2]
			defs[1].FilesTouched = []string{"src/extra.go"}
			return defs
		}},
		{"through a third task", func() []model.TaskDef {
			defs := chainDefs()
			defs[2].DependsOn = []string{"T2"}
			defs[2].FilesTouched = []string{"src/extra.go"}
			return defs
		}},
	}
	for _, mode := range []string{"advise", "auto"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				c := newChainRun(t, nil, tc.defs())
				c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
				c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
				c.setLimits(map[string]string{"resolver_mode": mode})
				for i := 0; i < 6; i++ {
					c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork})
				}
				c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: allow})
				for i := 0; i < 6; i++ {
					c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1})
				}
				c.run()
				waitFor(t, "the file to be allowed to T1", func() bool {
					tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
					for _, f := range tk.FilesTouched {
						if f == "src/extra.go" {
							return true
						}
					}
					return false
				})
				waitFor(t, "the task to retry after the file was allowed", func() bool {
					return len(c.attempts(0)) >= 3
				})
				tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
				if strings.Contains(tk.WaitingReason, "parked on") || strings.Contains(tk.WaitingReason, "advises allow_files") {
					t.Fatalf("waiting reason = %q, want the file allowed automatically", tk.WaitingReason)
				}
				if evs, err := c.eng.effortEvents(ctx, c.effort, eventTaskDeferred); err != nil || len(evs) != 0 {
					t.Fatalf("deferred events = %+v %v, want none", evs, err)
				}
				owner, _ := c.st.GetTask(ctx, c.tasks[len(c.tasks)-1].ID)
				if strings.Contains(owner.Prompt, "Deferred from") {
					t.Fatalf("the finding was parked on %s: %q", owner.Key, owner.Prompt)
				}
			})
		}
	}
}

// R4: when the needing task depends on the owner, the file still parks on the owner.
func TestResolverR4_NeedingTaskDependingOnOwnerStillParks(t *testing.T) {
	ctx := context.Background()
	defs := chainDefs()[:2]
	defs[0].DependsOn = []string{"T2"}
	defs[1].DependsOn = nil
	defs[1].FilesTouched = []string{"src/extra.go"}
	c := newChainRun(t, nil, defs)
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	owner, file, err := c.eng.unpassedFileOwner(ctx, ef, c.tasks[0], []schema.NeededFile{{Path: "src/extra.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if owner.Key != "T2" || file != "src/extra.go" {
		t.Fatalf("owner = %q %q, want T2 src/extra.go parked", owner.Key, file)
	}
}

// A passed task's files are settled work: a later task may take one.
func TestFR4_APassedTasksFileDoesNotBlockARuling(t *testing.T) {
	ctx := context.Background()
	allow := `{"decision":"allow_files","reason":"needs the helper","evidence":["src/extra.go:1"],"files":[{"path":"src/extra.go","reason":"helper"}]}`
	defs := chainDefs()[:2]
	defs[1].FilesTouched = []string{"src/extra.go"}
	c := newChainRun(t, nil, defs)
	c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
	c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
	c.setLimits(map[string]string{"resolver_mode": "auto"})
	owner := c.tasks[1]
	att, err := c.st.StartAttempt(ctx, owner.ID, model.AttemptNormal, t.TempDir(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishAttempt(ctx, att.ID, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: allow}, runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "the task to pass after the file was allowed", func() bool { return c.taskStatus() == model.StatusPassed })
	if evs, _ := c.eng.effortEvents(ctx, c.effort, eventTaskDeferred); len(evs) != 0 {
		t.Fatalf("a passed task's file was deferred: %+v", evs)
	}
	if n := len(c.attempts(0)); n != 3 {
		t.Fatalf("attempts = %d, want 3", n)
	}
}

// resolver_mode off: no resolver stage; a stuck task goes to the owner as before.
func TestAF13_OffModeRunsNoResolver(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
	c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
	c.setLimits(map[string]string{"resolver_mode": "off"})
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2})
	c.run()
	waitFor(t, "stuck", func() bool { return c.taskStatus() == model.StatusStuck })
	time.Sleep(300 * time.Millisecond)
	if n := len(c.fake.CallsFor("reviewer")); n != 2 {
		t.Fatalf("reviewer-role calls = %d, want 2 (no resolver)", n)
	}
}

// resolver_mode auto applies a small allow_files ruling for files no other task
// owns, and holds one that asks for a file another task lists.
func TestAF13_AutoModeAllowFilesFreeIsAppliedOwnedIsHeld(t *testing.T) {
	ctx := context.Background()
	allow := `{"decision":"allow_files","reason":"needs another file","evidence":["a.go:1"],"files":[{"path":"src/extra.go","reason":"helper"}]}`
	run := func(t *testing.T, defs []model.TaskDef) *chainRun {
		c := newChainRun(t, nil, defs)
		if len(c.tasks) > 1 {
			if err := c.st.SetNeedsRepair(ctx, c.tasks[1].ID, "held for the test"); err != nil {
				t.Fatal(err)
			}
		}
		c.addBackend("big", 2, false, false, "claude-sonnet-5-5")
		c.candidates("global", "", "resolver", "big/claude-sonnet-5-5")
		c.setLimits(map[string]string{"resolver_mode": "auto"})
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork}, runner.Step{Reply: workerOK, Edit: writeWork})
		c.fake.Script("reviewer", runner.Step{Reply: reviewPhasePlayers1}, runner.Step{Reply: reviewPhasePlayers2}, runner.Step{Reply: allow}, runner.Step{Reply: reviewPass})
		c.run()
		return c
	}
	t.Run("free file is applied", func(t *testing.T) {
		c := run(t, chainDefs()[:1])
		waitFor(t, "the task to pass after the file was allowed", func() bool { return c.taskStatus() == model.StatusPassed })
		tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
		found := false
		for _, f := range tk.FilesTouched {
			found = found || f == "src/extra.go"
		}
		if !found {
			t.Fatalf("files_touched = %v, want src/extra.go added", tk.FilesTouched)
		}
	})
	t.Run("a file another task owns is held", func(t *testing.T) {
		defs := chainDefs()[:2]
		defs[1].DependsOn = nil // T2 is unrelated to T1
		defs[1].FilesTouched = []string{"src/extra.go"}
		c := run(t, defs)
		waitFor(t, "the held advice", func() bool {
			tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
			return strings.Contains(tk.WaitingReason, "advises allow_files")
		})
		time.Sleep(200 * time.Millisecond)
		tk, _ := c.st.GetTask(ctx, c.tasks[0].ID)
		for _, f := range tk.FilesTouched {
			if f == "src/extra.go" {
				t.Fatal("auto mode took a file another task owns")
			}
		}
		if n := len(c.attempts(0)); n != 2 {
			t.Fatalf("attempts = %d: a held ruling must not retry the task", n)
		}
	})
}
