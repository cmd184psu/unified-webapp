package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// second adds an effort to a project that has one already, and lets the fixture's helpers work on it.
func (f *planFix) second(t *testing.T) (first int64) {
	t.Helper()
	first = f.effort
	ef, err := f.st.CreateEffortInTurn(context.Background(), "t", f.slug, "Second", false)
	if err != nil {
		t.Fatal(err)
	}
	if ef.Status != model.EffortReady {
		t.Fatalf("status = %q, want it to wait for its turn", ef.Status)
	}
	f.effort = ef.ID
	f.saveFRD(loanFRD)
	return first
}

func (f *planFix) phase(t *testing.T) Phase {
	t.Helper()
	v, err := f.eng.BuildView(context.Background(), f.slug, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	return v.Phase
}

func (f *planFix) finish(t *testing.T, effort int64) {
	t.Helper()
	done := model.EffortComplete
	if _, err := f.st.UpdateEffort(context.Background(), "t", effort, store.EffortPatch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.AdvancePlans(context.Background()); err != nil { // what the next tick does
		t.Fatal(err)
	}
}

// Q3: a second FRD for the same folder is cleared up at once, but planned only when the one before it is
// done, so that its plan is made against the finished code.
func TestASecondFRDIsClearedUpAtOnceAndPlannedInItsTurn(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	first := f.second(t)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion}, runner.Step{Reply: loanPlan}, runner.Step{Reply: loanPlan})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply}, runner.Step{Reply: approveReply})
	f.plan()
	q := f.openQuestions(1)[0]
	if p := f.phase(t); p != PhaseQuestions {
		t.Errorf("phase = %q, want the questions while the first effort is still open", p)
	}
	needs, err := f.eng.OwnerNeeds(ctx)
	if err != nil || len(needsOf(needs, f.effort)) != 1 {
		t.Errorf("needs = %+v, %v; want the questions", needs, err)
	}
	f.answer(q, QuestionAnswer{Accept: true})
	waitFor(t, "it to wait for its turn and name the effort before it", func() bool {
		v, err := f.eng.BuildView(ctx, f.slug, f.effort)
		return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "“e”")
	})
	if n := len(f.fake.CallsFor(rolePlanReviewer)); n != 1 {
		t.Errorf("plan reviewer calls = %d, want only the reading before its turn", n)
	}
	f.finish(t, first)
	waitFor(t, "the build to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	if n := len(f.fake.CallsFor(rolePlanner)); n != 3 {
		t.Errorf("planner calls = %d, want a new plan made when its turn came", n)
	}
	if active, err := f.st.ActiveEffort(ctx, f.slug); err != nil || active.ID != f.effort {
		t.Errorf("active effort = %+v, %v", active, err)
	}
}

// An effort nobody has agreed to yet becomes an ordinary draft when its turn comes.
func TestAnEffortWithoutAgreedRequirementsBecomesADraftInItsTurn(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	first := f.second(t)
	if p := f.phase(t); p != PhaseDocuments {
		t.Errorf("phase = %q, want the documents", p)
	}
	f.finish(t, first)
	f.waitStatus(model.EffortDraft)
	if n := len(f.fake.CallsFor(rolePlanner)); n != 0 {
		t.Errorf("planner calls = %d, want none before the owner agrees", n)
	}
}

