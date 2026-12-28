package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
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

// Q3: a second FRD for the same folder is cleared up and planned at once. While the files of the one before it are not
// known its plan is set aside, and when that one is finished it is planned again, against the finished code.
func TestASecondFRDIsClearedUpAtOnceAndPlannedInItsTurn(t *testing.T) {
	ctx := context.Background()
	f := newPlanFix(t, false)
	f.standardPool()
	first := f.second(t)
	ef, err := f.st.GetEffort(ctx, f.effort)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.eng.buildsInFront(ctx, ef)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range got {
		if o.ID == first {
			found = true
		}
	}
	if !found {
		t.Fatalf("buildsInFront(%d) does not name effort %d", f.effort, first)
	}
	f.fake.Script(rolePlanner, runner.Step{Reply: loanQuestion}, runner.Step{Reply: loanPlan}, runner.Step{Reply: loanPlan})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply}, runner.Step{Reply: approveReply}, runner.Step{Reply: approveReply})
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
	if n := len(f.fake.CallsFor(rolePlanReviewer)); n != 2 {
		t.Errorf("plan reviewer calls = %d, want the reading and the review of the plan that is set aside", n)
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

// turnsFix is a project over a real git repository with planning, worker and
// reviewer calls scripted on the fake runner.
type turnsFix struct {
	*harness
	slug string
}

func newTurnsFix(t *testing.T) *turnsFix {
	t.Helper()
	fastPoll(t)
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "readme\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")
	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) { d.Git, d.DataDir = git, dataDir }
	h.start()
	h.addBackend("gpu", 8, false, false, "m1", "m2", "m3", "m4")
	h.candidates("global", "", rolePlanner, "gpu/m1")
	h.candidates("global", "", rolePlanReviewer, "gpu/m2")
	h.candidates("global", "", "worker", "gpu/m3")
	h.candidates("global", "", "reviewer", "gpu/m4")
	if err := h.st.CreateProject(context.Background(), "t", store.Project{Slug: "proj", RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	// These tests are about whose turn it is, so the check of the finished work is left out.
	if err := h.st.UpdateSettings(context.Background(), "t", map[string]string{"acceptance_rounds": "0"}); err != nil {
		t.Fatal(err)
	}
	return &turnsFix{harness: h, slug: "proj"}
}

func (f *turnsFix) turnsStart(t *testing.T) {
	t.Helper()
	if err := f.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.eng.Close() })
}

