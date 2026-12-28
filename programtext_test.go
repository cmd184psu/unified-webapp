package seat_test

import (
	"fmt"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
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
	prof := seat.Freebuff()

	working := programTestScreen(programTestFiller(40), []string{"Enter a coding task", "working..."})
	if got := seat.ProgramRegion(prof, working, 0); got != "" {
		t.Fatalf("working screen: region %q, want empty", got)
	}
	if seat.ProgramSays(prof, working, 0, []string{"working..."}) {
		t.Fatal("working screen: ProgramSays found its own status line")
	}

	inTail := programTestScreen(programTestFiller(30), []string{"thinking...", "Enter a coding task"})
	if got := seat.ProgramRegion(prof, inTail, 0); got != "" {
		t.Fatalf("working marker in the tail: region %q, want empty", got)
	}

	busyProf := seat.Freebuff()
	busyProf.BusyTexts = []string{"sending message"}
	busy := programTestScreen(programTestFiller(40), []string{"sending message", "Enter a coding task"})
	if got := seat.ProgramRegion(busyProf, busy, 0); got != "" {
		t.Fatalf("busy screen: region %q, want empty", got)
	}
}

func TestProgramRegionIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()

	scrollback := append([]string{"Your free session ended, so the agent stopped here."}, programTestFiller(20)...)
	old := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := seat.ProgramRegion(prof, old, 0); strings.Contains(got, "free session ended") {
		t.Fatalf("scrollback words leaked into the region: %q", got)
	}
	if seat.ProgramSays(prof, old, 0, []string{"free session ended"}) {
		t.Fatal("scrollback words were detected as the program's message")
	}

	real := programTestScreen(programTestFiller(20), []string{
		"Your free session ended, so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task",
	})
	if !seat.ProgramSays(prof, real, 0, []string{"free session ended"}) {
		t.Fatal("the program's own message at the bottom was not detected")
	}
}

// programTestHaltDetected checks that an old working line far above the bottom does not hide the
// program's real halt at the bottom.
func programTestHaltDetected(t *testing.T, prof seat.Profile) {
	t.Helper()
	scrollback := append(programTestFiller(10), "thinking...")
	scrollback = append(scrollback, programTestFiller(30)...)
	halted := programTestScreen(scrollback, []string{
		"Press ENTER to login",
		"Enter a coding task",
	})
	if got := seat.ProgramRegion(prof, halted, 0); !strings.Contains(got, "Press ENTER to login") {
		t.Fatalf("old working line hid the halt: region %q", got)
	}
	if !seat.ProgramSays(prof, halted, 0, []string{"Press ENTER to login"}) {
		t.Fatal("old working line hid the halt from ProgramSays")
	}
}

// programTestTailBoundary checks that a message above the tail is not in the region and a message
// in the tail is.
func programTestTailBoundary(t *testing.T, prof seat.Profile) {
	t.Helper()
	texts := []string{"This session was released"}
	above := programTestScreen(append([]string{"This session was released"}, programTestFiller(20)...), []string{"Enter a coding task"})
	if seat.ProgramSays(prof, above, 0, texts) {
		t.Fatal("message above the tail was detected")
	}
	below := programTestScreen(programTestFiller(20), []string{"This session was released", "Enter a coding task"})
	if !seat.ProgramSays(prof, below, 0, texts) {
		t.Fatal("message in the tail was not detected")
	}
	if got := seat.ProgramRegion(prof, below, 1); got != "Enter a coding task" {
		t.Fatalf("one-line region %q, want the last line", got)
	}
}

// programTestDefaultSize checks that lines <= 0 takes the last twelve lines and no more.
func programTestDefaultSize(t *testing.T, prof seat.Profile) {
	t.Helper()
	texts := []string{"This session was released"}
	inside := append([]string{"This session was released"}, programTestFiller(11)...)
	insideScreen := programTestScreen(programTestFiller(20), inside)
	if !seat.ProgramSays(prof, insideScreen, 0, texts) {
		t.Fatal("message in the last twelve lines was not detected")
	}
	outside := append([]string{"This session was released"}, programTestFiller(12)...)
	outsideScreen := programTestScreen(programTestFiller(20), outside)
	if seat.ProgramSays(prof, outsideScreen, 0, texts) {
		t.Fatal("message above the last twelve lines was detected")
	}
}

func TestProgramRegionIsTheOneRule(t *testing.T) {
	prof := seat.Freebuff()
	programTestHaltDetected(t, prof)
	programTestTailBoundary(t, prof)
	programTestDefaultSize(t, prof)
}