// A reading that cannot be done stops once and says so. It does not take the place of the effort before it.
func TestAQueuedReadingThatFailsStopsOnce(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	first := f.second(t)
	if err := f.st.UpdateSettings(ctx, "t", map[string]string{"max_infra_retries": "1"}); err != nil {
		t.Fatal(err)
	}
	f.eng.deps.Clock = anHourAhead // the wait before another try is over at once
	f.fake.Script(rolePlanner, runner.Step{Reply: "no json"}, runner.Step{Reply: "no json"}, runner.Step{Reply: "no json"})
	f.plan()
	waitFor(t, "the reading to stop", func() bool { return f.phase(t) == PhaseStopped })
	calls := len(f.fake.CallsFor(rolePlanner))
	for range 3 {
		if err := f.eng.AdvancePlans(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.fake.CallsFor(rolePlanner)); n != calls {
		t.Errorf("planner calls = %d, want it left alone after %d", n, calls)
	}
	halted, err := f.eng.effortEvents(ctx, f.effort, eventPlanHalted)
	if err != nil || len(halted) != 1 {
		t.Errorf("halted events = %d, %v; want one", len(halted), err)
	}
	if active, err := f.st.ActiveEffort(ctx, f.slug); err != nil || active.ID != first {
		t.Errorf("active effort = %+v, %v; want still the first", active, err)
	}
}

// The backlog starts efforts that were planned and then parked. One that waits to be planned has no tasks.
func TestTheBacklogDoesNotStartAnEffortWithoutTasks(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	first := f.second(t)
	done := model.EffortComplete
	if _, err := f.st.UpdateEffort(ctx, "t", first, store.EffortPatch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.AutoStartBacklog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.Unpark(ctx, "t", f.effort); !errors.Is(err, store.ErrConflict) {
		t.Errorf("unpark = %v, want a refusal: there is nothing to start", err)
	}
	if ef, err := f.st.GetEffort(ctx, f.effort); err != nil || ef.Status != model.EffortReady {
		t.Errorf("effort = %+v, %v; want it untouched", ef, err)
	}
}

func anHourAhead() time.Time { return time.Now().Add(time.Hour) }

// A second reading does not queue behind the first one while another seat with the same model is free.
func TestPlanningTakesAFreeSeatOfTheSameModel(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.addBackend("seat-a", 1, false, false, "m")
	f.addBackend("seat-b", 1, false, false, "m")
	f.addBackend("other", 1, false, false, "weaker")
	f.candidates("global", "", "planner", "seat-a/m", "other/weaker", "seat-b/m")
	first := f.second(t)
	busy, err := f.st.CreateStage(context.Background(), store.StageSpec{Effort: first, Role: rolePlanner, Backend: "seat-a", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.st.GetProject(context.Background(), f.slug)
	if err != nil {
		t.Fatal(err)
	}
	pk, _, why, err := f.eng.pickEffortStage(context.Background(), p, rolePlanner, nil, "")
	if err != nil || pk.Backend != "seat-b" {
		t.Errorf("picked %+v (%s), %v; want the free seat with the same model", pk, why, err)
	}
	if err := f.st.FinishStage(context.Background(), busy.ID, OutcomePass, "", nil); err != nil {
		t.Fatal(err)
	}
	if pk, _, _, err := f.eng.pickEffortStage(context.Background(), p, rolePlanner, nil, ""); err != nil || pk.Backend != "seat-a" {
		t.Errorf("picked %+v, %v; want the first of the list when it is free", pk, err)
	}
}

// Planning takes long, so a plan does not wait behind another one while the next model of the list is free. A plan
// review is short and waits for the model that comes first.
func TestAPlanGoesToTheNextModelWhenTheFirstIsBusy(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.addBackend("seat-a", 1, false, false, "m")
	f.addBackend("other", 1, false, false, "second")
	ctx := context.Background()
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CreateStage(ctx, store.StageSpec{Effort: f.second(t), Role: rolePlanner, Backend: "seat-a", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{rolePlanner: "other", rolePlanReviewer: "seat-a"} {
		f.candidates("global", "", role, "seat-a/m", "other/second")
		if pk, _, why, err := f.eng.pickEffortStage(ctx, p, role, nil, ""); err != nil || pk.Backend != want {
			t.Errorf("%s: picked %+v (%s), %v; want %s", role, pk, why, err, want)
		}
	}
}

// Seats are listed under their own names and all run the model of the role.
func TestSeatsCountAsTheSameModel(t *testing.T) {
	h := newHarness(t)
	h.tweak = func(d *Deps) { d.Seats = &fakeSeats{} }
	h.start()
	v := &view{}
	v.snap.Backends = []store.Backend{{Name: "2a", APIType: seatAPI}, {Name: "2b", APIType: seatAPI}, {Name: "gpu", APIType: "ollama"}}
	chosen := Pick{Backend: "2a", Model: "2a"}
	if !h.eng.sameModel(v, store.Candidate{Backend: "2b", Model: "2b"}, chosen) {
		t.Error("another seat does not count as the same model")
	}
	if h.eng.sameModel(v, store.Candidate{Backend: "gpu", Model: "m1"}, chosen) {
		t.Error("another model counts as the same")
	}
}

// Giving up requirements that wait must not touch the build in front of them.
func TestGivingUpWaitingRequirementsLeavesTheBuildAlone(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	first := f.effort
	f.fake.Script(rolePlanner, runner.Step{Reply: planReply})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the build to start", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
	waiting, err := f.st.CreateEffortInTurn(ctx, "t", f.slug, "later", false)
	if err != nil || waiting.Status != model.EffortReady {
		t.Fatalf("effort = %+v, %v; want one that waits", waiting, err)
	}
	if err := f.eng.AbandonEffort(ctx, "t", waiting.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.eng.Runs().State(f.slug); got != model.RunRunning {
		t.Errorf("the build in front is %s, want it still running", got)
	}
	if ef, err := f.st.GetEffort(ctx, first); err != nil || ef.RunState != model.RunRunning {
		t.Errorf("effort in front = %+v, %v", ef, err)
	}
}