func (f *turnsFix) addEffort(t *testing.T, title, frd string) int64 {
	t.Helper()
	ctx := context.Background()
	ef, err := f.st.CreateEffortInTurn(ctx, "t", f.slug, title, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.SetFreshBase(ctx, ef.ID); err != nil { // as the API does
		t.Fatal(err)
	}
	if _, err := f.st.SaveDoc(ctx, "t", ef.ID, model.DocFRD, []byte(frd)); err != nil {
		t.Fatal(err)
	}
	return ef.ID
}

func (f *turnsFix) planEffort(t *testing.T, effort int64) {
	t.Helper()
	if err := f.eng.GeneratePlan(context.Background(), "alice", effort); err != nil {
		t.Fatal(err)
	}
}

func (f *turnsFix) waitStatusOf(t *testing.T, effort int64, want string) {
	t.Helper()
	waitFor(t, "the effort to be "+want, func() bool {
		ef, err := f.st.GetEffort(context.Background(), effort)
		return err == nil && ef.Status == want
	})
}

func (f *turnsFix) setLimit(t *testing.T, n int) {
	t.Helper()
	ctx := context.Background()
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.MaxRunningEfforts = n
	if err := f.st.UpdateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
}

func (f *turnsFix) scriptPlan(effort int64, plan string) {
	f.fake.Script(rolePlanner, turnsMatched(effort, runner.Step{Reply: plan}))
	f.fake.Script(rolePlanReviewer, turnsMatched(effort, runner.Step{Reply: approveReply}))
}

func (f *turnsFix) scriptHeldBuild(effort int64, edit func(runner.Request) error) *turnsLatch {
	latch := newTurnsLatch()
	f.t.Cleanup(latch.open)
	f.fake.Script("worker", turnsMatched(effort, latch.step(workerOK, edit)))
	f.fake.Script("reviewer", turnsMatched(effort, runner.Step{Reply: reviewPass}))
	return latch
}

func (f *turnsFix) plannerCalls(effort int64) int {
	n := 0
	for _, c := range f.fake.CallsFor(rolePlanner) {
		if c.Request.Job.Effort == effort {
			n++
		}
	}
	return n
}

func (f *turnsFix) workerCalls(effort int64) int {
	n := 0
	for _, c := range f.fake.CallsFor("worker") {
		if c.Request.Job.Effort == effort {
			n++
		}
	}
	return n
}

func turnsFRD(requirement, text string) string {
	return `{"id":"FRD-T","title":"t","objective":"o","requirements":[{"id":"` + requirement + `","description":"` + text + `"}]}`
}

func turnsPlan(requirement, file string) string {
	return `{"approach":"One file.","tasks":[{"id":"T001","title":"first","prompt":"create ` + file + `","files_touched":["` + file + `"]}],` +
		`"tests":[{"requirement":"` + requirement + `","task":"T001","shows":"` + file + ` exists","cannot_test":"it is plain text"}]}`
}

func turnsNoFilePlan(requirement string) string {
	return `{"approach":"Nothing.","tasks":[{"id":"T001","title":"note","prompt":"write a note","files_touched":[]}],` +
		`"tests":[{"requirement":"` + requirement + `","task":"T001","shows":"a note is written","cannot_test":"it is plain text"}]}`
}

func turnsMatched(effort int64, step runner.Step) runner.Step {
	step.Match = func(r runner.Request) bool { return r.Job.Effort == effort }
	return step
}

// turnsLatch holds one fake runner call until open is called.
type turnsLatch struct {
	started chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func newTurnsLatch() *turnsLatch {
	return &turnsLatch{started: make(chan struct{}, 1), gate: make(chan struct{})}
}

func (l *turnsLatch) open() {
	l.once.Do(func() { close(l.gate) })
}

func (l *turnsLatch) wait(t *testing.T, what string) {
	t.Helper()
	waitFor(t, what, func() bool {
		select {
		case <-l.started:
			return true
		default:
			return false
		}
	})
}

func (l *turnsLatch) step(reply string, edit func(runner.Request) error) runner.Step {
	return runner.Step{Reply: reply, Edit: func(r runner.Request) error {
		select {
		case l.started <- struct{}{}:
		default:
		}
		<-l.gate
		if edit != nil {
			return edit(r)
		}
		return nil
	}}
}

func turnsMentionsUnknown(waiting string) bool {
	w := strings.ToLower(waiting)
	return strings.Contains(w, "known") || strings.Contains(w, "no plan") || strings.Contains(w, "plan yet") || strings.Contains(w, "no files")
}

// turnsRequireInFront fails at once while the scheduling is still a stub: buildsInFront must name every
// earlier unfinished effort.
func turnsRequireInFront(t *testing.T, f *turnsFix, effort int64, earlier ...int64) {
	t.Helper()
	ctx := context.Background()
	ef, err := f.st.GetEffort(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.eng.buildsInFront(ctx, ef)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range earlier {
		found := false
		for _, o := range got {
			if o.ID == id {
				found = true
			}
		}
		if !found {
			t.Fatalf("buildsInFront(%d) does not name effort %d: every earlier unfinished effort is a build in front", effort, id)
		}
	}
}

// turnsQuietFor reports whether none of the efforts has started building for a short while. A waiting build may
// be planned: the plan is set aside (2.2).
func turnsQuietFor(f *turnsFix, efforts ...int64) bool {
	end := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(end) {
		for _, effort := range efforts {
			if f.workerCalls(effort) > 0 {
				return false
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// 2.1: two builds with no shared file are planned and built at the same time.
func TestTwoBuildsWithNoSharedFileArePlannedAndBuiltAtTheSameTime(t *testing.T) {
	f := newTurnsFix(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "a.txt holds a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
	planFirst, planSecond := newTurnsLatch(), newTurnsLatch()
	workFirst, workSecond := newTurnsLatch(), newTurnsLatch()
	for _, l := range []*turnsLatch{planFirst, planSecond, workFirst, workSecond} {
		t.Cleanup(l.open)
	}
	f.fake.Script(rolePlanner,
		turnsMatched(first, planFirst.step(turnsPlan("R1", "a.txt"), nil)),
		turnsMatched(second, planSecond.step(turnsPlan("R1", "b.txt"), nil)),
	)
	f.fake.Script(rolePlanReviewer,
		turnsMatched(first, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
	)
	f.fake.Script("worker",
		turnsMatched(first, workFirst.step(workerOK, writeAt("a.txt", "work a\n"))),
		turnsMatched(second, workSecond.step(workerOK, writeAt("b.txt", "work b\n"))),
	)
	f.fake.Script("reviewer",
		turnsMatched(first, runner.Step{Reply: reviewPass}),
		turnsMatched(second, runner.Step{Reply: reviewPass}),
	)
	f.turnsStart(t)
	f.planEffort(t, first)
	planFirst.wait(t, "the first plan to start")
	f.planEffort(t, second)
	turnsRequireInFront(t, f, second, first)
	planSecond.wait(t, "the second plan to start while the first is still being read")
	planFirst.open()
	planSecond.open()
	workFirst.wait(t, "the first build to start")
	workSecond.wait(t, "the second build to start beside the first")
	workFirst.open()
	workSecond.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	f.waitStatusOf(t, second, model.EffortComplete)
}

// 2.2: a waiting build is cleared up at once, its plan set aside, and replanned
// against the merged code.
func TestTwoBuildsThatShareAFileRunInTurn(t *testing.T) {
	ctx := context.Background()
	f := newTurnsFix(t)
	f.releases(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "shared.txt holds a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "shared.txt holds another greeting"))
	replanSaw := make(chan string, 4)
	f.fake.Script(rolePlanner,
		turnsMatched(first, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt"), Edit: func(r runner.Request) error {
			b, _ := os.ReadFile(filepath.Join(r.Workdir, "shared.txt"))
			replanSaw <- string(b)
			return nil
		}}),
	)
	f.fake.Script(rolePlanReviewer,
		turnsMatched(first, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
	)
	workFirst := f.scriptHeldBuild(first, writeAt("shared.txt", "from first\n"))
	f.fake.Script("worker", turnsMatched(second, runner.Step{Reply: workerOK, Edit: writeAt("shared.txt", "from second\n")}))
	f.fake.Script("reviewer", turnsMatched(second, runner.Step{Reply: reviewPass}))
	f.scriptRelease(first, second)
	f.turnsStart(t)
	f.planEffort(t, first)
	workFirst.wait(t, "the first build to start")
	f.planEffort(t, second)
	turnsRequireInFront(t, f, second, first)
	waitFor(t, "the second build to wait for the first and name the shared file", func() bool {
		v, err := f.eng.BuildView(ctx, f.slug, second)
		return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "First") && strings.Contains(v.Waiting, "shared.txt")
	})
	if n := f.plannerCalls(second); n != 1 {
		t.Errorf("planner calls for the waiting build = %d, want one plan set aside before its turn", n)
	}
	if _, err := f.st.GetQueue(ctx, second); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("queue of the waiting build = %v, want none set aside", err)
	}
	if n := f.workerCalls(second); n != 0 {
		t.Errorf("worker calls for the waiting build = %d, want none before the first is merged", n)
	}
	workFirst.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	select {
	case saw := <-replanSaw:
		if !strings.Contains(saw, "from first") {
			t.Errorf("the second plan saw %q in shared.txt, want the first build's merged code", saw)
		}
	case <-time.After(time.Minute):
		t.Fatal("the waiting build was not planned again after the first build merged")
	}
	f.waitStatusOf(t, second, model.EffortComplete)
}

// 2.3: overlap is found by code from the plans; a build waits when files are unknown.
func TestWaitingBuildNamesUnknownFiles(t *testing.T) {
	t.Run("the build in front has no plan yet", func(t *testing.T) {
		ctx := context.Background()
		f := newTurnsFix(t)
		first := f.addEffort(t, "First build", turnsFRD("R1", "a.txt holds a greeting"))
		second := f.addEffort(t, "Second build", turnsFRD("R1", "b.txt holds a greeting"))
		planFirst := newTurnsLatch()
		t.Cleanup(planFirst.open)
		f.fake.Script(rolePlanner,
			turnsMatched(first, planFirst.step(turnsPlan("R1", "a.txt"), nil)),
			turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "b.txt")}),
			turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "b.txt")}),
		)
		f.fake.Script(rolePlanReviewer,
			turnsMatched(first, runner.Step{Reply: approveReply}),
			turnsMatched(second, runner.Step{Reply: approveReply}),
			turnsMatched(second, runner.Step{Reply: approveReply}),
		)
		f.fake.Script("worker",
			turnsMatched(first, runner.Step{Reply: workerOK, Edit: writeAt("a.txt", "work a\n")}),
			turnsMatched(second, runner.Step{Reply: workerOK, Edit: writeAt("b.txt", "work b\n")}),
		)
		f.fake.Script("reviewer",
			turnsMatched(first, runner.Step{Reply: reviewPass}),
			turnsMatched(second, runner.Step{Reply: reviewPass}),
		)
		f.turnsStart(t)
		f.planEffort(t, first)
		planFirst.wait(t, "the first plan to start and stay open")
		f.planEffort(t, second)
		turnsRequireInFront(t, f, second, first)
		waitFor(t, "the second build to wait because the first has no plan yet", func() bool {
			v, err := f.eng.BuildView(ctx, f.slug, second)
			return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "First build") && turnsMentionsUnknown(v.Waiting)
		})
		if _, err := f.st.GetQueue(ctx, second); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("queue of the waiting build = %v, want none set aside", err)
		}
		planFirst.open()
		f.waitStatusOf(t, first, model.EffortComplete)
		f.waitStatusOf(t, second, model.EffortComplete)
	})

	t.Run("the plan in front names no files", func(t *testing.T) {
		ctx := context.Background()
		f := newTurnsFix(t)
		first := f.addEffort(t, "First build", turnsFRD("R1", "the first thing is written down"))
		second := f.addEffort(t, "Second build", turnsFRD("R1", "b.txt holds a greeting"))
		f.fake.Script(rolePlanner,
			turnsMatched(first, runner.Step{Reply: turnsNoFilePlan("R1")}),
			turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "b.txt")}),
		)
		f.fake.Script(rolePlanReviewer,
			turnsMatched(first, runner.Step{Reply: approveReply}),
			turnsMatched(second, runner.Step{Reply: approveReply}),
		)
		workFirst := f.scriptHeldBuild(first, nil)
		f.fake.Script("worker", turnsMatched(second, runner.Step{Reply: workerOK, Edit: writeAt("b.txt", "work b\n")}))
		f.fake.Script("reviewer", turnsMatched(second, runner.Step{Reply: reviewPass}))
		f.turnsStart(t)
		f.planEffort(t, first)
		f.planEffort(t, second)
		turnsRequireInFront(t, f, second, first)
		workFirst.wait(t, "the first build to start")
		waitFor(t, "the second build to wait because the first plan names no files", func() bool {
			v, err := f.eng.BuildView(ctx, f.slug, second)
			return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "First build") && turnsMentionsUnknown(v.Waiting)
		})
	})
}

