package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// H27: Check models tries each model with a one-word prompt, one after the
// other, and records which answered; a model that failed is passed over by the
// pickers with the reason, and a later passing check puts it back.
func TestH27_CheckModelsRecordsEachModelAndFailedOnesAreSkipped(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 2, false, false, "m1", "m2", "m3")
	f.candidates("global", "", "plan_reviewer", "gpu/m1", "gpu/m2", "gpu/m3")
	f.fake.Script("plan_reviewer",
		runner.Step{Reply: "ok"},
		runner.Step{ErrClass: runner.ErrCrash, Err: os.ErrInvalid},
		runner.Step{ErrClass: runner.ErrRateLimit, Err: os.ErrInvalid})
	f.startEngine()
	ctx := context.Background()
	if err := f.eng.CheckModels(ctx, "alice", "gpu"); err != nil {
		t.Fatal(err)
	}
	var v CheckView
	waitFor(t, "check finished", func() bool {
		v, _ = f.eng.CheckStatus(ctx, "gpu")
		return v.State == "idle" && len(v.Results) == 3
	})
	got := map[string]string{}
	for _, c := range v.Results {
		got[c.Model] = c.Class
		if c.OK != (c.Class == "") {
			t.Fatalf("result %+v", c)
		}
	}
	if got["m1"] != "" || got["m2"] != "failing" || got["m3"] != "rate_limited" {
		t.Fatalf("results = %v", got)
	}
	p, err := f.st.GetProject(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	vw, err := f.eng.newView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var why []string
	for _, c := range vw.snap.CandidatesFor("plan_reviewer", f.slug) {
		why = append(why, c.Model+": "+skipReason(vw, p, c, false))
	}
	if why[0] != "m1: " || !strings.Contains(why[1], "failed its check (failing)") || !strings.Contains(why[1], "AF asks it again every 15 minutes") || !strings.Contains(why[2], "(rate_limited)") {
		t.Fatalf("skip reasons = %q", why)
	}
	f.fake.Script("plan_reviewer", runner.Step{Reply: "ok"}, runner.Step{Reply: "ok"}, runner.Step{Reply: "ok"})
	if err := f.eng.CheckModels(ctx, "alice", "gpu"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "recheck", func() bool {
		v, _ = f.eng.CheckStatus(ctx, "gpu")
		if v.State != "idle" {
			return false
		}
		for _, c := range v.Results {
			if !c.OK {
				return false
			}
		}
		return true
	})
	if vw, _ = f.eng.newView(ctx); len(vw.failing) != 0 {
		t.Fatalf("a passing check left %v failing", vw.failing)
	}
}

