package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const (
	portAsk       = "A greeter that listens on port 7070 and serves GET /api/hello"
	draftWithPort = `{"title":"Greeter","objective":"Serve a greeting on port 7070.","requirements":[{"description":"GET /api/hello returns hello"}],"acceptance_criteria":[{"criterion":"GET /api/hello returns hello"}]}`
)

// H1: a draft that drops an exact string of the request (the port) gets one
// more try whose prompt names the string; a draft that still drops it fails
// with the string named, and the FRD stays as it was.
func TestH1_DraftThatDropsTheRequestsPortIsRetriedThenAccepted(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: draftReply}, runner.Step{Reply: draftWithPort})
	f.startEngine()
	ctx := context.Background()
	if err := f.eng.StartDraft(ctx, "alice", f.effort, DraftRequest{Purpose: PurposeDraft, Description: portAsk}); err != nil {
		t.Fatal(err)
	}
	if v := f.waitDraft("idle"); v.Error != "" {
		t.Fatalf("state = %+v", v)
	}
	calls := f.fake.CallsFor("planner")
	if len(calls) != 2 {
		t.Fatalf("planner calls = %d, want the draft and one retry", len(calls))
	}
	for i, c := range calls {
		if !strings.Contains(c.Prompt, "Exact strings that must appear") || !strings.Contains(c.Prompt, "`7070`") || !strings.Contains(c.Prompt, "`/api/hello`") {
			t.Fatalf("call %d does not name the exact strings:\n%s", i, c.Prompt)
		}
	}
	frd, rev := f.latestFRD()
	if rev != 2 || !strings.Contains(model.FRDText(frd), "7070") {
		t.Fatalf("revision %d, FRD text %q", rev, model.FRDText(frd))
	}
}

func TestH1_DraftThatKeepsDroppingAStringFailsNamingIt(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply})
	f.startEngine()
	ctx := context.Background()
	if err := f.eng.StartDraft(ctx, "alice", f.effort, DraftRequest{Purpose: PurposeDraft, Description: portAsk}); err != nil {
		t.Fatal(err)
	}
	v := f.waitDraft("failed")
	if !strings.Contains(v.Error, "7070") || !strings.Contains(v.Error, "/api/hello") {
		t.Fatalf("error = %q, want the missing strings named", v.Error)
	}
	if n := len(f.fake.CallsFor("planner")); n != 4 {
		t.Fatalf("planner calls = %d, want the draft and three retries", n)
	}
	if _, rev := f.latestFRD(); rev != 1 {
		t.Fatalf("a failed draft changed the FRD: revision %d", rev)
	}
}

// A request without exact strings is never retried or failed on their account.
func TestH1_DescriptionWithoutExactStringsIsNotChecked(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: draftReply})
	f.startEngine()
	if err := f.eng.StartDraft(context.Background(), "alice", f.effort, DraftRequest{Purpose: PurposeDraft, Description: "make a friendly greeter"}); err != nil {
		t.Fatal(err)
	}
	f.waitDraft("idle")
	if n := len(f.fake.CallsFor("planner")); n != 1 {
		t.Fatalf("planner calls = %d", n)
	}
}

const (
	compileNoPath   = `{"tasks":[{"id":"T001","phase":"P1","title":"api","prompt":"create the endpoints in api.go","acceptance":["R1: the endpoints answer","AC1: it answers"],"files_touched":["api.go"]}]}`
	compileWithPath = `{"tasks":[{"id":"T001","phase":"P1","title":"api","prompt":"create GET /api/hello in api.go","acceptance":["R1: GET /api/hello returns hello","AC1: it answers"],"files_touched":["api.go"]}]}`
)