// 2.4: the build screen names the build waited for and the shared files.
func TestAWaitingBuildNamesTheOneItWaitsFor(t *testing.T) {
	ctx := context.Background()
	f := newTurnsFix(t)
	first := f.addEffort(t, "First build", turnsFRD("R1", "shared.txt holds a greeting"))
	second := f.addEffort(t, "Second build", turnsFRD("R1", "shared.txt holds another greeting"))
	f.fake.Script(rolePlanner,
		turnsMatched(first, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
	)
	f.fake.Script(rolePlanReviewer,
		turnsMatched(first, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
	)
	workFirst := f.scriptHeldBuild(first, writeAt("shared.txt", "from first\n"))
	f.fake.Script("worker", turnsMatched(second, runner.Step{Reply: workerOK, Edit: writeAt("shared.txt", "from second\n")}))
	f.fake.Script("reviewer", turnsMatched(second, runner.Step{Reply: reviewPass}))
	f.turnsStart(t)
	f.planEffort(t, first)
	workFirst.wait(t, "the first build to start")
	f.planEffort(t, second)
	turnsRequireInFront(t, f, second, first)
	waitFor(t, "the build screen to name the build waited for and the shared file", func() bool {
		v, err := f.eng.BuildView(ctx, f.slug, second)
		return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "First build") && strings.Contains(v.Waiting, "shared.txt")
	})
	if n := f.workerCalls(second); n != 0 {
		t.Errorf("worker calls for the waiting build = %d, want none before the first is merged", n)
	}
	workFirst.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	f.waitStatusOf(t, second, model.EffortComplete)
}

// 2.6: only planned or built builds count against the limit, default 2, and the
// earliest ready takes a free slot.
func TestTheRunningBuildLimitHolds(t *testing.T) {
	t.Run("the default limit is two", func(t *testing.T) {
		ctx := context.Background()
		f := newTurnsFix(t)
		p, err := f.st.GetProject(ctx, f.slug)
		if err != nil || p.MaxRunningEfforts != 2 {
			t.Fatalf("default running limit = %d (%v), want 2", p.MaxRunningEfforts, err)
		}
		first := f.addEffort(t, "First", turnsFRD("R1", "a.txt holds a greeting"))
		second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
		third := f.addEffort(t, "Third", turnsFRD("R1", "c.txt holds a greeting"))
		workFirst := f.scriptHeldBuild(first, writeAt("a.txt", "work a\n"))
		workSecond := f.scriptHeldBuild(second, writeAt("b.txt", "work b\n"))
		workThird := f.scriptHeldBuild(third, writeAt("c.txt", "work c\n"))
		f.scriptPlan(first, turnsPlan("R1", "a.txt"))
		f.scriptPlan(second, turnsPlan("R1", "b.txt"))
		f.scriptPlan(third, turnsPlan("R1", "c.txt"))
		f.turnsStart(t)
		f.planEffort(t, first)
		f.planEffort(t, second)
		f.planEffort(t, third)
		turnsRequireInFront(t, f, second, first)
		turnsRequireInFront(t, f, third, first, second)
		workFirst.wait(t, "the first build to start")
		workSecond.wait(t, "the second build to start")
		if !turnsQuietFor(f, third) {
			t.Errorf("the third build started while two builds took the default limit")
		}
		workFirst.open()
		workThird.wait(t, "the third build to start when a slot is free")
		workSecond.open()
		workThird.open()
		f.waitStatusOf(t, first, model.EffortComplete)
		f.waitStatusOf(t, second, model.EffortComplete)
		f.waitStatusOf(t, third, model.EffortComplete)
	})

	t.Run("a waiting build does not count", func(t *testing.T) {
		ctx := context.Background()
		f := newTurnsFix(t)
		first := f.addEffort(t, "First", turnsFRD("R1", "shared.txt holds a greeting"))
		waiting := f.addEffort(t, "Waiting", turnsFRD("R1", "shared.txt holds another greeting"))
		other := f.addEffort(t, "Other", turnsFRD("R1", "other.txt holds a greeting"))
		workFirst := f.scriptHeldBuild(first, writeAt("shared.txt", "work shared\n"))
		workWaiting := f.scriptHeldBuild(waiting, writeAt("shared.txt", "work waiting\n"))
		workOther := f.scriptHeldBuild(other, writeAt("other.txt", "work other\n"))
		f.scriptPlan(first, turnsPlan("R1", "shared.txt"))
		f.scriptPlan(waiting, turnsPlan("R1", "shared.txt"))
		f.scriptPlan(waiting, turnsPlan("R1", "shared.txt"))
		f.scriptPlan(other, turnsPlan("R1", "other.txt"))
		f.turnsStart(t)
		f.planEffort(t, first)
		workFirst.wait(t, "the first build to start")
		f.planEffort(t, waiting)
		turnsRequireInFront(t, f, waiting, first)
		waitFor(t, "the waiting build to wait for the shared file", func() bool {
			v, err := f.eng.BuildView(ctx, f.slug, waiting)
			return err == nil && v.Phase == PhaseQueued && strings.Contains(v.Waiting, "shared.txt")
		})
		f.planEffort(t, other)
		workOther.wait(t, "a build with other files to start in the free slot")
		if n := f.workerCalls(waiting); n != 0 {
			t.Errorf("worker calls for the waiting build = %d, want none while the first holds the file", n)
		}
		workFirst.open()
		workOther.open()
		workWaiting.wait(t, "the waiting build to start after the first is merged")
		workWaiting.open()
		f.waitStatusOf(t, first, model.EffortComplete)
		f.waitStatusOf(t, other, model.EffortComplete)
		f.waitStatusOf(t, waiting, model.EffortComplete)
	})

	t.Run("the earliest ready takes a free slot", func(t *testing.T) {
		f := newTurnsFix(t)
		f.setLimit(t, 1)
		first := f.addEffort(t, "First", turnsFRD("R1", "a.txt holds a greeting"))
		second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
		third := f.addEffort(t, "Third", turnsFRD("R1", "c.txt holds a greeting"))
		workFirst := f.scriptHeldBuild(first, writeAt("a.txt", "work a\n"))
		workSecond := f.scriptHeldBuild(second, writeAt("b.txt", "work b\n"))
		workThird := f.scriptHeldBuild(third, writeAt("c.txt", "work c\n"))
		f.scriptPlan(first, turnsPlan("R1", "a.txt"))
		f.scriptPlan(second, turnsPlan("R1", "b.txt"))
		f.scriptPlan(third, turnsPlan("R1", "c.txt"))
		f.turnsStart(t)
		f.planEffort(t, first)
		f.planEffort(t, second)
		f.planEffort(t, third)
		turnsRequireInFront(t, f, second, first)
		turnsRequireInFront(t, f, third, first, second)
		workFirst.wait(t, "the first build to start")
		if !turnsQuietFor(f, second, third) {
			t.Errorf("a later build started while the limit of one was taken")
		}
		workFirst.open()
		workSecond.wait(t, "the earlier waiting build to start when the slot is free")
		if !turnsQuietFor(f, third) {
			t.Errorf("the third build started before the earlier waiting one")
		}
		workSecond.open()
		workThird.wait(t, "the last build to start after the second finished")
		workThird.open()
		f.waitStatusOf(t, first, model.EffortComplete)
		f.waitStatusOf(t, second, model.EffortComplete)
		f.waitStatusOf(t, third, model.EffortComplete)
	})
}

// 2.7: a build in front is any earlier unfinished effort (building, waiting or
// still being planned), oldest first, and a restart keeps that order.
func TestBuildsInFrontIncludeWaitingAndPlanned(t *testing.T) {
	ctx := context.Background()
	f := newTurnsFix(t)
	makeEffort := func(title string) int64 {
		ef, err := f.st.CreateEffortInTurn(ctx, "t", f.slug, title, false)
		if err != nil {
			t.Fatal(err)
		}
		return ef.ID
	}
	done := makeEffort("Done")
	running := makeEffort("Building")
	waiting := makeEffort("Waiting")
	planned := makeEffort("Planning")
	target := makeEffort("Target")
	abandoned := makeEffort("Abandoned")
	makeEffort("Later")
	setStatus := func(id int64, status string) {
		if _, err := f.st.UpdateEffort(ctx, "t", id, store.EffortPatch{Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	setStatus(done, model.EffortComplete)
	setStatus(running, model.EffortRunning)
	setStatus(planned, model.EffortPlanning)
	setStatus(abandoned, model.EffortAbandoned)
	check := func() {
		ef, err := f.st.GetEffort(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.eng.buildsInFront(ctx, ef)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, o := range got {
			ids = append(ids, o.ID)
		}
		want := []int64{running, waiting, planned}
		if !slices.Equal(ids, want) {
			t.Errorf("builds in front = %v, want %v (earlier unfinished efforts, oldest first)", ids, want)
		}
	}
	check()
	f.restart()
	check()
}

// 3.1: a restart in the middle keeps the arrival order of the requirements.
func TestRestartKeepsTheSameOrder(t *testing.T) {
	ctx := context.Background()
	f := newTurnsFix(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "shared.txt holds a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "shared.txt holds another greeting"))
	third := f.addEffort(t, "Third", turnsFRD("R1", "shared.txt holds a third greeting"))
	f.restart()
	order := make(chan int64, 6)
	record := func(effort int64, file, text string) func(runner.Request) error {
		return func(r runner.Request) error {
			order <- effort
			return writeAt(file, text)(r)
		}
	}
	f.fake.Script(rolePlanner,
		turnsMatched(first, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(second, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(third, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
		turnsMatched(third, runner.Step{Reply: turnsPlan("R1", "shared.txt")}),
	)
	f.fake.Script(rolePlanReviewer,
		turnsMatched(first, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
		turnsMatched(second, runner.Step{Reply: approveReply}),
		turnsMatched(third, runner.Step{Reply: approveReply}),
		turnsMatched(third, runner.Step{Reply: approveReply}),
	)
	workFirst := f.scriptHeldBuild(first, func(r runner.Request) error {
		order <- first
		return writeAt("shared.txt", "from first\n")(r)
	})
	f.fake.Script("worker",
		turnsMatched(second, runner.Step{Reply: workerOK, Edit: record(second, "shared.txt", "from second\n")}),
		turnsMatched(third, runner.Step{Reply: workerOK, Edit: record(third, "shared.txt", "from third\n")}),
	)
	f.fake.Script("reviewer",
		turnsMatched(second, runner.Step{Reply: reviewPass}),
		turnsMatched(third, runner.Step{Reply: reviewPass}),
	)
	f.turnsStart(t)
	f.planEffort(t, first)
	workFirst.wait(t, "the first build to start")
	f.planEffort(t, second)
	f.planEffort(t, third)
	turnsRequireInFront(t, f, second, first)
	turnsRequireInFront(t, f, third, first, second)
	waitFor(t, "the later builds to be planned and wait for the shared file", func() bool {
		_ = f.eng.AdvancePlans(ctx)
		for _, id := range []int64{second, third} {
			v, err := f.eng.BuildView(ctx, f.slug, id)
			if err != nil || v.Phase != PhaseQueued || !strings.Contains(v.Waiting, "shared.txt") {
				return false
			}
		}
		return true
	})
	workFirst.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	f.waitStatusOf(t, second, model.EffortComplete)
	f.waitStatusOf(t, third, model.EffortComplete)
	var got []int64
	for range 3 {
		got = append(got, <-order)
	}
	want := []int64{first, second, third}
	if !slices.Equal(got, want) {
		t.Errorf("build order after the restart = %v, want arrival order %v", got, want)
	}
}
