package seat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// A program asking the owner to log in gets no keys at all, not even an answer; the stage
// waits as needing attention and goes on once the prompt is gone.
func TestHaltTextStopsAllTyping(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	goFile := filepath.Join(t.TempDir(), "go")
	a := fakeSeat(t, fm, "halt", map[string]string{"SEAT_GO": goFile})
	script, err := filepath.Abs("testdata/fakeseat.sh")
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	loginScript := filepath.Join(t.TempDir(), "fakeseat-login.sh")
	loginBody := strings.Replace(string(body), "Your paid session is in use elsewhere. Take over to move it here", "Press ENTER to login", 1)
	if err := os.WriteFile(loginScript, []byte(loginBody), 0o700); err != nil {
		t.Fatal(err)
	}
	base := a.Profiles
	a.Profiles = func(ctx context.Context) map[string]Profile {
		ps := base(ctx)
		p := ps["fake"]
		p.Command = []string{"/bin/sh", loginScript}
		p.HaltTexts = []string{"Press ENTER to login"}
		ps["fake"] = p
		return ps
	}
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the halt notice", func() bool {
		select {
		case o := <-ch:
			scr, _ := fm.Capture(context.Background(), name, 0)
			t.Fatalf("Run ended early: %v; typed %q; screen %q", o.err, fm.TypedInto(name), scr)
		default:
		}
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatQuestion && strings.Contains(n.Message, "Press ENTER to login")
	})
	time.Sleep(50 * time.Millisecond)
	if typed := fm.TypedInto(name); len(typed) != 0 {
		t.Fatalf("typed %q into a halted seat", typed)
	}
	if err := a.Answer(context.Background(), 42, req.StageDir, "yes"); err == nil {
		t.Fatal("an answer must not be typed into a halted seat")
	}
	if typed := fm.TypedInto(name); len(typed) != 0 {
		t.Fatalf("typed %q into a halted seat", typed)
	}
	if err := os.WriteFile(goFile, nil, 0o600); err != nil { // the owner deals with it
		t.Fatal(err)
	}
	o := get(t, ch)
	if o.err != nil || !strings.Contains(o.res.Final, "did it") {
		t.Fatalf("after the halt: %s %v", o.res.Final, o.err)
	}
}

// The in-use-elsewhere screen ends the stage at once with ErrSeatInUse and no
// SeatQuestion notice, instead of waiting for the owner.
func TestSeatInUseEndsTheStageAtOnce(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	goal := filepath.Join(t.TempDir(), "go")
	a := fakeSeat(t, fm, "halt", map[string]string{"SEAT_GO": goal})
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	var o outcome
	select {
	case o = <-ch:
	case <-time.After(2 * time.Second):
		screen, _ := fm.Capture(context.Background(), name, 0)
		t.Fatalf("the in-use screen did not end the stage at once; screen %q", screen)
	}
	var re *runner.Error
	if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("err = %v, want ErrSeatInUse", o.err)
	}
	if !o.res.Incomplete || o.res.ErrClass != runner.ErrSeatInUse {
		t.Fatalf("result = %+v, want incomplete ErrSeatInUse", o.res)
	}
	if n, ok := a.Board.Get(42); ok && n.Kind == runner.SeatQuestion {
		t.Fatalf("in-use screen raised SeatQuestion %q", n.Message)
	}
	if ok, _ := fm.Has(context.Background(), name); ok {
		t.Fatal("the in-use screen must kill the session")
	}
}
