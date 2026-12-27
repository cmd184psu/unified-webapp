package seat_test

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// The plan names seat_test.go at the repository root for these tests, so they reach the seat
// package through its exported helpers. The same checks on the unexported halted, inUseHalt,
// blockedText and seatBusy are in internal/agentflow/runner/seat.

// seatBusyTestScreen puts a busy sign above the given number of filler lines.
func seatBusyTestScreen(linesBelow int) string {
	return "compacting...\n" + strings.Repeat("filler line\n", linesBelow)
}

func TestHaltTextInScrollbackIsIgnored(t *testing.T) {
	prof := seat.Freebuff()
	scrollback := programTestScreen([]string{"Press ENTER to login"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if got := seat.Halted(prof, scrollback); got != "" {
		t.Fatalf("halted on scrollback words = %q, want \"\"", got)
	}
	working := programTestScreen(programTestFiller(15), []string{"working...", "Press ENTER to login"})
	if got := seat.Halted(prof, working); got != "" {
		t.Fatalf("halted on a working screen = %q, want \"\"", got)
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "Press ENTER to login"})
	if got := seat.Halted(prof, real); got != "Press ENTER to login" {
		t.Fatalf("halted on a real message = %q, want the halt text", got)
	}
}

func TestInUseHaltIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	texts := []string{"in use elsewhere", "take over to move it here"}
	scrollback := programTestScreen([]string{"Your paid session is in use elsewhere. Take over to move it here"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if seat.ProgramSays(prof, scrollback, 0, texts) {
		t.Fatal("in-use words in scrollback were detected as the program's message")
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "Your paid session is in use elsewhere. Take over to move it here"})
	if !seat.ProgramSays(prof, real, 0, texts) {
		t.Fatal("the real in-use prompt was not detected")
	}
}

func TestBlockedTextIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	prof.BlockedTexts = []string{"the model is overloaded"}
	scrollback := programTestScreen([]string{"the model is overloaded"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if seat.ProgramSays(prof, scrollback, 0, prof.BlockedTexts) {
		t.Fatal("blocked words in scrollback were detected as the program's message")
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "the model is overloaded"})
	if !seat.ProgramSays(prof, real, 0, prof.BlockedTexts) {
		t.Fatal("the real blocked message was not detected")
	}
}

func TestSeatBusyStillDetectsBusySignLines13To30(t *testing.T) {
	prof := seat.Freebuff()
	prof.BusyTexts = []string{"compacting..."}
	if got := seat.ProgramRegion(prof, seatBusyTestScreen(12), 0); got != "" {
		t.Fatalf("busy sign 13 lines from the bottom: region %q, want empty", got)
	}
	if got := seat.ProgramRegion(prof, seatBusyTestScreen(29), 0); got != "" {
		t.Fatalf("busy sign 30 lines from the bottom: region %q, want empty", got)
	}
	if got := seat.ProgramRegion(prof, seatBusyTestScreen(30), 0); got == "" {
		t.Fatal("busy sign 31 lines from the bottom was detected")
	}
}
