package seat_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// idleMux is a test multiplexer that shows one fixed idle screen and records every input.
type idleMux struct {
	screen string
	inputs []string
}

var _ mux.Multiplexer = (*idleMux)(nil)

func (m *idleMux) Create(context.Context, mux.Spec) error { return nil }

func (m *idleMux) SendText(_ context.Context, _, text string) error {
	m.inputs = append(m.inputs, text)
	return nil
}

func (m *idleMux) SendKeys(_ context.Context, _ string, keys ...string) error {
	for _, k := range keys {
		m.inputs = append(m.inputs, "<"+k+">")
	}
	return nil
}

func (m *idleMux) Capture(context.Context, string, int) (string, error) { return m.screen, nil }
func (m *idleMux) List(context.Context, string) ([]string, error)       { return []string{"s"}, nil }
func (m *idleMux) Has(context.Context, string) (bool, error)            { return true, nil }
func (m *idleMux) Dead(context.Context, string) (bool, error)           { return false, nil }
func (m *idleMux) Tag(context.Context, string, string) (string, error)  { return "", nil }
func (m *idleMux) Kill(context.Context, string) error                   { return nil }
func (m *idleMux) AttachCommand(string) string                          { return "idle mux" }

// modelTestProfile returns the Freebuff profile and its approved deepseek entry.
func modelTestProfile(t *testing.T) (seat.Profile, string) {
	t.Helper()
	prof := seat.Freebuff()
	if len(prof.ModelMenuTexts) == 0 {
		t.Fatal("the Freebuff profile has no model-menu texts")
	}
	target := ""
	for _, m := range prof.Models {
		if m.Family == "deepseek" {
			target = m.Entry
		}
	}
	if target == "" {
		t.Fatal("the Freebuff profile has no approved deepseek entry")
	}
	return prof, target
}

// modelTestScrollback is chat history that shows a /model menu far above the bottom.
func modelTestScrollback(target string) []string {
	scrollback := append(programTestFiller(3), "choose model")
	scrollback = append(scrollback, " │ › "+target+" │")
	return append(scrollback, programTestFiller(20)...)
}

// modelTestMenuScreens checks the shared region: menu text in scrollback is ignored, while a
// menu in the program region counts.
func modelTestMenuScreens(t *testing.T, prof seat.Profile, target string, scrollback []string) {
	t.Helper()
	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if seat.ProgramSays(prof, old, 0, prof.ModelMenuTexts) {
		t.Fatalf("model-menu text in scrollback was found: %q", old)
	}
	open := programTestScreen(scrollback, []string{
		" choose model ",
		" │ › " + target + " │",
		" ↑↓ choose model · Enter select · Esc cancel",
		"Enter a coding task",
	})
	if !seat.ProgramSays(prof, open, 0, prof.ModelMenuTexts) {
		t.Fatalf("the open menu was missed: %q", open)
	}
}

// modelTestEnsureModelIdle checks that EnsureModel on an idle seat already on its approved
// model sends nothing, even when the scrollback holds model-menu text.
func modelTestEnsureModelIdle(t *testing.T, prof seat.Profile, target string, scrollback []string) {
	t.Helper()
	idle := programTestScreen(scrollback, []string{
		target + " · /model to change · Chat: New chat",
		"Enter a coding task",
	})
	prof.ModelWait = seat.Duration(50 * time.Millisecond)
	m := &idleMux{screen: idle}
	res, err := seat.EnsureModel(context.Background(), m, "s", prof, "deepseek")
	if err != nil {
		t.Fatalf("EnsureModel on an idle seat: %v (inputs %v)", err, m.inputs)
	}
	if len(m.inputs) != 0 {
		t.Fatalf("EnsureModel sent %v on an idle seat, want none", m.inputs)
	}
	if res.Attempts != 0 {
		t.Fatalf("Attempts = %d, want 0", res.Attempts)
	}
	if !strings.Contains(res.Banner, target) {
		t.Fatalf("banner %q does not name %q", res.Banner, target)
	}
}

// TestModelMenuIgnoresScrollback: a /model menu scrolled up into the chat history is not an
// open menu, while one at the bottom is. The model-menu check uses the shared program region,
// so EnsureModel on an idle seat that already runs its approved model sends nothing.
func TestModelMenuIgnoresScrollback(t *testing.T) {
	prof, target := modelTestProfile(t)
	scrollback := modelTestScrollback(target)
	modelTestMenuScreens(t, prof, target, scrollback)
	modelTestEnsureModelIdle(t, prof, target, scrollback)
}
