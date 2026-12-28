package seat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func grokScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "grok-screens", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The screens are captures of Grok Build 1.0.116.
func TestGrokScreensAreRead(t *testing.T) {
	prof := Grok()
	for name, working := range map[string]bool{
		"idle.txt": false, "idle_with_history.txt": false, "working_waiting.txt": true, "working_thinking.txt": true,
	} {
		screen := grokScreen(t, name)
		want := ScreenStateIdle
		if working {
			want = ScreenStateWorking
		}
		if got := ReadScreenState(prof, screen); got != want {
			t.Errorf("%s reads as %q, want %q", name, got, want)
		}
		if resetReady(prof, screen) == working {
			t.Errorf("%s: ready for a new job = %v", name, !working)
		}
		if _, refused := detectRefusal(prof, screen); refused || asksForAChoice(prof, screen) {
			t.Errorf("%s reads as a refusal or a choice", name)
		}
	}
}

func usedUpGrokScreen(t *testing.T) string {
	t.Helper()
	said := "You've reached your free Grok Build usage limit for now. Get SuperGrok"
	screen := strings.Replace(grokScreen(t, "idle_with_history.txt"), "Worked for 6.3s", said, 1)
	if !strings.Contains(screen, said) {
		t.Fatal("the message is not on the screen")
	}
	return screen
}

// A used-up Grok account rests in all of its home for an hour, once, and the seat gets no key.
func TestAUsedUpGrokHomeRestsForAnHour(t *testing.T) {
	now := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)
	var rests []time.Time
	a := &Adapter{Clock: func() time.Time { return now }, RestHome: func(_ context.Context, home, reason string, until time.Time) error {
		if home != "home-2" || reason != "out of usage" {
			t.Errorf("rested %q because %q", home, reason)
		}
		rests = append(rests, until)
		return nil
	}}
	prof := Grok()
	prof.Home = "home-2"
	rested := false
	a.restUsedUpGrokHome(t.Context(), prof, runner.Request{}, grokScreen(t, "idle_with_history.txt"), &rested)
	if len(rests) != 0 {
		t.Fatal("a home with usage left was rested")
	}
	screen := usedUpGrokScreen(t)
	a.restUsedUpGrokHome(t.Context(), prof, runner.Request{}, screen, &rested)
	a.restUsedUpGrokHome(t.Context(), prof, runner.Request{}, screen, &rested)
	if len(rests) != 1 || !rests[0].Equal(now.Add(time.Hour)) {
		t.Fatalf("rests = %v, want one until %s", rests, now.Add(time.Hour))
	}
	ref, ok := detectRefusal(prof, screen)
	if !ok {
		t.Fatal("the job of a used-up seat does not go to another one")
	}
	if at := a.clearRefusal(t.Context(), nil, "grok-home-2-a", prof, screen, ref); !at.Equal(rests[0]) {
		t.Errorf("the seat rests until %s, its home until %s", at, rests[0])
	}
}

// Grok offers one model, so a job asks for none, whatever the engine names.
func TestAGrokSeatIsNotPutOnAModel(t *testing.T) {
	req := runner.Request{SeatModel: "Grok", Family: "grok"}
	if got := jobFamily(Grok(), req); got != "" {
		t.Errorf("a Grok job asks for %q", got)
	}
	if got := jobFamily(Freebuff(), runner.Request{Family: "beam"}); got != "beam" {
		t.Errorf("a Beam job asks for %q", got)
	}
}
