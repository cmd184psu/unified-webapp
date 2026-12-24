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
