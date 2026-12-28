package seat

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScreenStateFixtures(t *testing.T) {
	expected := map[string]ScreenState{
		"idle.txt":    ScreenStateIdle,
		"working.txt": ScreenStateWorking,
		// Real captures of a Freebuff seat: idle with old chat still on screen, and mid-task.
		"idle_with_history.txt": ScreenStateIdle,
		"working_live.txt":      ScreenStateWorking,
		// "• Thinking" ends one line and the next line of Freebuff's own thinking text starts with "...":
		// with the whitespace removed they join into "thinking..." across the two lines.
		"idle_thinking_label_then_ellipsis.txt": ScreenStateIdle,
		"refused.txt":                           ScreenStateRefused,
		"needs_login.txt":                       ScreenStateNeedsLogin,
		"ad_or_banner.txt":                      ScreenStateAdOrBanner,
		"error.txt":                             ScreenStateError,
		"unknown.txt":                           ScreenStateUnknown,
	}

	prof := Freebuff()
	dir := filepath.Join("testdata", "screens")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		want, ok := expected[name]
		if !ok {
			t.Fatalf("unexpected fixture %s", name)
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		got := ReadScreenState(prof, string(b))
		if got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
		if name == "refused.txt" {
			if n := RefusedStrike(string(b)); n != 3 {
				t.Errorf("refused strike: got %d, want 3", n)
			}
		}
	}

	if len(entries) != len(expected) {
		t.Errorf("fixture count: got %d, want %d", len(entries), len(expected))
	}
}

// ProgramState reads ScreenTexts from the program region only: refused words in agent output on a
// working screen or in scrollback do not make the seat refused; the real refusal box at an idle
// screen does.
func TestProgramStateOnlyReadsProgramRegion(t *testing.T) {
	prof := Freebuff()

	// The words are only in agent output above the working sign: not refused, and the program
	// region is empty, so the state is Unknown.
	working := programTestScreen(append([]string{"the agent cannot do that", "the request was refused"}, programTestFiller(20)...),
		[]string{"working...", "Enter a coding task"})
	if got := ProgramState(prof, working); got != ScreenStateUnknown {
		t.Errorf("working screen with refused words in output: got %s, want %s", got, ScreenStateUnknown)
	}

	// The words are only in scrollback above the idle prompt: not refused, the seat is idle.
	scrollback := append([]string{"the agent cannot do that", "the request was refused"}, programTestFiller(20)...)
	idleWithWords := programTestScreen(scrollback, []string{"Enter a coding task"})
	if got := ProgramState(prof, idleWithWords); got != ScreenStateIdle {
		t.Errorf("idle screen with refused words in scrollback: got %s, want %s", got, ScreenStateIdle)
	}

	// The real refusal box at an idle screen: refused.
	realRefused := programTestScreen(programTestFiller(20), []string{
		"Freebuff did not send this message.",
		"Strike count: 1",
		"Enter a coding task",
	})
	if got := ProgramState(prof, realRefused); got != ScreenStateRefused {
		t.Errorf("real refusal box at an idle screen: got %s, want %s", got, ScreenStateRefused)
	}

	// No program region at all: Unknown.
	if got := ProgramState(prof, ""); got != ScreenStateUnknown {
		t.Errorf("empty screen: got %s, want %s", got, ScreenStateUnknown)
	}
}
