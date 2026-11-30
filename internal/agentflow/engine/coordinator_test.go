package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// newCoordinatorBlocked is a run with one task stopped on needs_files (the worker
// asked for a file outside its list) and the coordinator role listed after the
// worker and reviewer: an attention item the coordinator can act on.
func newCoordinatorBlocked(t *testing.T, coordinators ...string) *chainRun {
	t.Helper()
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "port the truce", Prompt: "Port the truce into `src/rules/truce.go`.",
		Acceptance: []string{"ok"}, FilesTouched: []string{"src/rules/truce.go"}}}
	c := newChainRun(t, nil, defs)
	if len(coordinators) > 0 {
		c.candidates("global", "", "coordinator", coordinators...)
	}
	c.fake.Script("worker", runner.Step{Reply: workerNeedsState, Edit: func(r runner.Request) error {
		if err := os.MkdirAll(filepath.Join(r.Workdir, "src/rules"), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(r.Workdir, "src/rules/truce.go"), []byte("package rules\n"), 0o644)
	}})
	c.run()
	waitFor(t, "the task stops for files", func() bool {
		as := c.attempts(0)
		return len(as) == 1 && as[0].Outcome == model.OutcomeBlocked
	})
	// Attention lists a running effort's stopped tasks; the run leaves the effort
	// as it was, so set it to running here.
	ctx := context.Background()
	ef, err := c.st.GetEffort(ctx, c.effort)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.st.UpdateEffortStatusIf(ctx, "t", c.effort, ef.Status, model.EffortRunning); err != nil || !ok {
		t.Fatalf("effort to running: %v %v", ok, err)
	}
	return c
}

// coordinatorStages is the effort's coordinator stages, oldest first.
func coordinatorStages(t *testing.T, c *chainRun) []model.Stage {
	t.Helper()
	sts, err := c.st.ListEffortStages(context.Background(), c.effort)
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Stage
	for _, st := range sts {
		if st.Role == "coordinator" {
			out = append(out, st)
		}
	}
	return out
}

// coordinatorRuns is the applied runs in the audit log, oldest first.
func coordinatorRuns(t *testing.T, c *chainRun) []coordinatorRunEvent {
	t.Helper()
	evs, err := c.eng.coordinatorEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []coordinatorRunEvent
	for _, ev := range evs {
		if ev.Action != eventCoordinatorRun {
			continue
		}
		var d coordinatorRunEvent
		if err := json.Unmarshal([]byte(ev.DetailJSON), &d); err != nil {
			t.Fatalf("run event %d: %v", ev.ID, err)
		}
		out = append(out, d)
	}
	return out
}

// AF-19 item 7: the check rides the engine's tick and starts nothing when nothing
// needs a coordinator.
func TestCoordinatorTickLeavesAnEmptyServiceAlone(t *testing.T) {
	c := newChainRun(t, nil, chainDefs())
	c.candidates("global", "", "coordinator", "gpu/m1")
	ctx := context.Background()
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	if sts := coordinatorStages(t, c); len(sts) != 0 {
		t.Fatalf("a run started with nothing to do: %+v", sts)
	}
	if evs, err := c.eng.coordinatorEvents(ctx); err != nil || len(evs) != 0 {
		t.Fatalf("events = %+v, %v", evs, err)
	}
}

// AF-19 item 3: a run whose model is rate limited rests that model and the next
// tick walks to the next candidate.
func TestCoordinatorWalksToTheNextCandidateAfterARateLimit(t *testing.T) {
	c := newCoordinatorBlocked(t, "gpu/m1", "gpu/m2")
	ctx := context.Background()
	c.fake.Script("coordinator", runner.Step{ErrClass: runner.ErrRateLimit})
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first run ends", func() bool { return len(doneCoordinator(c)) == 1 })
	c.fake.Script("coordinator", runner.Step{Reply: `{"summary":"nothing to move yet","actions":[]}`})
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second run ends", func() bool { return len(doneCoordinator(c)) == 2 })
	sts := coordinatorStages(t, c)
	if sts[0].Model != "m1" || sts[0].Outcome != OutcomeInfraRateLimit {
		t.Fatalf("first run = %s/%s %s", sts[0].Backend, sts[0].Model, sts[0].Outcome)
	}
	if sts[1].Model != "m2" {
		t.Fatalf("the second run did not fall through to the next candidate: %s/%s", sts[1].Backend, sts[1].Model)
	}
	rests, err := c.st.ModelRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rested bool
	for _, r := range rests {
		if r.Model == "m1" {
			rested = true
		}
	}
	if !rested {
		t.Fatalf("the rate-limited model is not resting: %+v", rests)
	}
}

