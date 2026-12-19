package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// MB8: pass rates per model count infra outcomes apart.
func TestE2_ModelStats(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	ctx := context.Background()
	finish := func(role, backend, mdl, outcome string) {
		t.Helper()
		st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: role, Backend: backend, Model: mdl})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
			t.Fatal(err)
		}
		if err := e.st.FinishStage(ctx, st.ID, outcome, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	finish("planner", "b1", "m1", "pass")
	finish("planner", "b1", "m1", "pass")
	finish("planner", "b1", "m1", "repair")
	finish("planner", "b1", "m1", "infra:crash")
	finish("planner", "b1", "m2", "blocked")

	if got := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK)); len(got) != 2 {
		t.Fatalf("stats = %+v", got)
	} else {
		m1 := got[0]
		if m1.Model != "m1" || m1.Passed != 2 || m1.Failed != 1 || m1.Infra != 1 || m1.Stages != 4 {
			t.Fatalf("m1 = %+v", m1)
		}
		if m1.PassRate < 0.66 || m1.PassRate > 0.67 {
			t.Fatalf("m1 pass rate = %v, want 2/3", m1.PassRate)
		}
		if got[1].Model != "m2" || got[1].PassRate != 0 || got[1].Failed != 1 {
			t.Fatalf("m2 = %+v", got[1])
		}
	}
}

func TestE2_ModelStatsEmptyIsAnArray(t *testing.T) {
	e := newEnv(t, envOpt{})
	if body := string(e.ok("GET", "/api/stats/models", nil, http.StatusOK)); body != "[]\n" {
		t.Fatalf("body = %q", body)
	}
}

// GIT4: the merge and push commands exist only for a complete effort.
func TestE4_GitCommandsNeedACompleteEffort(t *testing.T) {
	e := newEnv(t, envOpt{engineGit: true})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	path := "/api/projects/p1/efforts/" + itoa(ef.ID) + "/git-commands"
	e.ok("GET", path, nil, http.StatusConflict)
	complete := "complete"
	if _, err := e.st.UpdateEffort(context.Background(), "test", ef.ID, store.EffortPatch{Status: &complete, IntegrationBranch: strPtr("af/integ")}); err != nil {
		t.Fatal(err)
	}
	body := decode[struct {
		Commands []string
		Branch   string
		Commits  []any
	}](t, e.ok("GET", path, nil, http.StatusOK))
	got := body.Commands
	if body.Branch != "af/integ" || body.Commits == nil {
		t.Fatalf("branch = %q, commits = %v", body.Branch, body.Commits)
	}
	if len(got) != 5 || got[3] != "git merge --no-ff 'af/integ'" {
		t.Fatalf("commands = %q", got)
	}
}

func strPtr(s string) *string { return &s }

// H3b: stats carry time, tokens, tier and family, and can be limited to one project.
func TestH3b_ModelStatsCarryTimeTokensTierAndFilterByProject(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	e.addProject("p2")
	ctx := context.Background()
	mk := func(slug string) int64 {
		ef := decode[EffortView](t, e.ok("POST", "/api/projects/"+slug+"/efforts", map[string]any{"title": "src"}, http.StatusCreated))
		return ef.ID
	}
	e1, e2 := mk("p1"), mk("p2")
	if err := e.st.CreateBackend(ctx, "t", store.Backend{Name: "b1", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "qwen3-coder:30b", Tier: 2}}}); err != nil {
		t.Fatal(err)
	}
	finish := func(effort int64, outcome string) {
		t.Helper()
		st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: effort, Role: "planner", Backend: "b1", Model: "qwen3-coder:30b"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
			t.Fatal(err)
		}
		if err := e.st.FinishStage(ctx, st.ID, outcome, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	finish(e1, "pass")
	finish(e1, "pass")
	finish(e2, "repair")

	all := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK))
	if len(all) != 1 || all[0].Stages != 3 || all[0].Tier != 2 || all[0].Family != "qwen3-coder:30b" {
		t.Fatalf("all = %+v", all)
	}
	one := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models?project=p1", nil, http.StatusOK))
	if len(one) != 1 || one[0].Stages != 2 || one[0].Passed != 2 {
		t.Fatalf("p1 = %+v", one)
	}
	none := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models?project=nope", nil, http.StatusOK))
	if len(none) != 0 {
		t.Fatalf("unknown project = %+v", none)
	}
}