// H1: the worker and the reviewer see the approved requirement behind a
// criterion word for word, so a paraphrase cannot hide a path or a port.
func TestH1_WorkerAndReviewerPromptsCarryTheApprovedRequirementText(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	for _, role := range []string{"worker", "reviewer"} {
		fx := h.attemptStage("b-"+role, role)
		frd := `{"title":"T","objective":"o","requirements":[{"id":"R1","description":"Listen on port 7070"},{"id":"R2","description":"POST /api/add adds"}],` +
			`"acceptance_criteria":[{"id":"AC1","requirements":["R2"],"criterion":"POST /api/add returns {result}"}]}`
		if _, err := h.st.SaveDoc(ctx, "t", fx.payload.Effort, model.DocFRD, []byte(frd)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.EditTask(ctx, "t", fx.payload.Effort, model.TaskDef{Key: "T1", Phase: "P1", Title: "first", Prompt: "do it",
			Acceptance: []string{"AC1: adds work"}}); err != nil {
			t.Fatal(err)
		}
		st, err := h.st.GetStage(ctx, fx.stage.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := h.eng.buildPrompt(ctx, st, fx.payload.Project)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"approved requirements behind these criteria", "R2: POST /api/add adds", "AC1: POST /api/add returns {result}"} {
			if !strings.Contains(got, want) {
				t.Fatalf("%s prompt lacks %q:\n%s", role, want, got)
			}
		}
	}
}

// H19: a drafter that links every criterion to every requirement must not
// hand a task the whole FRD; a task that names a requirement is held to the
// requirements it names.
func TestH19_TaskNamingARequirementIsNotGivenEveryLinkedRequirement(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	fx := h.attemptStage("b-narrow", "worker")
	frd := `{"title":"T","objective":"o","requirements":[{"id":"R1","description":"Listen on port 7070"},{"id":"R2","description":"POST /api/add adds"}],` +
		`"acceptance_criteria":[{"id":"AC1","requirements":["R1","R2"],"criterion":"the page loads"}]}`
	if _, err := h.st.SaveDoc(ctx, "t", fx.payload.Effort, model.DocFRD, []byte(frd)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.EditTask(ctx, "t", fx.payload.Effort, model.TaskDef{Key: "T1", Phase: "P1", Title: "first", Prompt: "do it",
		Acceptance: []string{"R1: the server starts", "AC1: the page loads"}}); err != nil {
		t.Fatal(err)
	}
	st, err := h.st.GetStage(ctx, fx.stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.eng.buildPrompt(ctx, st, fx.payload.Project)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "R1: Listen on port 7070") || strings.Contains(got, "R2: POST /api/add adds") {
		t.Fatalf("prompt:\n%s", got)
	}
}

func TestH1_TaskWithoutRequirementReferencesGetsNoSection(t *testing.T) {
	h := newHarness(t)
	h.start()
	fx := h.attemptStage("b-none", "worker")
	st, err := h.st.GetStage(context.Background(), fx.stage.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.eng.buildPrompt(context.Background(), st, fx.payload.Project)
	if err != nil || strings.Contains(got, "approved requirements") {
		t.Fatalf("err %v, prompt:\n%s", err, got)
	}
}

// A draft that gave up is listed for the owner, and the list clears when the
// owner starts the draft again.
func TestAttentionListsAFailedDraft(t *testing.T) {
	f := newPlanFix(t, false)
	f.standardPool()
	f.fake.Script("planner", runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply}, runner.Step{Reply: draftReply})
	f.startEngine()
	ctx := context.Background()
	if items, err := f.eng.Attention(ctx); err != nil || len(items) != 0 {
		t.Fatalf("before anything: %v, %v", items, err)
	}
	if err := f.eng.StartDraft(ctx, "alice", f.effort, DraftRequest{Purpose: PurposeDraft, Description: portAsk}); err != nil {
		t.Fatal(err)
	}
	f.waitDraft("failed")
	items, err := f.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Kind != "draft_failed" || items[0].Effort != f.effort || !strings.Contains(items[0].Message, "7070") || items[0].Since == 0 {
		t.Fatalf("attention = %+v", items)
	}
	if err := f.eng.StartDraft(ctx, "alice", f.effort, DraftRequest{Purpose: PurposeDraft, Description: portAsk}); err != nil {
		t.Fatal(err)
	}
	if items, _ := f.eng.Attention(ctx); len(items) != 0 {
		t.Fatalf("a new draft left the old failure listed: %+v", items)
	}
}

// H26: a plan reviewer that crashes is not handed back to the model that crashed
// before it, and when planning gives up the owner is told (the effort is back
// at draft by then, which the attention list used to skip).
func TestH26_PlanCrashesMoveToOtherModelsAndAreListedWhenPlanningHalts(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 2, false, false, "m1", "m2", "m3", "m4", "m5", "m6")
	f.candidates("global", "", "planner", "gpu/m1")
	f.candidates("global", "", "plan_reviewer", "gpu/m3", "gpu/m4", "gpu/m5", "gpu/m6")
	ctx := context.Background()
	if err := f.st.UpdateSettings(ctx, "t", map[string]string{"max_infra_retries": "3"}); err != nil {
		t.Fatal(err)
	}
	f.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	crash := runner.Step{ErrClass: runner.ErrCrash, Err: os.ErrInvalid}
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", crash, crash, crash)
	f.startEngine()
	if err := f.eng.GeneratePlan(ctx, "alice", f.effort); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "planning halted", func() bool {
		items, _ := f.eng.Attention(ctx)
		return len(items) == 1 && items[0].Kind == "plan_halted"
	})
	seen := map[string]bool{}
	for _, st := range f.effortStages("plan_reviewer") {
		if seen[st.Model] {
			t.Fatalf("the plan reviewer crashed on %s and was handed to it again: %+v", st.Model, f.effortStages("plan_reviewer"))
		}
		seen[st.Model] = true
	}
	if len(seen) != 3 {
		t.Fatalf("critic stages = %d, want 3", len(seen))
	}
}
