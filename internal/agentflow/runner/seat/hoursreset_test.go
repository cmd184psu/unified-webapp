package seat

import (
	"context"
	"strings"
	"testing"
	"time"
)

// hoursMenu is Freebuff's menu, whose line about the hours stands so far down that it shows only from its third model on.
type hoursMenu struct{ *fakeMenu }

func (h hoursMenu) Capture(ctx context.Context, name string, history int) (string, error) {
	screen, err := h.fakeMenu.Capture(ctx, name, history)
	if h.MenuOpen() && h.shown.cursor >= 2 {
		screen += " FREE · 0:44/30:00 hours daily · resets in 12h 4m\n"
	}
	return screen, err
}

func TestTheMenuSaysWhenTheHoursAreBack(t *testing.T) {
	_, fm := menuSeat(t)
	prof := Freebuff()
	now := time.Now()
	model := fm.Banner()
	at, ok := hoursReset(context.Background(), hoursMenu{fm}, ownerSession, prof, now)
	if !ok || !at.Equal(now.Add(12*time.Hour+4*time.Minute)) {
		t.Errorf("the hours are back at %v, %v, want in 12h 4m", at, ok)
	}
	if fm.MenuOpen() || fm.Banner() != model || strings.Count(strings.Join(fm.Inputs(), ""), "<Enter>") != 1 {
		t.Errorf("the seat was not left as it was: menu open %v, model %q, inputs %q", fm.MenuOpen(), fm.Banner(), fm.Inputs())
	}
}

func TestResetTimeIsReadInEveryForm(t *testing.T) {
	now := time.Now()
	for text, want := range map[string]time.Duration{"resets in 12h 4m": 12*time.Hour + 4*time.Minute, "resets in 9m": 9 * time.Minute, "resets in 1h": time.Hour, "resets in 40s": 40 * time.Second} {
		if at, ok := resetTime("FREE · 0:44/30:00 hours daily · "+text+" │", now); !ok || !at.Equal(now.Add(want)) {
			t.Errorf("%q is read as %v, %v", text, at.Sub(now), ok)
		}
	}
	if _, ok := resetTime("the counter resets in a while", now); ok {
		t.Error("a text without a time is read as one")
	}
}
