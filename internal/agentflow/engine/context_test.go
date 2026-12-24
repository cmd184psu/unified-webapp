package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestWindowResolvesServedThenFloor(t *testing.T) {
	cases := []struct {
		name   string
		m      store.BackendModel
		want   int
		source string
	}{
		{"nothing known uses the floor", store.BackendModel{}, 16384, "floor"},
		{"the model max does not count as the served window", store.BackendModel{ContextTokens: 393216}, 16384, "floor"},
		{"a model that supports less than the floor", store.BackendModel{ContextTokens: 8192}, 8192, "model max"},
		{"a learned window", store.BackendModel{WindowTokens: 32768, WindowSource: "observed", ContextTokens: 393216}, 32768, "observed"},
		{"the owner's window", store.BackendModel{WindowTokens: 65536, WindowSource: "set"}, 65536, "set"},
	}
	for _, c := range cases {
		got, src := Window(c.m, 16384)
		if got != c.want || src != c.source {
			t.Errorf("%s: window = %d (%s), want %d (%s)", c.name, got, src, c.want, c.source)
		}
	}
}

// The measured case: a task that writes a Go server, a page and a test was cut
// off at 16K in its repair attempts, and a source file with its test fits.
func TestTaskNeedMatchesWhatWasMeasured(t *testing.T) {
	three := model.TaskDef{Key: "T001", Prompt: strings.Repeat("x", 1200), Acceptance: []string{"R1: a", "R2: b"},
		FilesTouched: []string{"main.go", "calculator.html", "main_test.go"}}
	two := model.TaskDef{Key: "T002", Prompt: strings.Repeat("x", 1200), Acceptance: []string{"R1: a"},
		FilesTouched: []string{"calc.go", "calc_test.go"}}
	if p := QueueContextProblems([]model.TaskDef{two}, []int{16384}); len(p) != 0 {
		t.Errorf("a source file with its test should fit 16K: %v", p)
	}
	p := QueueContextProblems([]model.TaskDef{three, two}, []int{16384})
	if len(p) != 1 || !strings.Contains(p[0], "T001") || !strings.Contains(p[0], "split") {
		t.Fatalf("problems = %v, want one naming T001 and asking for a split", p)
	}
	if p := QueueContextProblems([]model.TaskDef{three}, []int{65536}); len(p) != 0 {
		t.Errorf("a larger window takes the three-file task: %v", p)
	}
	if p := QueueContextProblems([]model.TaskDef{three}, nil); len(p) != 0 {
		t.Errorf("with no known window nothing is flagged: %v", p)
	}
}

// A cut-off run teaches the engine the window the host served; the owner's own
// value is never replaced, and a learned one only moves down.
func TestH15_CutOffRunLearnsTheWindow(t *testing.T) {
	h := newHarness(t)
	h.start()
	ctx := context.Background()
	cut := func(tokens int64) error {
		return &runner.Error{Class: runner.ErrContext, Tokens: tokens, Msg: "full"}
	}
	h.mustAdd("gpu", 1) // one model, m1
	st := model.Stage{Backend: "gpu", Model: "m1"}
	window := func() (int, string) {
		b, err := h.st.GetBackend(ctx, "gpu")
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range b.Models {
			if m.Model == "m1" {
				return m.WindowTokens, m.WindowSource
			}
		}
		return -1, ""
	}
	h.eng.learnWindow(ctx, st, cut(16384))
	if w, src := window(); w != 16384 || src != "observed" {
		t.Fatalf("window = %d (%s), want 16384 observed", w, src)
	}
	h.eng.learnWindow(ctx, st, cut(32768))
	if w, _ := window(); w != 16384 {
		t.Fatalf("a larger cut-off raised the window to %d", w)
	}
	h.eng.learnWindow(ctx, st, cut(8192))
	if w, _ := window(); w != 8192 {
		t.Fatalf("a smaller cut-off left the window at %d", w)
	}
	if err := h.st.SetModelWindow(ctx, "gpu", "m1", 40000, "set"); err != nil {
		t.Fatal(err)
	}
	h.eng.learnWindow(ctx, st, cut(4096))
	if w, src := window(); w != 40000 || src != "set" {
		t.Fatalf("the owner's window became %d (%s)", w, src)
	}
}

