package engine

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// usedUpStep is Claude's answer when the account has nothing left, in its own words: no exact reset time.
func usedUpStep(match func(runner.Request) bool) runner.Step {
	return runner.Step{Match: match, ErrClass: runner.ErrUsageTapped, SessionID: "cut-off",
		Err: errors.New("You've hit your session limit \u00b7 resets 3pm")}
}

func isUsageCheck(r runner.Request) bool { return r.Job.Stage == 0 }
func isStage(r runner.Request) bool      { return r.Job.Stage != 0 }

// usedUpPlan is a plan whose only plan reviewer runs out of usage during the review.
func usedUpPlan(t *testing.T) (*planFix, *atomic.Int64) {
	t.Helper()
	f := newPlanFix(t, false)
	f.standardPool()
	b := store.Backend{Name: "claude", APIType: "claude", Slots: 1, Models: []store.BackendModel{{Model: "sonnet"}}}
	if err := f.eng.AddBackend(context.Background(), "t", b); err != nil {
		t.Fatal(err)
	}
	f.candidates("global", "", "plan_reviewer", "claude/sonnet")
	start := time.Now()
	passed := &atomic.Int64{}
	f.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", usedUpStep(isStage))
	f.plan()
	waitFor(t, "the review to be cut off", func() bool {
		open, err := f.st.OpenUsageLimits(context.Background())
		return err == nil && len(open) == 1 && f.view().Waiting != ""
	})
	return f, passed
}

// waitRunStarts waits until the plan passed its review and the build began.
func (f *planFix) waitRunStarts() {
	f.t.Helper()
	waitFor(f.t, "the run to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
}

func (f *planFix) usageChecks() int {
	n := 0
	for _, c := range f.fake.CallsFor("plan_reviewer") {
		if isUsageCheck(c.Request) {
			n++
		}
	}
	return n
}

// R11, R15, R17: a used-up plan reviewer is waited for, asked every 15 minutes with a tiny request, and its
// cut-off review carries on in the same session as soon as it answers.
func TestAUsedUpPlanReviewerIsAskedEvery15MinutesAndCarriesOn(t *testing.T) {
	ctx := context.Background()
	f, passed := usedUpPlan(t)
	if w := f.view().Waiting; !strings.Contains(w, "claude is used up") || !strings.Contains(w, "15 minutes") {
		t.Errorf("waiting = %q, want it to say claude is used up and is asked every 15 minutes", w)
	}
	f.eng.checkUsedUp(ctx)
	if f.usageChecks() != 0 {
		t.Error("asked again before 15 minutes were over")
	}
	f.fake.Script("plan_reviewer", usedUpStep(isUsageCheck))
	passed.Store(int64(16 * time.Minute))
	f.eng.checkUsedUp(ctx)
	waitFor(t, "the first check", func() bool { return f.usageChecks() == 1 && !f.eng.usageCheckRunning("claude") })
	if n := len(f.effortStages(rolePlanReviewer)); n != 1 {
		t.Fatalf("review stages = %d while claude is still used up, want 1", n)
	}
	f.fake.Script("plan_reviewer", runner.Step{Match: isUsageCheck, Reply: "ok"}, runner.Step{Match: isStage, Reply: approveReply})
	passed.Store(int64(32 * time.Minute))
	f.eng.checkUsedUp(ctx)
	f.waitRunStarts()
	calls := f.fake.CallsFor("plan_reviewer")
	last := calls[len(calls)-1]
	if last.Request.SessionID != "cut-off" {
		t.Errorf("the review started over: session %q", last.Request.SessionID)
	}
	if text, err := os.ReadFile(last.Request.PromptPath); err != nil || !strings.Contains(string(text), "cut off") || strings.Contains(string(text), "{{") {
		t.Errorf("resume prompt = %.300q (%v)", text, err)
	}
	if rests, err := f.st.ModelRests(ctx); err != nil || len(rests) != 0 {
		t.Errorf("rests left = %+v (%v)", rests, err)
	}
}

// R22: AF notes how much the account had used and when it came back.
func TestAUsedUpAccountIsNoted(t *testing.T) {
	ctx := context.Background()
	f, passed := usedUpPlan(t)
	f.fake.Script("plan_reviewer", runner.Step{Match: isUsageCheck, Reply: "ok"}, runner.Step{Match: isStage, Reply: approveReply})
	passed.Store(int64(20 * time.Minute))
	f.eng.checkUsedUp(ctx)
	f.waitRunStarts()
	all, err := f.st.UsageLimits(ctx, "claude")
	if err != nil || len(all) != 1 {
		t.Fatalf("limits = %+v (%v)", all, err)
	}
	if l := all[0]; l.Back-l.UsedUp < (19*time.Minute).Milliseconds() || !strings.Contains(l.Said, "session limit") || l.Model != "sonnet" {
		t.Errorf("limit = %+v", l)
	}
}

// R12: work that does not need the used-up account carries on, and no other model stands in for it.
func TestNoStandInReviewsThePlan(t *testing.T) {
	f, _ := usedUpPlan(t)
	if err := f.eng.AdvancePlans(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, st := range f.effortStages(rolePlanReviewer) {
		if st.Backend != "claude" {
			t.Errorf("%s/%s reviewed the plan in place of claude", st.Backend, st.Model)
		}
	}
}

// A rate limit is not a fault of the plan either: it never uses up the tries of a planning stage.
func TestRateLimitsNeverEndPlanning(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	if err := f.st.UpdateSettings(ctx, "t", map[string]string{"max_infra_retries": "2"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var passed atomic.Int64
	f.eng.deps.Clock = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	limited := runner.Step{ErrClass: runner.ErrRateLimit, Err: errors.New("rate limit exceeded")}
	f.fake.Script("planner", limited, limited, limited, runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the plan to pass", func() bool {
		passed.Add(int64(10 * time.Minute))
		_ = f.eng.AdvancePlans(ctx)
		return f.eng.Runs().State(f.slug) == model.RunRunning
	})
}
