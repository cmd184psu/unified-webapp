package seat_test

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// The used-up check counts only the idle program region at the bottom: scrollback words are ignored,
// a real used-up box at the bottom is detected, and a working screen gives nothing.
func TestUsedUpIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	texts := []string{"Not enough hours for"}

	scrollback := append([]string{"Not enough hours for Fake Model Fast: an hour on it takes 3 hours."}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := seat.ProgramRegion(prof, ignored, 12); strings.Contains(got, "Not enough hours for") {
		t.Errorf("scrollback words leaked into the region: %q", got)
	}
	if seat.ProgramSays(prof, ignored, 12, texts) {
		t.Errorf("scrollback words read as the account's message")
	}

	real := programTestScreen(programTestFiller(20), []string{
		"│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │",
		"│ Enter: choose another model  Esc: back to draft │",
	})
	if !seat.ProgramSays(prof, real, 12, texts) {
		t.Errorf("real used-up box at the bottom not detected")
	}

	working := programTestScreen(programTestFiller(20), []string{
		"│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │",
		"working...",
	})
	if got := seat.ProgramRegion(prof, working, 12); got != "" {
		t.Errorf("working screen region %q, want empty", got)
	}
	if seat.ProgramSays(prof, working, 12, texts) {
		t.Errorf("working screen read as the account's message")
	}
}
