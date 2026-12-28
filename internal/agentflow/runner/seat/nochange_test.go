package seat

import (
	"context"
	"os"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
)

// marked is a task folder that counts as changed once a file exists.
type marked struct{ file string }

func (m marked) unchanged(context.Context) bool {
	_, err := os.Stat(m.file)
	return err != nil
}

// A seat wrote its file into the folder its terminal starts in and reported done. The try failed for "changed no
// files", and the next seat began again.
func TestASeatThatChangedNothingIsAskedOnce(t *testing.T) {
	a, fm, queue := queueSeat(t, "astray")
	req := queueReq(t, "worker")
	req.Unchanged = marked{queue + ".moved"}.unchanged
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil || !strings.Contains(o.res.Final, "put in the right folder") {
		t.Fatalf("result %q, %v", o.res.Final, o.err)
	}
	if n := strings.Count(strings.Join(fm.TypedInto(ownerSession), "|"), "sees no changed file in "+req.Workdir); n != 1 {
		t.Fatalf("asked %d times, want once", n)
	}
}

// A seat that says why nothing was needed is not asked, and neither is one that was asked before.
func TestAReasonForNoChangeIsTaken(t *testing.T) {
	a, req := &Adapter{}, queueReq(t, "worker")
	req.Unchanged = marked{"/nowhere"}.unchanged
	rep := reportOf(t, `{"status":"done","summary":"looked"}`)
	if !a.nothingChanged(context.Background(), req, queueState{}, rep) {
		t.Fatal("no change and no reason: the seat must be asked")
	}
	if a.nothingChanged(context.Background(), req, queueState{ChangeAsked: true}, rep) {
		t.Fatal("asked twice")
	}
	if a.nothingChanged(context.Background(), req, queueState{}, reportOf(t, `{"status":"done","no_changes_reason":"a.go has it"}`)) {
		t.Fatal("asked although it gave the reason")
	}
}

func reportOf(t *testing.T, text string) seatkit.Report {
	t.Helper()
	rep, err := seatkit.ParseReport([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return rep
}
