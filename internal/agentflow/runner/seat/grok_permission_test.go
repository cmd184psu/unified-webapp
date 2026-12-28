package seat

import (
	"context"
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// askingGrok is a Grok seat that asks for a permission until it gets an answer. It keeps all that is typed.
type askingGrok struct {
	mux.Multiplexer
	asking, ready string
	typed         []string
}

func (g *askingGrok) Capture(context.Context, string, int) (string, error) {
	if slices.Contains(g.typed, "3") {
		return g.ready, nil
	}
	return g.asking, nil
}

func (g *askingGrok) SendText(_ context.Context, _, text string) error {
	g.typed = append(g.typed, text)
	return nil
}

func (g *askingGrok) SendKeys(_ context.Context, _ string, keys ...string) error {
	g.typed = append(g.typed, keys...)
	return nil
}

// AF never lets a command run that Grok's own check held back, and no Enter may reach the question: "Yes" is marked.
func TestAPermissionQuestionOfGrokGetsANo(t *testing.T) {
	g := &askingGrok{asking: grokScreen(t, "asks_permission.txt"), ready: grokScreen(t, "idle_with_history.txt")}
	prof := Grok()
	if !asksPermission(prof, g.asking) || asksPermission(prof, g.ready) || asksPermission(Freebuff(), g.asking) {
		t.Fatal("the question is not told from another screen")
	}
	if ReadScreenState(prof, g.asking) != ScreenStateWorking {
		t.Error("a seat that asks would be given another job")
	}
	if err := refusePermission(t.Context(), g, "s", prof); err != nil {
		t.Fatal(err)
	}
	if want := []string{"3", goOnWithoutCommand, "Enter"}; !slices.Equal(g.typed, want) {
		t.Errorf("typed %q, want %q", g.typed, want)
	}
	if stopKey(prof) != "C-c" || stopKey(Freebuff()) != "Escape" {
		t.Error("the wrong key stops a seat")
	}
}
