package seat_test

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

// The retry words quoted in scrollback are not the program asking to retry; the real prompt at the
// bottom is. retryShown reads only ProgramRegion, so ProgramSays gives the same answer.
func TestRetryIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	texts := []string{"This session was released"}
	scrollback := append([]string{texts[0]}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if seat.ProgramSays(prof, ignored, 0, texts) {
		t.Fatal("retry words in scrollback were detected as a retry prompt")
	}
	real := programTestScreen(programTestFiller(20), []string{texts[0] + ". Enter: retry", "Enter a coding task"})
	if !seat.ProgramSays(prof, real, 0, texts) {
		t.Fatal("a real retry prompt at the bottom was not detected")
	}
}

// The recover words quoted in scrollback are not the program's error; the real message at the
// bottom is. recoverCount reads only ProgramRegion, so ProgramSays gives the same answer.
func TestRecoverIgnoresScrollback(t *testing.T) {
	prof := seat.Freebuff()
	recoverLine := "Your session ended before this request started. Send your message again to start a new one."
	texts := []string{"session ended before this request"}
	scrollback := append([]string{recoverLine}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if seat.ProgramSays(prof, ignored, 0, texts) {
		t.Fatal("recover words in scrollback were detected as the program's message")
	}
	real := programTestScreen(programTestFiller(20), []string{recoverLine, "Enter a coding task"})
	if !seat.ProgramSays(prof, real, 0, texts) {
		t.Fatal("a real recover message at the bottom was not detected")
	}
}

// endedCount keeps the 8-line tail with the working-screen and atPrompt guards: a real ended
// session at the bottom is detected and words quoted in scrollback are ignored.
func TestEndedCountStillWorksAsBefore(t *testing.T) {
	prof := seat.Freebuff()
	texts := []string{"Your free session ended"}
	scrollback := append([]string{texts[0] + ", so the agent stopped here."}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if seat.ProgramSays(prof, ignored, 8, texts) {
		t.Fatal("ended words in scrollback were detected as the program's message")
	}
	real := programTestScreen(programTestFiller(20), []string{
		texts[0] + ", so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task",
	})
	if !seat.ProgramSays(prof, real, 8, texts) {
		t.Fatal("a real ended session at the bottom was not detected")
	}
}

// atPrompt judges the idle prompt on the last 12 lines: the prompt at the bottom is detected and
// idle words quoted in scrollback are ignored.
func TestAtPromptStillWorksAsBefore(t *testing.T) {
	prof := seat.Freebuff()
	texts := []string{"Enter a coding task"}
	scrollback := append([]string{texts[0]}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"the agent stopped here"})
	if seat.ProgramSays(prof, ignored, 12, texts) {
		t.Fatal("idle prompt words in scrollback were detected as the prompt")
	}
	real := programTestScreen(programTestFiller(20), []string{texts[0]})
	if !seat.ProgramSays(prof, real, 12, texts) {
		t.Fatal("a real idle prompt at the bottom was not detected")
	}
}