// H29: a model nobody has rated counts as tier 3 if local and tier 2 if
// hosted; a rating the owner set is kept.
func TestH29_UnratedLocalModelsCountAsLight(t *testing.T) {
	f := newPlanFix(t, true)
	f.addBackend("box", 1, false, false, "a")
	f.addBackend("cloud", 1, true, false, "b")
	snap, err := f.st.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a, b := effectiveTier(snap, "box", "a"), effectiveTier(snap, "cloud", "b"); a != 3 || b != 2 {
		t.Fatalf("unrated local = tier %d, hosted = tier %d, want 3 and 2", a, b)
	}
	// a local model rated strong still never counts above tier 2; a hosted one does
	if err := f.eng.AddBackend(context.Background(), "t", store.Backend{Name: "rated", Host: "http://127.0.0.1:11436", APIType: "ollama", Slots: 1, Models: []store.BackendModel{{Model: "x", Tier: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.AddBackend(context.Background(), "t", store.Backend{Name: "cloud2", Host: "", APIType: "opencode", Hosted: true, Slots: 1, Models: []store.BackendModel{{Model: "y", Tier: 1}}}); err != nil {
		t.Fatal(err)
	}
	snap, _ = f.st.Snapshot(context.Background())
	if l, h := effectiveTier(snap, "rated", "x"), effectiveTier(snap, "cloud2", "y"); l != 2 || h != 1 {
		t.Fatalf("local rated 1 = tier %d, hosted rated 1 = tier %d, want 2 and 1", l, h)
	}
}

// H29: before a run starts, Preflight says which role has nothing that can
// serve it and which worker would have no reviewer.
func TestH29_PreflightNamesRolesWithNoModelAndWorkersWithNoReviewer(t *testing.T) {
	f := newPlanFix(t, true)
	f.addBackend("gpu", 2, false, false, "m1", "m2")
	f.candidates("global", "", "planner", "gpu/m1")
	f.candidates("global", "", "plan_reviewer", "gpu/m2")
	f.candidates("global", "", "worker", "gpu/m1")
	f.candidates("global", "", "reviewer", "gpu/m1") // the worker's own model: no one else can review
	ctx := context.Background()
	v, err := f.eng.Preflight(ctx, f.slug)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(v.Problems, "\n")
	if v.OK || !strings.Contains(all, "worker gpu/m1 would have no reviewer") {
		t.Fatalf("preflight = %+v", v)
	}
	f.candidates("global", "", "reviewer", "gpu/m2")
	v, err = f.eng.Preflight(ctx, f.slug)
	if err != nil || !v.OK || len(v.Roles) != 4 {
		t.Fatalf("with a second model to review: %+v (%v)", v, err)
	}
	if err := f.st.SaveModelCheck(ctx, store.ModelCheck{Backend: "gpu", Model: "m2", Class: "failing", Message: "gone", Checked: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if v, _ = f.eng.Preflight(ctx, f.slug); v.OK || !strings.Contains(strings.Join(v.Problems, "\n"), "no model can serve plan_reviewer") {
		t.Fatalf("a role with no candidates: %+v", v)
	}
}

// AF-1: a backend whose stored last check failed is re-checked at startup.
func TestAF1_RecheckFailingBackendsAtStartup(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 1, false, false, "m1")
	f.fake.Script("plan_reviewer", runner.Step{Reply: "ok"})
	ctx := context.Background()
	// store a failing last result for the model
	if err := f.st.SaveModelCheck(ctx, store.ModelCheck{Backend: "gpu", Model: "m1", OK: false, Class: "failing", Checked: f.eng.deps.Clock().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	f.eng.recheckFailingBackends(ctx)
	var v CheckView
	waitFor(t, "recheck finished", func() bool {
		v, _ = f.eng.CheckStatus(ctx, "gpu")
		return v.State == "idle" && len(v.Results) == 1
	})
	if !v.Results[0].OK {
		t.Fatalf("model not rechecked: %+v", v.Results[0])
	}
}

// A model that did not answer once is asked again by AF itself. Nobody has to press anything.
func TestAFAsksAModelAgainThatFailedItsCheck(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 1, false, false, "m1")
	f.fake.Script("plan_reviewer", runner.Step{Reply: "ok"})
	ctx := context.Background()
	set, err := f.st.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	every, now := usageCheckEvery(set), f.eng.deps.Clock()
	f.saveFailedCheck("gpu", "m1", now.Add(-every/2))
	f.eng.askFailedAgain(ctx)
	if v, _ := f.eng.CheckStatus(ctx, "gpu"); v.State != "idle" || v.Results[0].OK {
		t.Fatalf("asked again too early: %+v", v)
	}
	f.saveFailedCheck("gpu", "m1", now.Add(-every))
	f.eng.askFailedAgain(ctx)
	waitFor(t, "the model to be asked again", func() bool {
		v, _ := f.eng.CheckStatus(ctx, "gpu")
		return v.State == "idle" && v.Results[0].OK
	})
}

// The result of a model that the backend no longer has says nothing about the backend.
func TestTheCheckOfAModelThatIsGoneIsNotRepeated(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 1, false, false, "m1")
	ctx := context.Background()
	f.saveFailedCheck("gpu", "gone", f.eng.deps.Clock().Add(-24*time.Hour))
	f.eng.recheckFailingBackends(ctx)
	f.eng.askFailedAgain(ctx)
	v, err := f.eng.CheckStatus(ctx, "gpu")
	if err != nil || v.State != "idle" || len(v.Results) != 1 {
		t.Fatalf("%+v, %v", v, err)
	}
}

// Where AF cannot ask again, as on a seat, a failed check stops counting by itself.
func TestAFailedCheckStopsCountingByItself(t *testing.T) {
	f := newPlanFix(t, false)
	f.addBackend("gpu", 1, false, false, "m1")
	ctx := context.Background()
	set, err := f.st.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := f.eng.deps.Clock()
	f.saveFailedCheck("gpu", "m1", now.Add(-usageCheckEvery(set)))
	if failed, err := f.eng.failedChecks(ctx, now); err != nil || len(failed) != 1 {
		t.Fatalf("%v, %v", failed, err)
	}
	f.saveFailedCheck("gpu", "m1", now.Add(-2*usageCheckEvery(set)))
	if failed, err := f.eng.failedChecks(ctx, now); err != nil || len(failed) != 0 {
		t.Fatalf("%v, %v", failed, err)
	}
}

func (f *planFix) saveFailedCheck(backend, mdl string, at time.Time) {
	f.t.Helper()
	c := store.ModelCheck{Backend: backend, Model: mdl, Class: "unreachable", Checked: at.UnixMilli()}
	if err := f.st.SaveModelCheck(f.t.Context(), c); err != nil {
		f.t.Fatal(err)
	}
}

func TestFR3_PreflightWebDeps(t *testing.T) {
	setupRepo := func(t *testing.T, fn func(repo string)) (string, *Engine) {
		t.Helper()
		h := newHarness(t)
		h.start()
		repo := t.TempDir()
		if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if fn != nil {
			fn(repo)
		}
		slug := "webproj"
		if err := h.st.CreateProject(context.Background(), "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
			t.Fatal(err)
		}
		return slug, h.eng
	}

	t.Run("missing dependency", func(t *testing.T) {
		slug, eng := setupRepo(t, func(repo string) {
			os.MkdirAll(filepath.Join(repo, "web"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "package.json"), []byte(`{"dependencies":{"missingdep":"1.0.0"},"devDependencies":{"alsoMissing":"2.0.0"}}`), 0o644)
		})
		v, err := eng.Preflight(context.Background(), slug)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(v.Problems, "\n")
		if !strings.Contains(all, "missingdep") {
			t.Fatalf("preflight = %+v", v)
		}
	})

	t.Run("present dependency", func(t *testing.T) {
		slug, eng := setupRepo(t, func(repo string) {
			os.MkdirAll(filepath.Join(repo, "web", "node_modules", "presentdep"), 0o755)
			os.MkdirAll(filepath.Join(repo, "web"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "package.json"), []byte(`{"dependencies":{"presentdep":"1.0.0"}}`), 0o644)
		})
		v, err := eng.Preflight(context.Background(), slug)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(v.Problems, "\n")
		if strings.Contains(all, "presentdep") {
			t.Fatalf("preflight = %+v", v)
		}
	})

	t.Run("npm unavailable", func(t *testing.T) {
		t.Setenv("PATH", "")
		slug, eng := setupRepo(t, func(repo string) {
			os.MkdirAll(filepath.Join(repo, "web"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "package.json"), []byte(`{}`), 0o644)
			// tsc available locally
			os.MkdirAll(filepath.Join(repo, "web", "node_modules", ".bin"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "node_modules", ".bin", "tsc"), []byte(""), 0o755)
		})
		v, err := eng.Preflight(context.Background(), slug)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(v.Problems, "\n")
		if !strings.Contains(all, "npm") {
			t.Fatalf("preflight = %+v", v)
		}
	})

	t.Run("tsc unavailable", func(t *testing.T) {
		t.Setenv("PATH", "")
		slug, eng := setupRepo(t, func(repo string) {
			os.MkdirAll(filepath.Join(repo, "web"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "package.json"), []byte(`{}`), 0o644)
			os.MkdirAll(filepath.Join(repo, "web", "node_modules", ".bin"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "node_modules", ".bin", "npm"), []byte(""), 0o755)
		})
		v, err := eng.Preflight(context.Background(), slug)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(v.Problems, "\n")
		if !strings.Contains(all, "tsc") {
			t.Fatalf("preflight = %+v", v)
		}
	})

	t.Run("all present", func(t *testing.T) {
		stubTsc(t)
		// ensure global tools are found; do not wipe PATH
		slug, eng := setupRepo(t, func(repo string) {
			os.MkdirAll(filepath.Join(repo, "web", "node_modules", "dep"), 0o755)
			os.MkdirAll(filepath.Join(repo, "web"), 0o755)
			os.WriteFile(filepath.Join(repo, "web", "package.json"), []byte(`{"dependencies":{"dep":"1.0.0"}}`), 0o644)
		})
		v, err := eng.Preflight(context.Background(), slug)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(v.Problems, "\n")
		if strings.Contains(all, "dep") || strings.Contains(all, "npm") || strings.Contains(all, "tsc") {
			t.Fatalf("preflight = %+v", v)
		}
	})
}
