package seat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// choiceSeat is a terminal whose program has too few hours left for its model. Like Freebuff it keeps the message it
// did not send, opens the model menu on Enter, and ends when the clearing key is pressed twice at an empty prompt.
type choiceSeat struct {
	*mux.Fake
	mu      sync.Mutex
	shows   string // "", "box" or "menu"
	message string
	chosen  bool
	keys    []string
}

func (c *choiceSeat) SendText(_ context.Context, _, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.message += text
	return nil
}

func (c *choiceSeat) SendKeys(_ context.Context, _ string, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, key := range keys {
		c.keys = append(c.keys, key)
		c.press(key)
	}
	return nil
}

func (c *choiceSeat) press(key string) {
	switch {
	case key == "Enter" && c.shows == "box":
		c.shows = "menu"
	case key == "Enter" && c.shows == "menu":
		c.shows, c.chosen = "", true
	case key == "Enter" && c.message == defaultModelCommand:
		c.shows, c.message = "menu", ""
	case key == "Enter" && c.message != "":
		c.shows = "box"
	case key == "Escape":
		c.shows = ""
	case key == keyClearMessage:
		c.message = ""
	}
}

func (c *choiceSeat) Capture(context.Context, string, int) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.shows == "box":
		return "│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │\n│ Enter: choose another model  Esc: back to draft │", nil
	case c.shows == "menu":
		return "↑↓ choose model · Enter select · Esc cancel\n│ › Other Model │\n FREE · 0:44/30:00 hours daily · resets in 2h 4m", nil
	case c.message != "":
		return "│ " + c.message + " │", nil
	}
	return "│ Enter a coding task or / for commands │", nil
}

func newChoiceSeat(t *testing.T) (*Adapter, *choiceSeat) {
	t.Helper()
	a, fm, queue := queueSeat(t, "deaf")
	c := &choiceSeat{Fake: fm}
	a.Mux = func(context.Context) (mux.Multiplexer, error) { return c, nil }
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(50 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"Enter a coding task"}}}}
	}
	return a, c
}

// checkLeftAsFound checks that the seat is ready for its next task: no model was chosen, and the message is gone.
func checkLeftAsFound(t *testing.T, c *choiceSeat) {
	t.Helper()
	if c.chosen {
		t.Errorf("another model was chosen (keys %q)", c.keys)
	}
	if c.shows != "" || c.message != "" {
		t.Errorf("the seat shows %q with the message %q (keys %q)", c.shows, c.message, c.keys)
	}
	if n := strings.Count(strings.Join(c.keys, " "), keyClearMessage); n > 1 {
		t.Errorf("the key that clears the message was pressed %d times", n)
	}
}

