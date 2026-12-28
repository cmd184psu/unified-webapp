package coord

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

type fakeScreens struct {
	screen      map[string]string
	nudged      []string
	modeled     []string
	setErr      error
	modelBanner string
	modelFamily string
}

func (f *fakeScreens) Capture(_ context.Context, s string, _ int) (string, error) {
	if v, ok := f.screen[s]; ok {
		return v, nil
	}
	return "", context.Canceled
}
func (f *fakeScreens) Nudge(_ context.Context, s string, p seat.Profile) error {
	if seat.Halted(p, f.screen[s]) != "" {
		return seat.ErrHalted
	}
	f.nudged = append(f.nudged, s+":"+p.NudgeText)
	return nil
}
func (f *fakeScreens) ProfileNamed(context.Context, string) (seat.Profile, error) {
	return seat.Profile{}, context.Canceled
}
func (f *fakeScreens) SetModel(_ context.Context, s string, p seat.Profile, family string) (seat.EnsureResult, error) {
	if seat.Halted(p, f.screen[s]) != "" {
		return seat.EnsureResult{}, seat.ErrHalted
	}
	if f.setErr != nil {
		return seat.EnsureResult{}, f.setErr
	}
	entry := ""
	for _, m := range p.Models {
		if m.Family == family {
			entry = m.Entry
		}
	}
	if entry == "" {
		return seat.EnsureResult{}, seat.ErrModelNotApproved
	}
	f.modeled = append(f.modeled, s+":"+family)
	f.modelBanner = entry + " · /opt/unified-webapp · /model to change · Chat: New chat"
	f.modelFamily = family
	f.screen[s] = f.modelBanner + "\nEnter a coding task"
	return seat.EnsureResult{Banner: f.modelBanner, Steps: 2, Attempts: 1}, nil
}
func (f *fakeScreens) CurrentModel(ctx context.Context, s string, p seat.Profile) (string, string, error) {
	scr, err := f.Capture(ctx, s, 0)
	if err != nil {
		return "", "", err
	}
	banner := seat.ModelBanner(scr)
	return banner, seat.ApprovedFamily(p, banner), nil
}

// seatwatch.sh's rules on AF-11's seat runner: an idle seat at its input box is nudged with
// a queue reminder once per renotify period; a changing spinner box is not activity; a
// seat showing the take-over screen is never typed into, the owner is told instead.
func TestTheWatcherNudgesIdleSeatsAndNeverTypesIntoAHaltScreen(t *testing.T) {
	now := time.Unix(1000, 0)
	cfg := &Config{Seats: []Seat{
		{Callsign: "deepseek4", Session: "deepseek4", Nudge: true, Ready: []string{"Enter a coding task"}},
		{Callsign: "fb-beam", Session: "freebuff-beam", Nudge: true},
	}}
	sc := &fakeScreens{screen: map[string]string{
		"deepseek4":     "done with TASK-1\n╭ ad 1 ╮\nEnter a coding task",
		"freebuff-beam": "This session is in use elsewhere. Take over to move it here",
	}}
	var notes []string
	w := &Watcher{Cfg: cfg, Screens: sc, Now: func() time.Time { return now }, Notify: func(_ context.Context, s string) { notes = append(notes, s) }}
	if d := w.Pass(context.Background(), false); len(d) != 0 {
		t.Fatalf("first look: %v", d)
	}
	now = now.Add(11 * time.Minute)
	sc.screen["deepseek4"] = "done with TASK-1\n╭ ad 2 (rotated) ╮\nEnter a coding task"
	w.Pass(context.Background(), false)
	if strings.Join(sc.nudged, ",") != "deepseek4:do this task: "+filepath.Join(w.Cfg.QueueDir, "deepseek4.md") {
		t.Fatalf("nudged %v", sc.nudged)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "fb-beam") || !strings.Contains(notes[0], "in use elsewhere") {
		t.Fatalf("notes %v", notes)
	}
	now = now.Add(5 * time.Minute)
	w.Pass(context.Background(), false)
	if len(sc.nudged) != 1 || len(notes) != 1 {
		t.Fatal("at most one nudge or notice per renotify period")
	}
	if err := w.NudgeNow(context.Background(), "deepseek4"); err != nil || sc.nudged[1] != "deepseek4:can you do this task? "+filepath.Join(w.Cfg.QueueDir, "deepseek4.md") {
		t.Fatalf("manual follow-up = %v, %v", sc.nudged, err)
	}
	if err := w.NudgeNow(context.Background(), "fb-beam"); err != seat.ErrHalted {
		t.Fatalf("a nudge by hand into a halt screen: %v", err)
	}
}

