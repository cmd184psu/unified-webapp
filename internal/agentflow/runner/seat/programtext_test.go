package seat

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// programTestScreen joins scrollback lines above the given bottom lines, the way a live screen
// keeps old chat and puts the program's own prompt last.
func programTestScreen(scrollback []string, bottom []string) string {
	var b strings.Builder
	for _, l := range scrollback {
		b.WriteString(l)
		b.WriteString("\n")
	}
	for _, l := range bottom {
		b.WriteString(l)
		b.WriteString("\n")
	}
	return b.String()
}

// programTestFiller is n plain scrollback lines.
func programTestFiller(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("earlier chat line %d", i+1))
	}
	return out
}

func TestProgramRegionIgnoresWorkingScreen(t *testing.T) {
	prof := Freebuff()

	working := programTestScreen(programTestFiller(40), []string{"Enter a coding task", "working..."})
	if got := ProgramRegion(prof, working, 0); got != "" {
		t.Fatalf("working screen: region %q, want empty", got)
	}
	if ProgramSays(prof, working, 0, []string{"working..."}) {
		t.Fatal("working screen: ProgramSays found its own status line")
	}

	// A working marker inside the last programMessageLines lines makes the whole region empty.
	inTail := programTestScreen(programTestFiller(30), []string{"thinking...", "Enter a coding task"})
	if got := ProgramRegion(prof, inTail, 0); got != "" {
		t.Fatalf("working marker in the tail: region %q, want empty", got)
	}

	busyProf := Freebuff()
	busyProf.BusyTexts = []string{"sending message"}
	busy := programTestScreen(programTestFiller(40), []string{"sending message", "Enter a coding task"})
	if got := ProgramRegion(busyProf, busy, 0); got != "" {
		t.Fatalf("busy screen: region %q, want empty", got)
	}
}

func TestProgramRegionIgnoresScrollback(t *testing.T) {
	prof := Freebuff()

	// The session-ended words sit only in the scrollback, well above the last lines; the bottom
	// shows the idle prompt.
	scrollback := append([]string{"Your free session ended, so the agent stopped here."}, programTestFiller(20)...)
	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := ProgramRegion(prof, old, 0); strings.Contains(got, "free session ended") {
		t.Fatalf("scrollback words leaked into the region: %q", got)
	}
	if ProgramSays(prof, old, 0, []string{"free session ended"}) {
		t.Fatal("scrollback words were detected as the program's message")
	}

	// The same words at the bottom are the program's own message and must be detected.
	real := programTestScreen(programTestFiller(20), []string{
		"Your free session ended, so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task",
	})
	if !ProgramSays(prof, real, 0, []string{"free session ended"}) {
		t.Fatal("the program's own message at the bottom was not detected")
	}
}

// programTestHaltDetected checks that an old working line far above the bottom, with the program's
// real halt at the bottom, still detects the halt: working is judged on the tail only, as atPrompt
// does.
func programTestHaltDetected(t *testing.T, prof Profile) {
	t.Helper()
	scrollback := append(programTestFiller(10), "thinking...")
	scrollback = append(scrollback, programTestFiller(30)...)
	halted := programTestScreen(scrollback, []string{
		"Press ENTER to login",
		"Enter a coding task",
	})
	if got := ProgramRegion(prof, halted, 0); !strings.Contains(got, "Press ENTER to login") {
		t.Fatalf("old working line hid the halt: region %q", got)
	}
	if !ProgramSays(prof, halted, 0, []string{"Press ENTER to login"}) {
		t.Fatal("old working line hid the halt from ProgramSays")
	}
}

// programTestTailBoundary checks that a non-working screen gives the tail, and only the tail: the
// same message above it is not the program's message, and the same message at the bottom is.
func programTestTailBoundary(t *testing.T, prof Profile) {
	t.Helper()
	texts := []string{"This session was released"}
	above := programTestScreen(append([]string{"This session was released"}, programTestFiller(20)...), []string{"Enter a coding task"})
	if ProgramSays(prof, above, 0, texts) {
		t.Fatal("message above the tail was detected")
	}
	below := programTestScreen(programTestFiller(20), []string{"This session was released", "Enter a coding task"})
	if !ProgramSays(prof, below, 0, texts) {
		t.Fatal("message in the tail was not detected")
	}
	if got := ProgramRegion(prof, below, 1); got != "Enter a coding task" {
		t.Fatalf("one-line region %q, want the last line", got)
	}
}

// programTestDefaultSize checks that the default size applies when lines <= 0.
func programTestDefaultSize(t *testing.T, prof Profile) {
	t.Helper()
	below := programTestScreen(programTestFiller(20), []string{"This session was released", "Enter a coding task"})
	if got, want := ProgramRegion(prof, below, 0), lastLines(below, programMessageLines); got != want {
		t.Fatalf("default region %q, want the last %d lines %q", got, programMessageLines, want)
	}
}

func TestProgramMatchesDeadTextNeedsProgramRegion(t *testing.T) {
	prof := Freebuff()
	dead := regexp.MustCompile(`(?i)session.*(ended|expired|dead)|free session|disconnected`)

	// Agent output with the words on a working screen is not the program's message.
	working := programTestScreen(programTestFiller(5), []string{
		"agent output: free session ended",
		"working...",
		"Enter a coding task",
	})
	if ProgramMatches(prof, working, dead) {
		t.Fatal("working screen: dead text in agent output was detected")
	}

	// The words in scrollback, above the idle prompt, are not the program's message.
	scrollback := append([]string{"Your free session ended, so the agent stopped here."}, programTestFiller(20)...)
	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if ProgramMatches(prof, old, dead) {
		t.Fatal("scrollback: dead text was detected")
	}

	// The real message at the idle prompt is detected.
	real := programTestScreen(programTestFiller(20), []string{
		"Your free session ended, so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task",
	})
	if !ProgramMatches(prof, real, dead) {
		t.Fatal("idle prompt: the program's own dead message was not detected")
	}

	if ProgramMatches(prof, real, nil) {
		t.Fatal("nil regex matched")
	}
}

func TestProgramRegionIsTheOneRule(t *testing.T) {
	prof := Freebuff()
	programTestHaltDetected(t, prof)
	programTestTailBoundary(t, prof)
	programTestDefaultSize(t, prof)
}
