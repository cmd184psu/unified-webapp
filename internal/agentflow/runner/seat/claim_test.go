package seat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// menuSeat is an adapter whose one seat is a fake Freebuff with a model menu, showing Beam.
func menuSeat(t *testing.T, opts ...menuOpt) (*Adapter, *fakeMenu) {
	t.Helper()
	old := resetSettle
	resetSettle = 20 * time.Millisecond
	t.Cleanup(func() { resetSettle = old })
	ctx := context.Background()
	fm := newFakeMenu(opts...)
	_ = fm.Create(ctx, muxSpec(ownerSession))
	prof := Freebuff()
	prof.TmuxSession = ownerSession
	prof.NudgeWait = Duration(time.Hour)
	prof.ModelWait = Duration(200 * time.Millisecond)
	prof.QueueFile = filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(prof.QueueFile, []byte("# brief\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureModel(ctx, fm, ownerSession, prof, "beam"); err != nil {
		t.Fatal(err)
	}
	fm.inputs = nil
	a := &Adapter{
		Board:    &runner.SeatBoard{},
		Mux:      func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile { return map[string]Profile{"q": prof} },
		Poll:     10 * time.Millisecond,
	}
	return a, fm
}

// H6: a job gets a fresh session on the model it asks for, before the seat hears of the job.
func TestAJobClaimsItsSeatForItsModel(t *testing.T) {
	a, fm := menuSeat(t)
	req := queueReq(t, "worker")
	req.Family = "deepseek"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	waitFor(t, "the job's opening line", func() bool { return strings.Contains(strings.Join(fm.Inputs(), "|"), "TASK-") })
	cancel()
	get(t, ch)
	in := fm.Inputs()
	reset, model := slices.Index(in, "/new"), slices.Index(in, "/model")
	task := slices.IndexFunc(in, namesATaskFile)
	if reset < 0 || model < reset || task < model {
		t.Errorf("inputs = %q, want /new, then /model, then the job", in)
	}
	screen, _ := fm.Capture(context.Background(), ownerSession, 0)
	if got := ApprovedFamily(Freebuff(), ModelBanner(screen)); got != "deepseek" {
		t.Errorf("the seat runs %q, want deepseek", got)
	}
}

func namesATaskFile(line string) bool { return strings.Contains(line, "TASK-") }

// menuProf returns the queue seat profile of an adapter.
func menuProf(t *testing.T, a *Adapter) Profile {
	t.Helper()
	p, ok := a.Profiles(context.Background())["q"]
	if !ok {
		t.Fatal("the menu adapter has no q profile")
	}
	return p
}

// claimReq is a queue-seat request for q on the fake seat.
func claimReq(t *testing.T) runner.Request {
	req := queueReq(t, "worker")
	req.Model = "q"
	return req
}

// seatBanner reads the model banner on the fake seat's screen.
func seatBanner(t *testing.T, fm *fakeMenu) string {
	t.Helper()
	screen, err := fm.Capture(context.Background(), ownerSession, 0)
	if err != nil {
		t.Fatal(err)
	}
	return ModelBanner(screen)
}

// R4/R5: open sessions are kept, and a claim reads the model menu and picks Flint then other free entries.
func TestLimitClaimMenuFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("open session is kept without /new or /model", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		req := claimReq(t)
		req.KeepSession = true
		req.SeatModel = "Beam 1.0"
		req.Family = "beam"
		fm.inputs = nil
		reset, err := claimForJob(ctx, fm, prof, req)
		if err != nil || reset {
			t.Fatalf("claimForJob = (%v, %v), want (false, nil)", reset, err)
		}
		if got := fm.Inputs(); len(got) != 0 {
			t.Errorf("inputs = %q, want nothing typed", got)
		}
		if !strings.Contains(seatBanner(t, fm), "Beam 1.0") {
			t.Errorf("the kept session lost its banner: %q", seatBanner(t, fm))
		}
	})

	t.Run("open session ended on a used-up model gets no job", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		// Open the model menu: no banner shows while it is open, as after a session ended.
		_ = fm.SendText(ctx, ownerSession, "/model")
		_ = fm.SendKeys(ctx, ownerSession, "Enter")
		_, _ = fm.Capture(ctx, ownerSession, 0)
		_, _ = fm.Capture(ctx, ownerSession, 0)
		if !fm.MenuOpen() {
			t.Fatal("the menu should be open")
		}
		req := claimReq(t)
		req.KeepSession = true
		req.SeatModel = "Beam 1.0"
		req.UsedUpModels = []string{"Beam 1.0"}
		reset, err := claimForJob(ctx, fm, prof, req)
		var re *runner.Error
		if reset || !errors.As(err, &re) || re.Class != runner.ErrSeatBusy || re.Msg != "open session ended on used-up model" {
			t.Fatalf("claimForJob = (%v, %v), want (false, seat_busy open session ended on used-up model)", reset, err)
		}
	})

	t.Run("menu classification keeps free entries and drops paid and primary ones", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		got, err := ReadFallbackModels(ctx, fm, ownerSession, prof, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"Flint 1.1 · Recursive · coding",
			"Nemotron 3.5 Lightning · Fast",
			"Glyph Cluster · Stealth preview",
			"Solar Mini 4.5 · Fast and light · Promotional",
		}
		if !slices.Equal(got, want) {
			t.Errorf("fallback entries = %q, want %q", got, want)
		}
	})

	t.Run("menu with a FREE section offers only entries marked FREE or under it", func(t *testing.T) {
		screen := strings.Join([]string{
			" choose model ",
			" │ › GPT-6 Luna • High · Strong all-around │",
			" │   Flint 1.1 · Recursive · coding │",
			" FREE ",
			" │   Gemini Free · FREE · fast │",
			" │   Qwen Free · fast │",
			" │   Paid One • Balanced │",
			" │   $ Cheap Paid │",
			" ↑↓ choose model · Enter select · Esc cancel",
		}, "\n")
		entries, freeMenu := menuEntryLines(Freebuff(), screen)
		got := freeFallbackEntries(entries, freeMenu, nil)
		want := []string{"Gemini Free · FREE · fast", "Qwen Free · fast"}
		if !slices.Equal(got, want) {
			t.Errorf("FREE menu entries = %q, want %q", got, want)
		}
	})

	t.Run("Flint is picked first then other free entries", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		req := claimReq(t)
		req.FallbackAllowed = true
		req.SeatModel = "Flint 1.1"
		req.UsedUpModels = []string{"DeepSeek", "Beam 1.0", "Solar Pro 4"}
		reset, err := claimForJob(ctx, fm, prof, req)
		if err != nil || !reset {
			t.Fatalf("claimForJob = (%v, %v), want (true, nil)", reset, err)
		}
		if banner := seatBanner(t, fm); !strings.Contains(banner, "Flint 1.1") {
			t.Errorf("banner = %q, want Flint 1.1", banner)
		}
		in := fm.Inputs()
		if slices.Index(in, "/new") != 0 {
			t.Errorf("inputs = %q, want the reset first", in)
		}
	})

	t.Run("used-up Flint falls to the next free entry", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		req := claimReq(t)
		req.FallbackAllowed = true
		req.SeatModel = "Flint 1.1"
		req.UsedUpModels = []string{"Flint 1.1"}
		reset, err := claimForJob(ctx, fm, prof, req)
		if err != nil || !reset {
			t.Fatalf("claimForJob = (%v, %v), want (true, nil)", reset, err)
		}
		if banner := seatBanner(t, fm); !strings.Contains(banner, "Nemotron 3.5 Lightning") {
			t.Errorf("banner = %q, want Nemotron 3.5 Lightning", banner)
		}
	})

	t.Run("no fallback when the menu yields no free entry", func(t *testing.T) {
		a, fm := menuSeat(t)
		prof := menuProf(t, a)
		req := claimReq(t)
		req.FallbackAllowed = true
		req.SeatModel = "Flint 1.1"
		req.UsedUpModels = []string{"Flint 1.1", "Nemotron 3.5 Lightning", "Glyph Cluster", "Solar Mini 4.5"}
		reset, err := claimForJob(ctx, fm, prof, req)
		var re *runner.Error
		if !reset || !errors.As(err, &re) || re.Class != runner.ErrUsageTapped || re.Msg != "no fallback model available" {
			t.Fatalf("claimForJob = (%v, %v), want (true, usage_tapped no fallback model available)", reset, err)
		}
		_, _ = fm.Capture(ctx, ownerSession, 0)
		_, _ = fm.Capture(ctx, ownerSession, 0)
		if fm.MenuOpen() {
			t.Error("the model menu should be closed when no fallback is available")
		}
	})

	t.Run("no fallback when the menu cannot be read", func(t *testing.T) {
		old := resetSettle
		resetSettle = 20 * time.Millisecond
		t.Cleanup(func() { resetSettle = old })
		fm := newFakeMenu(withMenuIgnoreModel())
		if err := fm.Create(ctx, muxSpec(ownerSession)); err != nil {
			t.Fatal(err)
		}
		prof := Freebuff()
		prof.TmuxSession = ownerSession
		prof.ModelWait = Duration(100 * time.Millisecond)
		req := claimReq(t)
		req.FallbackAllowed = true
		req.SeatModel = ""
		reset, err := claimForJob(ctx, fm, prof, req)
		var re *runner.Error
		if !reset || !errors.As(err, &re) || re.Class != runner.ErrUsageTapped || re.Msg != "no fallback model available" {
			t.Fatalf("claimForJob = (%v, %v), want (true, usage_tapped no fallback model available)", reset, err)
		}
	})
}

func TestRecordClaimedModelStoresBanner(t *testing.T) {
	ctx := context.Background()
	a, _ := menuSeat(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a.Store = st
	if err := a.RecordClaimedModel(ctx, claimReq(t)); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSeatModelState(ctx, "fb")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "Beam 1.0" {
		t.Errorf("stored seat model = %q, want Beam 1.0", got.Model)
	}
}


// H6: a seat that cannot be put on the job's model does not get the job.
func TestASeatOnTheWrongModelGetsNoJob(t *testing.T) {
	a, fm := menuSeat(t, withMenuOmitEntry("DeepSeek"))
	req := queueReq(t, "worker")
	req.Family = "deepseek"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := a.Run(ctx, req)
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrCrash {
		t.Fatalf("err = %v, want the class %s", err, runner.ErrCrash)
	}
	if !strings.Contains(err.Error(), "deepseek") {
		t.Errorf("err = %v, want it to name the model", err)
	}
	if slices.ContainsFunc(fm.Inputs(), namesATaskFile) {
		t.Errorf("the job was given to the seat: %q", fm.Inputs())
	}
}