// The watcher marks a seat Dead only for the program's own message in its program region at an
// idle prompt. Dead words in agent output on a working screen or in scrollback are not Dead.
func TestWatcherDeadTextNeedsProgramRegion(t *testing.T) {
	now := time.Unix(1000, 0)
	cfg := &Config{Seats: []Seat{{Callsign: "fb", Session: "fb"}}}
	sc := &fakeScreens{screen: map[string]string{"fb": ""}}
	w := &Watcher{Cfg: cfg, Screens: sc, Now: func() time.Time { return now }}

	filler := make([]string, 20)
	for i := range filler {
		filler[i] = "earlier chat line"
	}

	// Dead words in agent output on a working screen: not Dead.
	sc.screen["fb"] = strings.Join([]string{"agent output: free session ended", "working...", "Enter a coding task"}, "\n")
	if d := w.Pass(context.Background(), true); len(d) != 0 || w.Seats()[0].Dead {
		t.Fatalf("working screen: decisions %v, dead %v", d, w.Seats()[0].Dead)
	}

	// Dead words in scrollback, well above the idle prompt: not Dead.
	scrollback := append([]string{"Your free session ended, so the agent stopped here."}, filler...)
	scrollback = append(scrollback, "Enter a coding task")
	sc.screen["fb"] = strings.Join(scrollback, "\n")
	if d := w.Pass(context.Background(), true); len(d) != 0 || w.Seats()[0].Dead {
		t.Fatalf("scrollback: decisions %v, dead %v", d, w.Seats()[0].Dead)
	}

	// The real message at the idle prompt: Dead, with a notify decision.
	real := append(append([]string{}, filler...),
		"Your free session ended, so the agent stopped here. Send a message to start a new session and continue.",
		"Enter a coding task")
	sc.screen["fb"] = strings.Join(real, "\n")
	d := w.Pass(context.Background(), true)
	if !w.Seats()[0].Dead {
		t.Fatal("idle prompt: real dead message did not mark the seat Dead")
	}
	if len(d) != 1 || d[0].Kind != "notify" || d[0].Detail != "session ended" {
		t.Fatalf("idle prompt: decisions %v, want one notify for session ended", d)
	}
}

// AC11: the Watcher method flips an idle seat, returns ErrUnknownSeat for a callsign with no
// session, passes ErrHalted through, and refuses with a conflict while the seat has a task in
// its queue file (R6).
func TestWatcherSetModel(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg := &Config{QueueDir: dir, Seats: []Seat{
		{Callsign: "deepseek4", Session: "deepseek4"},
		{Callsign: "nosession"},
	}}
	sc := &fakeScreens{screen: map[string]string{"deepseek4": "Enter a coding task"}}
	w := &Watcher{Cfg: cfg, Screens: sc}

	// Flips an idle seat.
	res, err := w.SetModel(ctx, "deepseek4", "beam")
	if err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if res.Callsign != "deepseek4" || res.Family != "beam" {
		t.Fatalf("result callsign=%q family=%q", res.Callsign, res.Family)
	}
	if !strings.Contains(res.Banner, "Beam 1.0") || res.Steps != 2 || res.Attempts != 1 {
		t.Fatalf("result banner=%q steps=%d attempts=%d", res.Banner, res.Steps, res.Attempts)
	}
	if len(sc.modeled) != 1 || sc.modeled[0] != "deepseek4:beam" {
		t.Fatalf("modeled %v", sc.modeled)
	}

	// Read-only current model: banner and family from a capture, nothing typed.
	banner, family, err := w.CurrentModel(ctx, "deepseek4")
	if err != nil {
		t.Fatalf("CurrentModel: %v", err)
	}
	if !strings.Contains(banner, "Beam 1.0") || family != "beam" {
		t.Fatalf("CurrentModel banner=%q family=%q", banner, family)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("CurrentModel typed: %v", sc.modeled)
	}

	// Unknown seat, and a seat with no session.
	for _, cs := range []string{"nobody", "nosession"} {
		if _, err := w.SetModel(ctx, cs, "beam"); !errors.Is(err, ErrUnknownSeat) {
			t.Fatalf("SetModel(%q) err = %v, want ErrUnknownSeat", cs, err)
		}
		if _, _, err := w.CurrentModel(ctx, cs); !errors.Is(err, ErrUnknownSeat) {
			t.Fatalf("CurrentModel(%q) err = %v, want ErrUnknownSeat", cs, err)
		}
	}

	// A family that is not approved: refused, nothing typed.
	if _, err := w.SetModel(ctx, "deepseek4", "flint"); !errors.Is(err, seat.ErrModelNotApproved) {
		t.Fatalf("unapproved family err = %v, want ErrModelNotApproved", err)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("unapproved family typed: %v", sc.modeled)
	}

	// ErrHalted passes through unchanged, nothing typed.
	sc.screen["deepseek4"] = "This session is in use elsewhere. Take over to move it here"
	if _, err := w.SetModel(ctx, "deepseek4", "beam"); !errors.Is(err, seat.ErrHalted) {
		t.Fatalf("halt screen err = %v, want ErrHalted", err)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("halt screen typed: %v", sc.modeled)
	}
	sc.screen["deepseek4"] = "Enter a coding task"

	// R6: a task in the queue file is a conflict, nothing typed.
	qf := filepath.Join(dir, "deepseek4.md")
	if err := os.WriteFile(qf, []byte("# Queue for deepseek4\n\n## CURRENT TASK: TASK-1  Do the thing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SetModel(ctx, "deepseek4", "beam"); !errors.Is(err, ErrSeatBusy) {
		t.Fatalf("busy queue err = %v, want ErrSeatBusy", err)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("busy seat typed: %v", sc.modeled)
	}

	// A stage agentflow is running on the session is also a task, whatever the file says.
	if err := os.WriteFile(qf, []byte("# Queue for deepseek4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Busy = func(string) bool { return true }
	if _, err := w.SetModel(ctx, "deepseek4", "beam"); !errors.Is(err, ErrSeatBusy) {
		t.Fatalf("running stage err = %v, want ErrSeatBusy", err)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("busy seat typed: %v", sc.modeled)
	}
	w.Busy = nil

	// An empty queue file allows the flip.
	if err := os.WriteFile(qf, []byte("# Queue for deepseek4\n\n## No task right now.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SetModel(ctx, "deepseek4", "solar"); err != nil {
		t.Fatalf("idle queue SetModel: %v", err)
	}
	if len(sc.modeled) != 2 || sc.modeled[1] != "deepseek4:solar" {
		t.Fatalf("modeled %v", sc.modeled)
	}
}