// setWindows gives every model of the backend "gpu" an owner-set window.
func (f *planFix) setWindows(tokens int) {
	f.t.Helper()
	ctx := context.Background()
	b, err := f.st.GetBackend(ctx, "gpu")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range b.Models {
		if err := f.st.SetModelWindow(ctx, "gpu", m.Model, tokens, "set"); err != nil {
			f.t.Fatal(err)
		}
	}
}

// H15: a worker whose context window is smaller than the task needs is passed
// over for one that can hold it; when none can, the task is not left waiting.
func TestH15_DispatchPassesOverAWindowTooSmall(t *testing.T) {
	setup := func(small, big int) *harness {
		h := newDispHarness(t)
		h.tiered("gpu", 5, map[string]int{"small": 1, "big": 1, "rev": 1})
		ctx := context.Background()
		if err := h.st.SetModelWindow(ctx, "gpu", "small", small, "set"); err != nil {
			t.Fatal(err)
		}
		if err := h.st.SetModelWindow(ctx, "gpu", "big", big, "set"); err != nil {
			t.Fatal(err)
		}
		h.candidates("global", "", "worker", "gpu/small", "gpu/big")
		h.candidates("global", "", "reviewer", "gpu/rev")
		h.dispProject("alpha", "any", indep(1))
		h.startRun("alpha")
		return h
	}
	if got := setup(6000, 65536).workerModelDispatched(); got != "big" {
		t.Fatalf("the worker was %q, want big: small's 6000-token window cannot hold the task", got)
	}
	if got := setup(65536, 65536).workerModelDispatched(); got != "small" {
		t.Fatalf("the worker was %q, want small, first in the list and large enough", got)
	}
	if got := setup(3000, 4000).workerModelDispatched(); got != "small" {
		t.Fatalf("the worker was %q: with no window big enough the task runs in list order, not waiting", got)
	}
}

// H15e: a model Extend windows marked as too big for its host's memory budget
// is passed over while another can take the task.
func TestH15e_DispatchPassesOverAModelTooBigForItsHost(t *testing.T) {
	h := newDispHarness(t)
	h.tiered("gpu", 5, map[string]int{"huge": 1, "ok": 1, "rev": 1})
	if err := h.st.SetModelTooBig(context.Background(), "gpu", "huge", true); err != nil {
		t.Fatal(err)
	}
	h.candidates("global", "", "worker", "gpu/huge", "gpu/ok")
	h.candidates("global", "", "reviewer", "gpu/rev")
	h.dispProject("alpha", "any", indep(1))
	h.startRun("alpha")
	if got := h.workerModelDispatched(); got != "ok" {
		t.Fatalf("the worker was %q, want ok: huge does not fit its host", got)
	}
}

// H20: a backend resting under its duty cap is passed over for a stage that
// needs a slot, with the time it comes back; asking only whether the candidate
// could ever serve is unaffected.
func TestH20_SkipReasonNamesARestingBackend(t *testing.T) {
	until := time.Date(2026, 10, 19, 17, 30, 0, 0, time.UTC)
	v := &view{
		snap:    store.Snapshot{Backends: []store.Backend{{Name: "gpu", Slots: 1}}},
		free:    map[string]int{"gpu": 1},
		down:    map[string]bool{},
		resting: map[string]time.Time{"gpu": until},
	}
	c := store.Candidate{Backend: "gpu", Model: "m", Role: "worker"}
	got := skipReason(v, store.Project{}, c, true)
	if !strings.Contains(got, "resting under its duty cap until 17:30") {
		t.Fatalf("reason = %q", got)
	}
	if got := skipReason(v, store.Project{}, c, false); got != "" {
		t.Fatalf("a resting backend could still serve later, got %q", got)
	}
}