func TestASeatWithTooFewHoursGivesTheTaskBack(t *testing.T) {
	a, c := newChoiceSeat(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	_, err := a.Run(ctx, queueReq(t, "worker"))
	var failed *runner.Error
	if !errors.As(err, &failed) || failed.Class != runner.ErrUsageTapped || !strings.Contains(failed.Msg, "Not enough hours for Fake Model Fast") {
		t.Fatalf("the account's message did not come through: %v", err)
	}
	_, stated, _ := strings.Cut(failed.Msg, "It resets ")
	back, err := time.Parse(time.RFC3339, stated)
	if wait := time.Until(back); err != nil || wait < 2*time.Hour || wait > 2*time.Hour+5*time.Minute {
		t.Errorf("%q does not say that the hours are back in 2h 4m", failed.Msg)
	}
	checkLeftAsFound(t, c)
}

// A seat that shows its model menu does not work, however it got there.
func TestASeatWithItsModelMenuOpenGivesTheTaskBack(t *testing.T) {
	a, c := newChoiceSeat(t)
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	req := queueReq(t, "worker")
	c.shows = "menu"
	st := queueState{Marker: "cw-1", Session: ownerSession, Profile: "q", Nudges: 1, Engaged: true, Result: req.StageDir + "/queue/RESULT.json"}
	if err := writeQueueState(req.StageDir, st); err != nil {
		t.Fatal(err)
	}
	_, err := a.Run(ctx, req)
	if !errors.Is(err, ErrGaveUp) {
		t.Fatalf("the task was not given back: %v", err)
	}
	checkLeftAsFound(t, c)
}

// The used-up check counts only the idle program region at the bottom: scrollback words are ignored,
// a working screen gives nothing, and a real used-up box at the bottom is detected.
func TestUsedUpIgnoresScrollback(t *testing.T) {
	prof := Freebuff()
	scrollback := append([]string{"Not enough hours for Fake Model Fast: an hour on it takes 3 hours."}, programTestFiller(20)...)
	ignored := programTestScreen(scrollback, []string{"Enter a coding task"})
	if said := usedUpText(prof, ignored); said != "" {
		t.Errorf("scrollback words read as the account's message: %q", said)
	}

	real := programTestScreen(programTestFiller(20), []string{
		"│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │",
		"│ Enter: choose another model  Esc: back to draft │",
	})
	if said := usedUpText(prof, real); !strings.Contains(said, "Not enough hours for") {
		t.Errorf("real used-up box at the bottom not detected: %q", said)
	}

	working := programTestScreen(programTestFiller(20), []string{
		"│ Not enough hours for Fake Model Fast: an hour on it takes 3 hours. │",
		"working...",
	})
	if said := usedUpText(prof, working); said != "" {
		t.Errorf("working screen read as the account's message: %q", said)
	}
}

// The words count only at the bottom of the screen, where the program shows its boxes.
func TestUsedUpWordsInTheChatMeanNothing(t *testing.T) {
	screen := "the log says: Not enough hours for Fake Model\n" + strings.Repeat("a line of work\n", 25)
	if said := usedUpText(Freebuff(), screen); said != "" {
		t.Errorf("read %q as the account's own message", said)
	}
}

// exact refusal texts used by the limit tests.
const (
	limitDaily5h     = "You've reached the daily limit on free-model requests. It resets in about 5 hours."
	limitDaily4h     = "You've reached the daily limit on free-model requests. It resets in about 4 hours."
	limitDaily45m    = "You've reached the daily limit on free-model requests. It resets in about 45 minutes."
	limitDailyNoTime = "You've reached the daily limit on free-model requests."
	limitHoursText   = "Not enough hours for Fake Model Fast: an hour on it takes 3 hours."
	limitEndedText   = "Your free session ended, so the agent stopped here."
)

// limitBox is a screen where Freebuff shows text in its own box above the prompt.
func limitBox(text string) string {
	return "Enter a coding task or / for commands\n│ " + text + " │\n"
}

// Exact refusal texts and the session-ended text match only when Freebuff shows them, never in ordinary work output.
func TestLimitExactTexts(t *testing.T) {
	prof := Freebuff()
	dailyScreen := limitBox(limitDaily5h)
	dailyRef, ok := detectRefusal(prof, dailyScreen)
	if !ok {
		t.Fatalf("daily refusal %q was not recognised", limitDaily5h)
	}
	if dailyRef.Kind == "" || !strings.Contains(dailyRef.Said, dailyLimitText) {
		t.Errorf("daily refusal = %+v, want a kind and text holding %q", dailyRef, dailyLimitText)
	}
	hoursScreen := limitBox(limitHoursText)
	hoursRef, ok := detectRefusal(prof, hoursScreen)
	if !ok {
		t.Fatalf("hours refusal %q was not recognised", limitHoursText)
	}
	if hoursRef.Kind == "" || !strings.Contains(hoursRef.Said, "Not enough hours for") {
		t.Errorf("hours refusal = %+v, want a kind and text holding %q", hoursRef, "Not enough hours for")
	}
	if hoursRef.Kind == dailyRef.Kind {
		t.Errorf("hours and daily refusals share kind %q", hoursRef.Kind)
	}
	if got := usedUpText(prof, hoursScreen); got == "" {
		t.Errorf("usedUpText on %q = %q, want the hours message", limitHoursText, got)
	}
	endedScreen := limitBox(limitEndedText)
	if !sessionEnded(prof, endedScreen) {
		t.Errorf("session-ended text %q in Freebuff's box was not recognised", limitEndedText)
	}
	work := "• Thinking\n  The daily limit on free-model requests and Not enough hours for must be handled in usedup.go.\n" +
		"• Read internal/agentflow/runner/seat/usedup.go\n  12  // " + limitDaily5h + "\n  13  // " + limitHoursText + "\n  14  // " + limitEndedText + "\n" +
		"• Answer\n  Done.\nEnter a coding task\n"
	if ref, ok := detectRefusal(prof, work); ok {
		t.Errorf("ordinary work output read as a refusal %+v", ref)
	}
	if sessionEnded(prof, work) {
		t.Errorf("ordinary work output read as a session end")
	}
	if got := usedUpText(prof, work); got != "" {
		t.Errorf("ordinary work output read as used up: %q", got)
	}
	if got := halted(prof, work); got != "" {
		t.Errorf("ordinary work output halted the seat on %q", got)
	}
}

// Recognises both the hours refusal and the daily free-model request refusal, parses the stated reset time
// (hours or minutes), reads the model menu for the hours reset with a one hour fallback, and records a
// refusal again from the new time after the earlier record was cleared.
func TestLimitRecognisesBothRefusals(t *testing.T) {
	prof := Freebuff()
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	hoursScreen := limitBox(limitHoursText)
	hoursRef, ok := detectRefusal(prof, hoursScreen)
	if !ok {
		t.Fatal("hours refusal was not recognised")
	}
	dailyScreen := limitBox(limitDaily5h)
	dailyRef, ok := detectRefusal(prof, dailyScreen)
	if !ok {
		t.Fatal("daily refusal was not recognised")
	}
	if hoursRef.Kind == "" || dailyRef.Kind == "" || hoursRef.Kind == dailyRef.Kind {
		t.Errorf("refusals = %+v and %+v, want two different non-empty kinds", hoursRef, dailyRef)
	}

	// A seat whose model menu never opens gives no time from the menu.
	quiet := newFakeMenu(withMenuIgnoreModel())
	if err := quiet.Create(ctx, muxSpec(ownerSession)); err != nil {
		t.Fatal(err)
	}
	quietProf := Freebuff()
	quietProf.ModelWait = Duration(50 * time.Millisecond)

	for _, tc := range []struct {
		text string
		want time.Duration
	}{
		{limitDaily5h, 5 * time.Hour},
		{limitDaily45m, 45 * time.Minute},
	} {
		screen := limitBox(tc.text)
		ref, ok := detectRefusal(prof, screen)
		if !ok {
			t.Fatalf("%q was not recognised", tc.text)
		}
		if got := refusalResetTime(ctx, quiet, ownerSession, quietProf, screen, ref, now); !got.Equal(now.Add(tc.want)) {
			t.Errorf("reset for %q = %v, want in %v", tc.text, got.Sub(now), tc.want)
		}
	}

	// An hours refusal without a time on screen takes the time from the model menu.
	menu := newFakeMenu()
	if err := menu.Create(ctx, muxSpec(ownerSession)); err != nil {
		t.Fatal(err)
	}
	if got := refusalResetTime(ctx, hoursMenu{menu}, ownerSession, prof, hoursScreen, hoursRef, now); !got.Equal(now.Add(12*time.Hour + 4*time.Minute)) {
		t.Errorf("hours reset from the model menu = %v, want in 12h 4m", got.Sub(now))
	}
	// Neither the screen nor the menu gives a time: now plus one hour.
	if got := refusalResetTime(ctx, quiet, ownerSession, quietProf, hoursScreen, hoursRef, now); !got.Equal(now.Add(time.Hour)) {
		t.Errorf("hours fallback reset = %v, want in 1h", got.Sub(now))
	}
	dailyNoTimeScreen := limitBox(limitDailyNoTime)
	dailyNoTimeRef, ok := detectRefusal(prof, dailyNoTimeScreen)
	if !ok {
		t.Fatalf("daily refusal without a time %q was not recognised", limitDailyNoTime)
	}
	if got := refusalResetTime(ctx, quiet, ownerSession, quietProf, dailyNoTimeScreen, dailyNoTimeRef, now); !got.Equal(now.Add(time.Hour)) {
		t.Errorf("daily fallback reset = %v, want in 1h", got.Sub(now))
	}

	// The refusal is recorded for the seat's home and model, and appears again from the new time after clearing.
	st, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	current := now
	profHome := Freebuff()
	profHome.Home = "home-shared"
	a := &Adapter{
		Store: st,
		Clock: func() time.Time { return current },
		Board: &runner.SeatBoard{},
		Mux:   func(context.Context) (mux.Multiplexer, error) { return quiet, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": profHome}
		},
	}
	req := queueReq(t, "worker")
	req.Model = "q"
	req.SeatModel = "Fake Model Fast"
	queueFile := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queueFile, []byte("# brief\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	qst := queueState{Marker: "cw-1", Session: ownerSession, QueueFile: queueFile, Profile: "q", Engaged: true,
		Result: filepath.Join(req.StageDir, "queue", "RESULT.json")}
	if err := writeQueueState(req.StageDir, qst); err != nil {
		t.Fatal(err)
	}

	// The hours refusal is recorded for the menu's reset time, with no seat rest or strike.
	hfm := newFakeMenu()
	if err := hfm.Create(ctx, muxSpec(ownerSession)); err != nil {
		t.Fatal(err)
	}
	href, ok := detectRefusal(profHome, hoursScreen)
	if !ok {
		t.Fatal("hours refusal was not recognised")
	}
	res, herr := a.handleRefusal(ctx, hoursMenu{hfm}, req, qst, profHome, hoursScreen, href)
	if !res.Incomplete {
		t.Errorf("hours refusal result = %+v, want incomplete", res)
	}
	var failedErr *runner.Error
	if !errors.As(herr, &failedErr) || failedErr.Class != runner.ErrSeatBusy {
		t.Errorf("hours refusal error = %v, want ErrSeatBusy", herr)
	}
	if n, ok := a.Board.Get(req.Job.Stage); ok && n.Kind == runner.SeatBlocked {
		t.Errorf("hours refusal raised SeatBlocked %q", n.Message)
	}
	if rests, err := st.SeatRests(ctx); err != nil || len(rests) != 0 {
		t.Errorf("hours refusal recorded seat rests %+v (err %v), want none", rests, err)
	}
	rows, err := st.ListHomeUsedUp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("home used up = %+v, want one record", rows)
	}
	rec := rows[0]
	if rec.Home != "home-shared" || !store.HomeModelMatches(rec.Model, "Fake Model Fast") || rec.Reason != store.RefusalHours {
		t.Errorf("hours record = %+v, want home home-shared, model Fake Model Fast, reason %q", rec, store.RefusalHours)
	}
	if rec.Until != now.Add(12*time.Hour+4*time.Minute).UnixMilli() {
		t.Errorf("hours record until = %v, want in 12h 4m", time.UnixMilli(rec.Until).Sub(now))
	}
	if removed, err := st.ClearHomeUsedUp(ctx, rec.Home, rec.Model); err != nil || !removed {
		t.Fatalf("clear home used up = %v, %v", removed, err)
	}
	if rows, err := st.ListHomeUsedUp(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("home used up after clearing = %+v (err %v), want none", rows, err)
	}

	// The daily refusal appears again later: it is recorded again from the new time.
	current = now.Add(6 * time.Hour)
	dailyAgainScreen := limitBox(limitDaily4h)
	dailyAgainRef, ok := detectRefusal(profHome, dailyAgainScreen)
	if !ok {
		t.Fatal("daily refusal after clearing was not recognised")
	}
	res, herr = a.handleRefusal(ctx, quiet, req, qst, profHome, dailyAgainScreen, dailyAgainRef)
	if !res.Incomplete {
		t.Errorf("daily refusal result = %+v, want incomplete", res)
	}
	failedErr = nil
	if !errors.As(herr, &failedErr) || failedErr.Class != runner.ErrSeatBusy {
		t.Errorf("daily refusal error = %v, want ErrSeatBusy", herr)
	}
	if n, ok := a.Board.Get(req.Job.Stage); ok && n.Kind == runner.SeatBlocked {
		t.Errorf("daily refusal raised SeatBlocked %q", n.Message)
	}
	rows, err = st.ListHomeUsedUp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("home used up after re-recording = %+v, want one record", rows)
	}
	rec = rows[0]
	if rec.Home != "home-shared" || !store.HomeModelMatches(rec.Model, "Fake Model Fast") || rec.Reason != store.RefusalDailyLimit {
		t.Errorf("daily record = %+v, want home home-shared, model Fake Model Fast, reason %q", rec, store.RefusalDailyLimit)
	}
	if rec.Until != current.Add(4*time.Hour).UnixMilli() {
		t.Errorf("re-recorded until = %v, want in 4h from the new time", time.UnixMilli(rec.Until).Sub(current))
	}
}
