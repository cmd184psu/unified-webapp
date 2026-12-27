package seat_test

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// TestModelMenuIgnoresScrollback: model-menu text in the scrollback above the program region is
// not an open menu, while a menu in the program region is. The seat's modelMenuOpen applies this
// same rule through ProgramSays, so the test checks that rule from outside the package.
func TestModelMenuIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	if len(prof.ModelMenuTexts) == 0 {
		t.Fatal("the Freebuff profile has no model-menu texts")
	}

	scrollback := append(programTestFiller(3), "choose model")
	scrollback = append(scrollback, programTestFiller(20)...)

	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if seat.ProgramSays(prof, old, 0, prof.ModelMenuTexts) {
		t.Fatalf("model-menu text in scrollback was found: %q", old)
	}

	open := programTestScreen(scrollback, []string{
		" choose model ",
		" │ › DeepSeek V4.1 Flash Efficient │",
		" ↑↓ choose model · Enter select · Esc cancel",
		"Enter a coding task",
	})
	if !seat.ProgramSays(prof, open, 0, prof.ModelMenuTexts) {
		t.Fatalf("the open menu was missed: %q", open)
	}

	working := programTestScreen(scrollback, []string{"choose model", "working..."})
	if seat.ProgramSays(prof, working, 0, prof.ModelMenuTexts) {
		t.Fatalf("a menu text on a working screen was found: %q", working)
	}
}
