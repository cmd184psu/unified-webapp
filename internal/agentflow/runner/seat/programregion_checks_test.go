package seat

import (
	"strings"
	"testing"
)

// seatBusyTestScreen puts a busy sign above the given number of filler lines.
func seatBusyTestScreen(linesBelow int) string {
	return "compacting...\n" + strings.Repeat("filler line\n", linesBelow)
}

func TestHaltTextInScrollbackIsIgnored(t *testing.T) {
	prof := Freebuff()
	scrollback := programTestScreen([]string{"Press ENTER to login"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if got := halted(prof, scrollback); got != "" {
		t.Fatalf("halted on scrollback words = %q, want \"\"", got)
	}
	working := programTestScreen(programTestFiller(15), []string{"working...", "Press ENTER to login"})
	if got := halted(prof, working); got != "" {
		t.Fatalf("halted on a working screen = %q, want \"\"", got)
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "Press ENTER to login"})
	if got := halted(prof, real); got != "Press ENTER to login" {
		t.Fatalf("halted on a real message = %q, want the halt text", got)
	}
}

func TestInUseHaltIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	scrollback := programTestScreen([]string{"Your paid session is in use elsewhere. Take over to move it here"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if inUseHalt(prof, scrollback) {
		t.Fatal("inUseHalt on scrollback words = true, want false")
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "Your paid session is in use elsewhere. Take over to move it here"})
	if !inUseHalt(prof, real) {
		t.Fatal("inUseHalt on a real prompt = false, want true")
	}
}

func TestBlockedTextIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	prof.BlockedTexts = []string{"the model is overloaded"}
	scrollback := programTestScreen([]string{"the model is overloaded"}, programTestFiller(15))
	scrollback += "Enter a coding task\n"
	if got := blockedText(prof, scrollback); got != "" {
		t.Fatalf("blockedText on scrollback words = %q, want \"\"", got)
	}
	real := programTestScreen(programTestFiller(15), []string{"Enter a coding task", "the model", "is overloaded"})
	if got := blockedText(prof, real); got != "the model is overloaded" {
		t.Fatalf("blockedText on a real message = %q, want the blocked text", got)
	}
}

func TestSeatBusyStillDetectsBusySignLines13To30(t *testing.T) {
	prof := Freebuff()
	prof.BusyTexts = []string{"compacting..."}
	if !seatBusy(prof, seatBusyTestScreen(12)) {
		t.Fatal("seatBusy missed a busy sign 13 lines from the bottom")
	}
	if !seatBusy(prof, seatBusyTestScreen(29)) {
		t.Fatal("seatBusy missed a busy sign 30 lines from the bottom")
	}
	if seatBusy(prof, seatBusyTestScreen(30)) {
		t.Fatal("seatBusy found a busy sign 31 lines from the bottom")
	}
}