// doneCoordinator is the finished coordinator stages of a run.
func doneCoordinator(c *chainRun) []model.Stage {
	sts, err := c.st.ListEffortStages(context.Background(), c.effort)
	if err != nil {
		return nil
	}
	var out []model.Stage
	for _, st := range sts {
		if st.Role == "coordinator" && st.State == model.StageDone {
			out = append(out, st)
		}
	}
	return out
}

// AF-19 item 3: with every candidate down the tick starts nothing and says so in
// the attention list.
func TestCoordinatorAsksWhenNoCandidateIsEligible(t *testing.T) {
	c := newCoordinatorBlocked(t, "gpu/m1", "gpu/m2")
	ctx := context.Background()
	now := time.Now()
	for _, m := range []string{"m1", "m2"} {
		if _, err := c.st.RestModel(ctx, "gpu", m, "test", 10*time.Minute, 10*time.Minute, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	if sts := coordinatorStages(t, c); len(sts) != 0 {
		t.Fatalf("a run started with every candidate resting: %+v", sts)
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range items {
		if it.Kind == "coordinator_unavailable" {
			found = true
		}
	}
	if !found {
		t.Fatalf("attention = %+v", items)
	}
}

// AF-19 items 4 and 5: an action that stays with the owner is refused and asked
// as a question, an allowed one is applied, and coordinator_actions_per_run caps
// how many are applied.
func TestCoordinatorRefusesOwnerActionsAndCapsTheRun(t *testing.T) {
	c := newCoordinatorBlocked(t, "gpu/m1", "gpu/m2")
	ctx := context.Background()
	if err := c.st.UpdateSettings(ctx, "t", map[string]string{"coordinator_actions_per_run": "1"}); err != nil {
		t.Fatal(err)
	}
	reply := `{"summary":"the branch is ready but the task needs its note","actions":[` +
		`{"kind":"merge","project":"` + c.slug + `","task":"T1","reason":"the work is done and reviewed"},` +
		`{"kind":"note","project":"` + c.slug + `","task":"T1","note":"keep the new API; the finding is about the old one","reason":"the finding is stale"},` +
		`{"kind":"retry","project":"` + c.slug + `","task":"T1","reason":"the note should let it finish"}]}`
	c.fake.Script("coordinator", runner.Step{Reply: reply})
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run ends", func() bool { return len(doneCoordinator(c)) == 1 })
	if err := c.eng.CoordinatorTick(ctx); err != nil {
		t.Fatal(err)
	}
	// The stage's prompt carries the attention list and the action cap.
	calls := c.fake.CallsFor("coordinator")
	if len(calls) != 1 {
		t.Fatalf("coordinator calls = %d, want 1", len(calls))
	}
	if p := calls[0].Prompt; !contains(p, "T1") || !contains(p, "At most 1 actions") || !contains(p, "## What needs attention now") {
		t.Fatalf("the run's prompt is missing the attention list or the cap:\n%.1200s", p)
	}
	runs := coordinatorRuns(t, c)
	if len(runs) != 1 {
		t.Fatalf("applied runs = %d, want 1", len(runs))
	}
	rep := runs[0]
	if len(rep.Refused) != 1 || rep.Refused[0].Kind != "merge" {
		t.Fatalf("refused = %+v, want the merge", rep.Refused)
	}
	if len(rep.Applied) != 1 || rep.Applied[0].Kind != "note" {
		t.Fatalf("applied = %+v, want only the note", rep.Applied)
	}
	if rep.Skipped != 1 {
		t.Fatalf("skipped = %d, want 1 past coordinator_actions_per_run", rep.Skipped)
	}
	var asked bool
	for _, q := range rep.Questions {
		if len(q.Question) > 0 {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("a refused action asked no question: %+v", rep.Questions)
	}
	tk, err := c.st.GetTask(ctx, c.tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "COORDINATOR NOTE (coordinator:m1"; !contains(tk.Prompt, want) {
		t.Fatalf("the note did not reach the task prompt:\n%s", tk.Prompt)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// AF-19 item 7: the schedule and the day's cap gate a run.
func TestCoordinatorDueFollowsTheScheduleAndTheDayCap(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	set := store.Settings{CoordinatorCheckMinutes: 60, CoordinatorRunsPerDay: 2}
	at := func(minAgo int, action, detail string) store.Event {
		return store.Event{TS: now.Add(-time.Duration(minAgo) * time.Minute), Action: action, DetailJSON: detail}
	}
	start := func(minAgo int) store.Event { return at(minAgo, eventCoordinatorStart, `{"stage":1}`) }
	run := func(minAgo int, infra bool) store.Event {
		if infra {
			return at(minAgo, eventCoordinatorRun, `{"stage":1,"infra":true}`)
		}
		return at(minAgo, eventCoordinatorRun, `{"stage":1}`)
	}
	unavailable := func(minAgo int) store.Event { return at(minAgo, eventCoordinatorUnavailable, `{"reason":"none"}`) }
	cases := []struct {
		name string
		set  store.Settings
		evs  []store.Event
		want bool
	}{
		{"first check", set, nil, true},
		{"inside the period", set, []store.Event{run(10, false)}, false},
		{"the period passed", set, []store.Event{run(61, false)}, true},
		{"a run that could not be made retries at once", set, []store.Event{run(1, true)}, true},
		{"an unavailable check waits for the period", set, []store.Event{unavailable(10)}, false},
		{"the day cap is used up", set, []store.Event{start(600), start(300)}, false},
		{"the day cap counts only the last day", set, []store.Event{start(25 * 60), start(26 * 60)}, true},
		{"zero runs per day means no cap", store.Settings{CoordinatorCheckMinutes: 60, CoordinatorRunsPerDay: 0}, []store.Event{start(30)}, true},
		{"off", store.Settings{CoordinatorCheckMinutes: 0}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coordinatorDue(tc.set, tc.evs, now); got != tc.want {
				t.Fatalf("coordinatorDue = %v, want %v", got, tc.want)
			}
		})
	}
}

// A question that names its exact task is cleared once that task passes or is
// overridden, while the same task key in another effort keeps its question. A
// legacy free-text question, and a reference that does not resolve, stay
// visible: a bad reference must never hide a decision from the owner.
func TestCoordinatorAttentionClearsResolvedTaskQuestion(t *testing.T) {
	h := newHarness(t)
	h.start()
	t.Cleanup(h.eng.Close)
	ctx := context.Background()
	defs := []model.TaskDef{{Key: "T1", Phase: "P", Title: "port the truce", Prompt: "Port the truce.", Acceptance: []string{"ok"}}}
	efforts := map[string]int64{}
	tasks := map[string][]model.Task{}
	for _, slug := range []string{"alpha", "beta"} {
		repo := t.TempDir()
		gitT(t, repo, "init", "-q", "-b", "main")
		writeFile(t, filepath.Join(repo, "README"), "readme\n")
		gitT(t, repo, "add", "-A")
		gitT(t, repo, "commit", "-q", "-m", "initial")
		if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
			t.Fatal(err)
		}
		ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
		if err != nil {
			t.Fatal(err)
		}
		q, err := h.st.SaveQueue(ctx, "t", ef.ID, defs)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
			t.Fatal(err)
		}
		ts, err := h.st.ListTasks(ctx, ef.ID)
		if err != nil {
			t.Fatal(err)
		}
		efforts[slug], tasks[slug] = ef.ID, ts
	}
	// Both efforts are active scopes and both hold a task keyed T1; beta's is
	// resolved by hand, so only its question may go.
	if err := h.st.OverrideTask(ctx, "owner", tasks["beta"][0].ID, "closed by decision"); err != nil {
		t.Fatal(err)
	}
	questions := []schema.CoordinatorQuestion{
		{Question: "Alpha: merge T1?", Project: "alpha", Effort: efforts["alpha"], Task: "T1"},
		{Question: "Beta: merge T1?", Project: "beta", Effort: efforts["beta"], Task: "T1"},
		{Question: "Alpha: is T1 still blocked?", Project: "alpha", Effort: efforts["beta"], Task: "T1"},
		{Question: "Anything else on the runbook?"},
	}
	if !questions[0].Ref() || questions[3].Ref() {
		t.Fatalf("Ref = %v/%v, want true for the referenced question and false for the legacy one", questions[0].Ref(), questions[3].Ref())
	}
	encodedQuestions, err := json.Marshal(questions)
	if err != nil {
		t.Fatal(err)
	}
	reply := fmt.Sprintf(`{"summary":"Two task references","questions":%s,{"question":"Question with malformed reference","project":"beta","effort":"%d","task":"T1"}]}`, encodedQuestions[:len(encodedQuestions)-1], efforts["beta"])
	decoded, err := schema.Parse[schema.CoordinatorOut](json.RawMessage(reply))
	if err != nil {
		t.Fatalf("malformed reference rejected unrelated questions: %v", err)
	}
	if len(decoded.Questions) != 5 || decoded.Questions[4].Ref() {
		t.Fatalf("malformed reference was not preserved as an unlinked question: %+v", decoded.Questions)
	}
	if err := h.eng.noteCoordinator(ctx, "coordinator:m1", eventCoordinatorRun, json.RawMessage(reply)); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, it := range items {
		if it.Kind == "coordinator_question" {
			asked = append(asked, it.Message)
		}
	}
	if len(asked) != 1 {
		t.Fatalf("coordinator questions = %d, want one item: %v", len(asked), asked)
	}
	msg := asked[0]
	if !contains(msg, "Alpha: merge T1?") {
		t.Fatalf("the unresolved question in alpha is gone:\n%s", msg)
	}
	if want := fmt.Sprintf("task T1 in alpha effort %d", efforts["alpha"]); !contains(msg, want) {
		t.Fatalf("the alpha question does not name its effort (%q):\n%s", want, msg)
	}
	if contains(msg, "Beta: merge T1?") {
		t.Fatalf("the resolved question in beta is still asked:\n%s", msg)
	}
	if !contains(msg, "Alpha: is T1 still blocked?") {
		t.Fatalf("a question with an unresolvable reference was hidden:\n%s", msg)
	}
	if !contains(msg, "Anything else on the runbook?") {
		t.Fatalf("the legacy question was hidden:\n%s", msg)
	}
	if !contains(msg, "Question with malformed reference") {
		t.Fatalf("the question with a malformed reference was hidden:\n%s", msg)
	}
}

func TestCoordinatorExcludesClaudeAtSelectionAndExecution(t *testing.T) {
	ctx := context.Background()
	h := newDispHarness(t)
	h.addBackend("gateway", 2, false, false, "claude-sonnet-5-5", "beam")
	direct := h.backend("native", 2)
	direct.APIType = "claude"
	direct.Models = []store.BackendModel{{Model: "sonnet"}}
	if err := h.eng.AddBackend(ctx, "test", direct); err != nil {
		t.Fatal(err)
	}
	p := store.Project{Slug: "coordpolicy", RepoPath: t.TempDir(), ModelScope: "any"}
	if err := os.Mkdir(filepath.Join(p.RepoPath, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := h.st.CreateProject(ctx, "test", p); err != nil {
		t.Fatal(err)
	}
	assertPick := func(label, want string) {
		t.Helper()
		pick, reason, err := h.eng.pickCoordinator(ctx, p)
		if err != nil || pick.Model != want || (want == "" && reason == "") {
			t.Errorf("%s: picked %+v, reason %q, err %v; want %q", label, pick, reason, err, want)
		}
	}
	assertPick("unconfigured", "")
	h.candidates("global", "", "coordinator", "native/sonnet", "gateway/claude-sonnet-5-5", "gateway/beam")
	assertPick("global", "beam")
	if _, err := h.st.RestModel(ctx, "native", "sonnet", "rate limit", time.Hour, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.st.SetModelHold(ctx, "native", "sonnet", true); err != nil {
		t.Fatal(err)
	}
	assertPick("excluded candidate holding its rest", "beam")
	h.candidates("project", p.Slug, "coordinator", "gateway/claude-sonnet-5-5")
	assertPick("only excluded in project", "")
	st := model.Stage{Role: "coordinator", Backend: "native", Model: "sonnet"}
	var tokens int64
	res := h.eng.modelCall(ctx, nil, st, StagePayload{Project: p.Slug}, &tokens)
	if res.Outcome != OutcomeInfraRerouted || tokens != 0 {
		t.Fatalf("previously queued native Claude stage: outcome %s, tokens %d", res.Outcome, tokens)
	}
}

func TestCoordinatorEmptyListStartsNoStageAndShowsOneNotice(t *testing.T) {
	c := newCoordinatorBlocked(t)
	ctx := context.Background()
	c.addBackend("implicit", 1, false, false, "claude-sonnet-5-5", "beam")
	for range 2 {
		if err := c.eng.CoordinatorTick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := coordinatorStages(t, c); len(got) != 0 {
		t.Fatalf("stages = %+v", got)
	}
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, item := range items {
		if item.Kind == "coordinator_unavailable" {
			if !strings.Contains(item.Message, "coordinator has no candidates") {
				t.Fatalf("unexpected message: %s", item.Message)
			}
			n++
		}
	}
	if n != 1 {
		t.Fatalf("got %d coordinator notices, want one", n)
	}
}

func TestCoordinatorRetriesCredentialRejectionOnAnotherBackend(t *testing.T) {
	c := newCoordinatorBlocked(t)
	c.addBackend("reserve", 1, false, false, "other")
	c.candidates("global", "", "coordinator", "gpu/m1", "gpu/m2", "reserve/other")
	c.fake.Script("coordinator", runner.Step{ErrClass: runner.ErrCredentialRejected},
		runner.Step{Reply: `{"summary":"nothing to move yet","actions":[]}`})
	for n := 1; n <= 2; n++ {
		if err := c.eng.CoordinatorTick(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "coordinator completion", func() bool { return len(doneCoordinator(c)) == n })
	}
	st := doneCoordinator(c)
	if st[0].Outcome != OutcomeInfraCredential || st[1].Outcome != OutcomePass || st[1].Backend != "reserve" {
		t.Fatalf("coordinator outcomes %s then %s on %s", st[0].Outcome, st[1].Outcome, st[1].Backend)
	}
}
