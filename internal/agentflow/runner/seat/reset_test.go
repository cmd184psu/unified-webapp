package seat

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

func TestIdleStateClassifiesScreens(t *testing.T) {
	prof := Freebuff()
	idleScreen, _ := osReadFile(t, "testdata/screens/idle.txt")
	workingScreen, _ := osReadFile(t, "testdata/screens/working.txt")
	if !IdleState(prof, idleScreen) {
		t.Fatal("idle screen should be idle")
	}
	if IdleState(prof, workingScreen) {
		t.Fatal("working screen should not be idle")
	}
}

func TestContextUseParsesAndReports(t *testing.T) {
	prof := Profile{ContextUsePattern: `context:\s*(\d+)%`}
	if got, ok := ContextUse(prof, "status\ncontext: 85%\n"); !ok || got != 85 {
		t.Fatalf("got %d %v, want 85 true", got, ok)
	}
	if _, ok := ContextUse(prof, "no context here"); ok {
		t.Fatal("expected no match")
	}
	if _, ok := ContextUse(Profile{}, "context: 85%"); ok {
		t.Fatal("empty pattern should not match")
	}
}

func TestResetToIdleSendsResetWhenIdle(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	ctx := context.Background()
	if err := fm.Create(ctx, mux.Spec{Name: "s", Argv: []string{"/bin/sh", "-c", "printf 'Enter a coding task\\n'; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle screen", func() bool {
		s, _ := fm.Capture(ctx, "s", 0)
		return IdleState(Freebuff(), s)
	})
	prof := Freebuff() // ResetCommand "/new", ContextUseLimit 0
	if err := ResetToIdle(ctx, fm, "s", prof); err != nil {
		t.Fatal(err)
	}
	typed := fm.TypedInto("s")
	if len(typed) < 2 || typed[0] != "/new" || typed[1] != "<Enter>" {
		t.Fatalf("typed %v, want /new then Enter", typed)
	}
}

func TestResetToIdleSendsNothingWhenWorking(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	ctx := context.Background()
	if err := fm.Create(ctx, mux.Spec{Name: "s", Argv: []string{"/bin/sh", "-c", "printf 'working...   12s   Esc\\n'; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "working screen", func() bool {
		s, _ := fm.Capture(ctx, "s", 0)
		return s != ""
	})
	prof := Freebuff()
	if err := ResetToIdle(ctx, fm, "s", prof); err != nil {
		t.Fatal(err)
	}
	if typed := fm.TypedInto("s"); len(typed) != 0 {
		t.Fatalf("typed %v into a working seat", typed)
	}
}

func TestResetToIdleRespectsContextUseLimit(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	ctx := context.Background()
	if err := fm.Create(ctx, mux.Spec{Name: "s", Argv: []string{"/bin/sh", "-c", "printf 'Enter a coding task\\ncontext: 90%%\\n'; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle screen", func() bool {
		s, _ := fm.Capture(ctx, "s", 0)
		return IdleState(Freebuff(), s)
	})
	prof := Freebuff()
	prof.ContextUsePattern = `context:\s*(\d+)%`
	prof.ContextUseLimit = 50
	if err := ResetToIdle(ctx, fm, "s", prof); err != nil {
		t.Fatal(err)
	}
	if typed := fm.TypedInto("s"); len(typed) == 0 {
		t.Fatal("expected a reset when context use is over the limit")
	}

	// under the limit: no reset
	fm2 := &mux.Fake{}
	t.Cleanup(fm2.KillAll)
	if err := fm2.Create(ctx, mux.Spec{Name: "s2", Argv: []string{"/bin/sh", "-c", "printf 'Enter a coding task\\ncontext: 10%%\\n'; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle screen", func() bool {
		s, _ := fm2.Capture(ctx, "s2", 0)
		return IdleState(Freebuff(), s)
	})
	prof2 := prof
	if err := ResetToIdle(ctx, fm2, "s2", prof2); err != nil {
		t.Fatal(err)
	}
	if typed := fm2.TypedInto("s2"); len(typed) != 0 {
		t.Fatalf("typed %v under the limit", typed)
	}
}

func osReadFile(t *testing.T, p string) (string, error) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), nil
}

// A seat takes a moment to act on the reset. Until it has, its screen still looks idle, and a
// task typed straight after would reach the program in the same breath as the reset: Freebuff
// reads "/new", Enter and the task as one pasted chunk and drops the Enter, so the task was
// submitted as the unknown command "/newA new task...". ResetToIdle returns only once the seat
// has acted on the reset and shows idle again.
func TestResetToIdleWaitsForTheSeatToActOnTheReset(t *testing.T) {
	old := resetSettle
	resetSettle = 700 * time.Millisecond
	t.Cleanup(func() { resetSettle = old })
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	ctx := context.Background()
	// The seat shows idle, reads the reset line, and only 400ms later shows the fresh screen.
	script := `printf 'Enter a coding task\n'; read l; sleep 0.4; printf '\fEnter a coding task (fresh chat)\n'; sleep 30`
	if err := fm.Create(ctx, mux.Spec{Name: "s", Argv: []string{"/bin/sh", "-c", script}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := ResetToIdle(ctx, fm, "s", Freebuff()); err != nil {
		t.Fatal(err)
	}
	screen, _ := fm.Capture(ctx, "s", 0)
	if !strings.Contains(screen, "fresh chat") {
		t.Fatalf("ResetToIdle returned before the seat acted on the reset: %q", screen)
	}
}

// retryShown reads only the program region at the bottom of the screen: the retry words
// quoted in scrollback are not the program asking to retry, while the real prompt is.
func TestRetryIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	scrollback := append([]string{"This session was released. Enter: retry"}, programTestFiller(20)...)
	cases := []struct {
		name   string
		screen string
		want   bool
	}{
		{"scrollback", programTestScreen(scrollback, []string{"Enter a coding task"}), false},
		{"real message", programTestScreen(programTestFiller(20), []string{"This session was released. Enter: retry", "Enter a coding task"}), true},
	}
	for _, tc := range cases {
		if got := retryShown(prof, tc.screen); got != tc.want {
			t.Fatalf("%s: retryShown = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// recoverCount reads only the program region at the bottom of the screen: the recover words
// quoted in scrollback are not the program's error, while the real message is.
func TestRecoverIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	recoverLine := "Your session ended before this request started. Send your message again to start a new one."
	scrollback := append([]string{recoverLine}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := recoverCount(prof, ignored); got != 0 {
		t.Fatalf("recoverCount = %d for scrollback words, want 0", got)
	}
	real := programTestScreen(programTestFiller(20), []string{recoverLine, "Enter a coding task"})
	if got := recoverCount(prof, real); got != 1 {
		t.Fatalf("recoverCount = %d for the real message, want 1", got)
	}
}

// endedCount keeps the 8-line tail and the working-screen plus atPrompt guards: a real ended
// session is detected and the words quoted in scrollback are ignored.
func TestEndedCountStillWorksAsBefore(t *testing.T) {
	prof := Freebuff()
	scrollback := append([]string{"Your free session ended, so the agent stopped here."}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := endedCount(prof, ignored); got != 0 {
		t.Fatalf("endedCount = %d for scrollback words, want 0", got)
	}
	real := programTestScreen(programTestFiller(20), []string{
		"Your free session ended, so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task",
	})
	if got := endedCount(prof, real); got != 1 {
		t.Fatalf("endedCount = %d for the real message, want 1", got)
	}
}

// atPrompt keeps its current logic: a real idle prompt at the bottom is detected and idle
// words quoted in scrollback are ignored.
func TestAtPromptStillWorksAsBefore(t *testing.T) {
	prof := Freebuff()
	scrollback := append([]string{"Enter a coding task"}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"the agent stopped here"})
	if atPrompt(prof, ignored) {
		t.Fatal("idle prompt words in scrollback were detected as the prompt")
	}
	real := programTestScreen(programTestFiller(20), []string{"Enter a coding task"})
	if !atPrompt(prof, real) {
		t.Fatal("a real idle prompt at the bottom was not detected")
	}
}

// Freebuff keeps the chat on screen: "• Thinking" blocks and the words of its own replies
// ("the working tree") stay visible after a task ends. An idle seat with that history on screen
// was classified as working, so a new stage was refused as "seat busy" and cancelled, and since a
// cancelled stage never gets the /new reset, every later stage was too. The live signs of work
// are the "working..." / "thinking..." line above the input box and its "Add to the current
// task" prompt.
func TestIdleSeatWithChatHistoryOnScreenIsIdle(t *testing.T) {
	prof := Freebuff()
	hist, _ := osReadFile(t, "testdata/screens/idle_with_history.txt")
	if got := ReadScreenState(prof, hist); got != ScreenStateIdle {
		t.Fatalf("an idle seat whose screen still shows old chat was classified %q, want idle", got)
	}
	live, _ := osReadFile(t, "testdata/screens/working_live.txt")
	if got := ReadScreenState(prof, live); got != ScreenStateWorking {
		t.Fatalf("a seat that is working was classified %q, want working", got)
	}
}
