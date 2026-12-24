package seat

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// patientSeat is a queue seat that shows a working sign and has a nudge wait longer than its turn.
func patientSeat(t *testing.T, mode string) (*Adapter, *mux.Fake) {
	t.Helper()
	a, fm, queue := queueSeat(t, mode)
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(3 * time.Second),
			ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"working..."}, ScreenStateIdle: {"owner seat idle"}}}}
	}
	return a, fm
}

func rejected(t *testing.T, req runner.Request) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(req.StageDir, queueDirName, "RESULT.rejected.*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

// A seat writes a long answer in steps. AF does not take the file away while the seat is still at work.
func TestAnUnfinishedResultIsLeftToTheSeat(t *testing.T) {
	a, fm := patientSeat(t, "two-steps")
	req := queueReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil {
		t.Fatal(o.err)
	}
	if n := rejected(t, req); n != 0 {
		t.Errorf("results put aside = %d, want 0", n)
	}
	if typed := strings.Join(fm.TypedInto(ownerSession), "|"); strings.Contains(typed, "end_marker") || strings.Contains(typed, "agentflow") {
		t.Errorf("AF interrupted the seat: %q", typed)
	}
}

// When only the check word is missing, the seat is asked for the check word and not for the whole answer,
// and the owner hears nothing of it.
func TestAForgottenCheckWordIsAllThatIsAskedFor(t *testing.T) {
	a, fm := patientSeat(t, "forgets")
	req := queueReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil {
		t.Fatal(o.err)
	}
	if n := rejected(t, req); n != 0 {
		t.Errorf("results put aside = %d, want 0", n)
	}
	if typed := strings.Join(fm.TypedInto(ownerSession), "|"); strings.Count(typed, "end_marker") != 1 {
		t.Errorf("typed = %q, want one request for the check word", typed)
	}
	if n, ok := a.Board.Get(42); ok {
		t.Errorf("the owner was called for it: %+v", n)
	}
}