// H7: unparseable output is a strike, three bench the model, and clearing
// forgives them.
func TestH7_StatsShowStrikesAndClearForgives(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	ctx := context.Background()
	bad := func() {
		t.Helper()
		st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "b1", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
			t.Fatal(err)
		}
		if err := e.st.FinishStage(ctx, st.ID, "infra:unparseable", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	row := func() ModelStat {
		t.Helper()
		got := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK))
		if len(got) != 1 {
			t.Fatalf("stats = %+v", got)
		}
		return got[0]
	}
	bad()
	bad()
	if r := row(); r.Strikes != 2 || r.Benched {
		t.Fatalf("after two: %+v", r)
	}
	bad()
	if r := row(); r.Strikes != 3 || !r.Benched {
		t.Fatalf("after three: %+v", r)
	}
	e.field("POST", "/api/strikes/clear", map[string]any{"backend": "b1"}, "strikes")
	time.Sleep(3 * time.Millisecond)
	e.ok("POST", "/api/strikes/clear", map[string]any{"backend": "b1", "model": "m1", "role": "planner"}, http.StatusNoContent)
	if r := row(); r.Strikes != 0 || r.Benched || r.StrikesTotal != 3 {
		t.Fatalf("after clear: %+v (the lifetime total must stay 3)", r)
	}
	h := decode[StrikeHistory](t, e.ok("GET", "/api/strikes", nil, http.StatusOK))
	if h.Total != 3 || len(h.Events) != 3 || len(h.Daily) != 1 || h.Daily[0].Count != 3 || h.Daily[0].Kind != "unparseable" || h.Daily[0].Model != "m1" {
		t.Fatalf("history = %+v", h)
	}
	if h.Events[0].Counted || h.Events[0].Ended != "cleared" || h.Events[0].Project != "p1" || h.Events[0].Effort != ef.ID {
		t.Fatalf("event = %+v", h.Events[0])
	}
	if n := decode[StrikeHistory](t, e.ok("GET", "/api/strikes?project=other", nil, http.StatusOK)).Total; n != 0 {
		t.Fatalf("project filter let %d through", n)
	}
	if n := len(decode[StrikeHistory](t, e.ok("GET", "/api/strikes?limit=2", nil, http.StatusOK)).Events); n != 2 {
		t.Fatalf("limit gave %d events", n)
	}
}

// H7: a success by the model ends its streak, so two strikes then a pass is
// back to zero and the model is not benched by a later third strike.
func TestH7_ASuccessResetsTheStreak(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	ctx := context.Background()
	run := func(outcome string) {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "b1", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
			t.Fatal(err)
		}
		if err := e.st.FinishStage(ctx, st.ID, outcome, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []string{"infra:unparseable", "infra:unparseable", "pass", "infra:unparseable"} {
		run(o)
	}
	got := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK))
	if len(got) != 1 || got[0].Strikes != 1 || got[0].StrikesTotal != 3 || got[0].Benched {
		t.Fatalf("stats = %+v, want streak 1, total 3, not benched", got)
	}
}

// FR-11/AC-7: the rollup keeps the stats totals once a merged effort's rows
// are deleted.
func TestE2_ModelStatsTotalsHoldAfterClean(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	ctx := context.Background()
	st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "b1", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.FinishStage(ctx, st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB().ExecContext(ctx, `UPDATE stages SET tokens = 42, started = 1000, finished = 2000 WHERE id = ?`, st.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteEffortRows(ctx, ef.ID); err != nil {
		t.Fatal(err)
	}
	got := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK))
	if len(got) != 1 {
		t.Fatalf("stats = %+v, want one rollup row", got)
	}
	if got[0].Tokens != 42 {
		t.Fatalf("tokens = %d, want 42", got[0].Tokens)
	}
	if got[0].TotalMS != 1000 {
		t.Fatalf("total ms = %d, want 1000", got[0].TotalMS)
	}
	efforts, tasks, attempts, tokens, _, seconds, err := e.st.RollupTotals(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if efforts != 1 || tokens != 42 || seconds != 1 {
		t.Fatalf("rollup = (%d,%d,%d,%d,%d), want efforts 1 tokens 42 seconds 1", efforts, tasks, attempts, tokens, seconds)
	}
}

// FR-3: a backend/model label overrides the name table for the stats family.
func TestH3b_ModelStatsFamilyFromResolverLabel(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ctx := context.Background()
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "src"}, http.StatusCreated))
	if err := e.st.AddFamily(ctx, "t", "deepseek"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.CreateBackend(ctx, "t", store.Backend{Name: "b1", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "qwen3-coder:30b", Tier: 2, Family: "deepseek"}}}); err != nil {
		t.Fatal(err)
	}
	st, err := e.st.CreateStage(ctx, store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "b1", Model: "qwen3-coder:30b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.StartStage(ctx, st.ID, "job"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.FinishStage(ctx, st.ID, "pass", "", nil); err != nil {
		t.Fatal(err)
	}
	got := decode[[]ModelStat](t, e.ok("GET", "/api/stats/models", nil, http.StatusOK))
	if len(got) != 1 || got[0].Family != "deepseek" {
		t.Fatalf("stats = %+v, want family deepseek", got)
	}
}

// R5: GET /api/attention uses the engine's cached attention result, so two
// calls inside the cache window compute once.
func TestR5_AttentionHandlerUsesCache(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("GET", "/api/attention", nil, http.StatusOK)
	e.ok("GET", "/api/attention", nil, http.StatusOK)
	if got := e.eng.AttentionComputations(); got != 1 {
		t.Fatalf("attention computations = %d, want 1", got)
	}
}
