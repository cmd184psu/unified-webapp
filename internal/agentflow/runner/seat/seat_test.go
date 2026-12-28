package seat

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"reflect"
)

// setField sets an exported field by name when it exists, so tests stay compilable against
// older builds that lack the field.
func setField(v interface{}, name string, val interface{}) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Ptr {
		rv = rv.Elem()
	}
	f := rv.FieldByName(name)
	if !f.IsValid() || !f.CanSet() {
		return
	}
	f.Set(reflect.ValueOf(val))
}

func fakeSeat(t *testing.T, fm *mux.Fake, mode string, env map[string]string) *Adapter {
	t.Helper()
	script, err := filepath.Abs("testdata/fakeseat.sh")
	if err != nil {
		t.Fatal(err)
	}
	e := map[string]string{"SEAT_MODE": mode}
	for k, v := range env {
		e[k] = v
	}
	return &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"fake": {Command: []string{"/bin/sh", script}, StartupWait: Duration(2 * time.Second), ReadyText: "fake seat ready", Env: e,
				HaltTexts: []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
	}
}

func seatReq(t *testing.T, role string) runner.Request {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(p, []byte("Add a feature."), 0o600); err != nil {
		t.Fatal(err)
	}
	return runner.Request{Role: role, Model: "fake", Backend: runner.Backend{Name: "fb", APIType: APIType},
		Workdir: t.TempDir(), StageDir: dir, PromptPath: p,
		Job: runner.Job{Project: "demo.app", Effort: 3, Task: "T001", Stage: 42}}
}

type outcome struct {
	res runner.Result
	err error
}

func runAsync(a *Adapter, ctx context.Context, req runner.Request) chan outcome {
	ch := make(chan outcome, 1)
	go func() {
		res, err := a.Run(ctx, req)
		ch <- outcome{res, err}
	}()
	return ch
}

func get(t *testing.T, ch chan outcome) outcome {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	return outcome{}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSeatInUseRestDurationPrecedence(t *testing.T) {
	ctx := context.Background()
	if got := (&Adapter{}).seatInUseRestDuration(ctx); got != 10*time.Minute {
		t.Fatalf("default seatInUseRestDuration = %v, want 10m", got)
	}
	if got := (&Adapter{SeatInUseRest: 7 * time.Minute}).seatInUseRestDuration(ctx); got != 7*time.Minute {
		t.Fatalf("field seatInUseRestDuration = %v, want 7m", got)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UpdateSettings(ctx, "test", map[string]string{"seat_in_use_rest": "5m"}); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{Store: st, SeatInUseRest: 7 * time.Minute}
	if got := a.seatInUseRestDuration(ctx); got != 5*time.Minute {
		t.Fatalf("store seatInUseRestDuration = %v, want 5m", got)
	}
}

func TestProfileJSONHomeField(t *testing.T) {
	b, err := json.Marshal(Profile{Home: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"home":"shared"`) {
		t.Fatalf("marshaled profile lacks home: %s", b)
	}
	var got Profile
	if err := json.Unmarshal(b, &got); err != nil || got.Home != "shared" {
		t.Fatalf("round-trip home = %q (%v)", got.Home, err)
	}
	empty, err := json.Marshal(Profile{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), `"home"`) {
		t.Fatalf("empty home must be omitted: %s", empty)
	}
}

func TestSessionName(t *testing.T) {
	name := SessionName(runner.Job{Project: "demo.app", Effort: 3, Task: "T001", Stage: 42})
	if name != "af-demo-app-3-T001-42" || !mux.Valid(name) {
		t.Fatalf("name = %q", name)
	}
	if id, ok := StageOf(name); !ok || id != 42 {
		t.Fatalf("StageOf = %d %v", id, ok)
	}
}

func TestDoneSeatFinishesTheStage(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "done", nil)
	req := seatReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil {
		t.Fatalf("Run: %v", o.err)
	}
	w, err := schema.Parse[schema.WorkerOut](json.RawMessage(o.res.Final))
	if err != nil || w.Summary != "did it" || len(w.FilesChanged) != 1 {
		t.Fatalf("final %s: %v", o.res.Final, err)
	}
	name := SessionName(req.Job)
	typed := fm.TypedInto(name)
	if len(typed) != 2 || !strings.Contains(typed[0], filepath.Join(HomeDir(req.StageDir), TaskFile)) || typed[1] != "<Enter>" {
		t.Fatalf("typed %q; want one line naming TASK.md, then Enter", typed)
	}
	task, err := os.ReadFile(filepath.Join(HomeDir(req.StageDir), TaskFile))
	if err != nil || !strings.Contains(string(task), "Add a feature.") || !strings.Contains(string(task), ResultFile) {
		t.Fatalf("TASK.md = %q (%v)", task, err)
	}
	if ok, _ := fm.Has(context.Background(), name); ok {
		t.Error("the session should be ended once the stage has its report")
	}
}

func TestQuestionWaitsForTheOwnersAnswer(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "question", nil)
	req := seatReq(t, "worker")
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the question", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatQuestion && strings.Contains(n.Message, "tabs or spaces?")
	})
	select {
	case o := <-ch:
		t.Fatalf("a question ended the stage: %+v", o)
	default:
	}
	if err := a.Answer(context.Background(), 42, req.StageDir, "tabs"); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if o.err != nil || !strings.Contains(o.res.Final, "used tabs") {
		t.Fatalf("final %s: %v", o.res.Final, o.err)
	}
	if _, ok := a.Board.Get(42); ok {
		t.Error("the question should be cleared")
	}
}

// Timeouts never auto-retry a seat: silence past the budget is a notice, the stage waits.
func TestSilencePastTheBudgetIsANotice(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	req := seatReq(t, "worker")
	req.Budget = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the silence notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatSilent && n.Attach != ""
	})
	select {
	case o := <-ch:
		t.Fatalf("silence ended the stage: %+v", o)
	default:
	}
	cancel()
	var re *runner.Error
	if o := get(t, ch); !errors.As(o.err, &re) || re.Class != runner.ErrDetached {
		t.Fatalf("err = %v, want detached: the session lives on", o.err)
	}
}

// A seat whose screen only changes in its quiet lines (a ticking timer) has gone silent; the
// same seat without quiet lines never looks silent.
func TestQuietLinesLetASpinnerGoSilent(t *testing.T) {
	for _, quiet := range []bool{true, false} {
		fm := &mux.Fake{}
		a := fakeSeat(t, fm, "spinner", nil)
		if quiet {
			base := a.Profiles
			a.Profiles = func(ctx context.Context) map[string]Profile {
				ps := base(ctx)
				p := ps["fake"]
				p.QuietLines = []string{`^working [0-9]+s$`}
				ps["fake"] = p
				return ps
			}
		}
		req := seatReq(t, "worker")
		req.Budget = 100 * time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		ch := runAsync(a, ctx, req)
		if quiet {
			waitFor(t, "the silence notice", func() bool {
				n, ok := a.Board.Get(42)
				return ok && n.Kind == runner.SeatSilent
			})
		} else {
			time.Sleep(600 * time.Millisecond)
			if n, ok := a.Board.Get(42); ok && n.Kind == runner.SeatSilent {
				t.Fatal("without quiet lines a ticking screen is not silent")
			}
		}
		cancel()
		get(t, ch)
		fm.KillAll()
	}
}

func TestStillViewDropsOnlyQuietLines(t *testing.T) {
	p := Profile{QuietLines: []string{`elapsed [0-9:]+`, "("}} // a bad pattern is skipped
	got := stillView(p, "hello\n⠋ elapsed 0:12\nworld")
	if got != "hello\nworld" {
		t.Fatalf("stillView = %q", got)
	}
}

// slowMux is a transport under load: every key press lands at once, but the call returns only after a
// random time (up to max), like a send-keys round trip on a busy machine. The seeded source makes a
// failing run replayable.
type slowMux struct {
	mux.Multiplexer
	mu  sync.Mutex
	rng *rand.Rand
	max time.Duration
}

func (s *slowMux) pause() {
	if s.max <= 0 {
		return
	}
	s.mu.Lock()
	d := time.Duration(s.rng.Int63n(int64(s.max)))
	s.mu.Unlock()
	time.Sleep(d)
}

func (s *slowMux) SendText(ctx context.Context, name, text string) error {
	err := s.Multiplexer.SendText(ctx, name, text)
	s.pause()
	return err
}

func (s *slowMux) SendKeys(ctx context.Context, name string, keys ...string) error {
	err := s.Multiplexer.SendKeys(ctx, name, keys...)
	s.pause()
	return err
}

// adoptAfterRestart is a restart: the first process stops waiting, the session lives on, the next process
// adopts it by name without starting or typing again. The seat answers after a random time (seatDelayMS,
// like a model that is busy) and the transport returns slowly (slow). With recorded set the first process is
// stopped once it has recorded the line as sent, which is when a restart is safe; without it the process
// is stopped the moment the line lands, inside the window before that record is written.
func adoptAfterRestart(t *testing.T, recorded bool, seatDelayMS string, slow, poll time.Duration) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	goFile := filepath.Join(t.TempDir(), "go")
	env := map[string]string{"SEAT_GO": goFile}
	if seatDelayMS != "" {
		env["SEAT_DELAY_MS"] = seatDelayMS
	}
	a := fakeSeat(t, fm, "wait", env)
	if poll > 0 {
		a.Poll = poll
	}
	a.Mux = func(context.Context) (mux.Multiplexer, error) {
		return &slowMux{Multiplexer: fm, rng: rand.New(rand.NewSource(7)), max: slow}, nil
	}
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the line", func() bool { return len(fm.TypedInto(name)) == 2 })
	if recorded {
		waitFor(t, "the line recorded as sent", func() bool {
			st, ok := readState(req.StageDir)
			return ok && st.PromptSent
		})
	}
	cancel()
	var re *runner.Error
	if o := get(t, ch); !errors.As(o.err, &re) || re.Class != runner.ErrDetached {
		t.Fatalf("err = %v, want detached", o.err)
	}
	// The first process may have typed the line more than once while the slow transport and
	// busy seat kept the echo off the screen. Only entries made after this point are the
	// adopted process's.
	typedBefore := len(fm.TypedInto(name))
	b := fakeSeat(t, fm, "wait", env) // the next process
	if poll > 0 {
		b.Poll = poll
	}
	if !b.Alive(context.Background(), 42, req.StageDir) {
		t.Fatal("the next process should see the session")
	}
	ch = runAsync(b, context.Background(), req)
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if o.err != nil || !strings.Contains(o.res.Final, "after the restart") {
		t.Fatalf("adopted: %s %v", o.res.Final, o.err)
	}
	if typed := fm.TypedInto(name); len(typed) != typedBefore {
		t.Fatalf("typed %q: the adopted session must not be started or typed into again", typed)
	}
}

func TestARestartAdoptsTheSession(t *testing.T) { adoptAfterRestart(t, true, "", 0, 0) }

// The same restart with a busy model and a slow transport: what a loaded machine does to the timing. The
// delays are scaled to the test's 5 ms poll (the adapter waits 20 polls for its line to show before it types
// it again; in production a poll is 3 s), so they are tens of milliseconds, not seconds.
func TestARestartAdoptsTheSessionUnderLoad(t *testing.T) {
	adoptAfterRestart(t, true, "40", 30*time.Millisecond, 0)
}

// The same in absolute terms: a model that takes up to 3 s to answer and a transport that takes up to 0.8 s
// to return, with a 250 ms poll (so the adapter waits 5 s for its line to show). A few seconds of test time,
// so it runs only without -short.
func TestARestartAdoptsTheSessionWhenTheModelTakesSeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("takes seconds of wall clock; skipped with -short")
	}
	adoptAfterRestart(t, true, "3000", 800*time.Millisecond, 250*time.Millisecond)
}

func TestProgramExitWithoutReportIsACrash(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "exit", nil)
	_, err := a.Run(context.Background(), seatReq(t, "worker"))
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrCrash {
		t.Fatalf("err = %v, want crash", err)
	}
}

func TestKillEndsTheCallAsCancelled(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	req := seatReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the session", func() bool {
		return a.Alive(context.Background(), 42, req.StageDir) && len(fm.TypedInto(SessionName(req.Job))) == 2
	})
	if err := a.Kill(context.Background(), 42, req.StageDir); err != nil {
		t.Fatal(err)
	}
	cancel()
	o := get(t, ch)
	var re *runner.Error
	if errors.As(o.err, &re) && re.Class == runner.ErrDetached {
		t.Fatalf("a killed seat must not detach: %v", o.err)
	}
}

func TestSweepKillsOnlyThisInstancesOrphans(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	ctx := context.Background()
	mk := func(name, inst, stage string) {
		if err := fm.Create(ctx, mux.Spec{Name: name, Argv: []string{"/bin/sleep", "30"}, Tags: map[string]string{tagInstance: inst, tagStage: stage}}); err != nil {
			t.Fatal(err)
		}
	}
	mk("af-p-1-T1-10", "test-instance", "10") // open stage: kept
	mk("af-p-1-T2-11", "test-instance", "11") // closed stage: killed
	mk("af-p-1-T3-12", "other", "12")         // another agentflow's: kept
	mk("deepseek4", "", "")                   // a person's session: kept
	a := fakeSeat(t, fm, "done", nil)
	killed, err := a.Sweep(ctx, func(id int64) bool { return id == 10 })
	if err != nil {
		t.Fatal(err)
	}
	if len(killed) != 1 || killed[0] != "af-p-1-T2-11" {
		t.Fatalf("killed %v", killed)
	}
	left, _ := fm.List(ctx, "")
	if strings.Join(left, ",") != "af-p-1-T1-10,af-p-1-T3-12,deepseek4" {
		t.Fatalf("left %v", left)
	}
}

func TestReviewerReportBecomesAValidReview(t *testing.T) {
	final, err := finalFor("reviewer", `{"status":"done","verdict":"repair","summary":"bad","issues":[{"description":"nil deref","severity":"critical"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	r, err := schema.Parse[schema.ReviewOut](json.RawMessage(final))
	if err != nil || r.Verdict != "repair" || r.RepairPrompt == "" || r.Issues[0].Severity != "blocker" {
		t.Fatalf("%s: %v", final, err)
	}
}

// The stage home gets a private copy of the login (0600) and links to the big read-only
// files; the login copy goes when the stage is over.
func TestInstallConfigCopiesTheLoginAndLinksTheRest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, ".config", "manicode")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"credentials.json", "device-key.json", "settings.json", "freebuff", "rg", "message-history.json"} {
		if err := os.WriteFile(filepath.Join(cfg, f), []byte("x-"+f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stageHome := filepath.Join(t.TempDir(), "home")
	read, err := installConfig(Freebuff(), stageHome)
	if err != nil {
		t.Fatal(err)
	}
	got := filepath.Join(stageHome, ".config", "manicode")
	for _, f := range []string{"credentials.json", "device-key.json", "settings.json"} {
		fi, err := os.Lstat(filepath.Join(got, f))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v; want a private copy", f, fi, err)
		}
	}
	if fi, err := os.Lstat(filepath.Join(got, "freebuff")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("freebuff should be a link: %v %v", fi, err)
	}
	if _, err := os.Lstat(filepath.Join(got, "message-history.json")); err == nil {
		t.Fatal("message history must not be shared")
	}
	if len(read) != 2 || read[0] != filepath.Join(cfg, "freebuff") || read[1] != filepath.Join(cfg, "rg") {
		t.Fatalf("readable files = %v (tree-sitter.wasm and metadata are absent here)", read)
	}
	removeLogin(Freebuff(), stageHome)
	if _, err := os.Stat(filepath.Join(got, "credentials.json")); err == nil {
		t.Fatal("the login copy should be gone")
	}
	p := Freebuff()
	p.ConfigDir = "/etc"
	if _, err := installConfig(p, stageHome); err == nil {
		t.Fatal("a config dir outside the home directory must be refused")
	}
}

// A line the program dropped while it was still drawing is typed again.
func TestADroppedLineIsTypedAgain(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "deafonce", nil)
	req := seatReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if o.err != nil {
		t.Fatalf("Run: %v", o.err)
	}
	if typed := fm.TypedInto(SessionName(req.Job)); len(typed) != 4 {
		t.Fatalf("typed %q; want the line and Enter twice", typed)
	}
}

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

// While the in-use screen shows, the adapter types nothing and presses no key.
func TestSeatInUseNeverTakesOver(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	goal := filepath.Join(t.TempDir(), "go")
	a := fakeSeat(t, fm, "halt", map[string]string{"SEAT_GO": goal})
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	select {
	case o := <-ch:
		var re *runner.Error
		if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
			t.Fatalf("err = %v, want ErrSeatInUse", o.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the in-use screen did not end the stage at once")
	}
	if typed := fm.TypedInto(name); len(typed) != 0 {
		t.Fatalf("typed %q into a seat showing the in-use screen", typed)
	}
}

// The in-use screen records the rest with the seat login, skips the session
// while resting, and a normal start clears both the persistent and memory rest.
func TestSeatInUseRecordsRestAndLogin(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	st, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, ".config", "seatcfg")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "credentials.json"), []byte(`{"default":{"email":"seat@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	goal := filepath.Join(t.TempDir(), "go")
	a := fakeSeat(t, fm, "halt", map[string]string{"SEAT_GO": goal})
	a.Store = st
	a.Clock = func() time.Time { return now }
	withLogin := func(mode string) func(context.Context) map[string]Profile {
		return func(ctx context.Context) map[string]Profile {
			ps := fakeSeat(t, fm, mode, nil).Profiles(ctx)
			p := ps["fake"]
			p.ConfigDir, p.CopyFiles = "~/.config/seatcfg", []string{"credentials.json"}
			ps["fake"] = p
			return ps
		}
	}
	a.Profiles = withLogin("halt")
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	o := get(t, runAsync(a, ctx, req))
	var re *runner.Error
	if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("err = %v, want ErrSeatInUse", o.err)
	}
	rests, err := st.SeatRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rests) != 1 || rests[0].Backend != "fb" || rests[0].Model != "fake" ||
		rests[0].Reason != "in use: seat@example.com" || rests[0].Until != now.Add(10*time.Minute).UnixMilli() {
		t.Fatalf("seat rests = %+v, want one in-use rest naming the login", rests)
	}
	if _, err := os.Stat(loginCopy(req)); err == nil {
		t.Fatal("the in-use screen must forget the stage login copy")
	}
	short := get(t, runAsync(a, ctx, req))
	if !errors.As(short.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("while resting err = %v, want ErrSeatInUse", short.err)
	}
	if ok, _ := fm.Has(ctx, name); ok {
		t.Fatal("a resting seat must not start a session")
	}
	now = now.Add(11 * time.Minute)
	a.Profiles = withLogin("done")
	o = get(t, runAsync(a, ctx, req))
	if o.err != nil {
		t.Fatalf("after the rest: %v", o.err)
	}
	rests, err = st.SeatRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rests) != 0 {
		t.Fatalf("normal start kept seat rests %+v", rests)
	}
	if _, ok := a.inUseRest(name); ok {
		t.Fatal("normal start kept the in-memory in-use rest")
	}
}

// loginSeat is fakeSeat with a login to copy from a fake home directory.
func loginSeat(t *testing.T, fm *mux.Fake, mode string) *Adapter {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, ".config", "seatcfg")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "credentials.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := fakeSeat(t, fm, mode, nil)
	base := a.Profiles
	a.Profiles = func(ctx context.Context) map[string]Profile {
		ps := base(ctx)
		p := ps["fake"]
		p.ConfigDir, p.CopyFiles = "~/.config/seatcfg", []string{"credentials.json"}
		ps["fake"] = p
		return ps
	}
	return a
}

func loginCopy(req runner.Request) string {
	return filepath.Join(HomeDir(req.StageDir), ".config", "seatcfg", "credentials.json")
}

// Found on dev: a cancelled or stopped stage kept its copy of the login.
func TestACancelledSeatDropsItsLoginCopy(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := loginSeat(t, fm, "silent")
	req := seatReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the session", func() bool { return len(fm.TypedInto(SessionName(req.Job))) == 2 })
	if _, err := os.Stat(loginCopy(req)); err != nil {
		t.Fatalf("the running seat needs its login copy: %v", err)
	}
	if err := a.Kill(context.Background(), 42, req.StageDir); err != nil {
		t.Fatal(err)
	}
	cancel()
	get(t, ch)
	if _, err := os.Stat(loginCopy(req)); err == nil {
		t.Fatal("a cancelled stage must not keep the login copy")
	}
}

// An interactive seat that shows no screen or report change for the idle window is reported blocked.
func TestSeatBlockedOnIdle(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	setField(a, "IdleTimeout", 30*time.Millisecond)
	req := seatReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the blocked notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == "seat_blocked"
	})
	select {
	case o := <-ch:
		t.Fatalf("blocked ended the stage: %+v", o)
	default:
	}
	cancel()
	get(t, ch)
}

// A screen matching a profile blocked_texts entry raises a SeatBlocked notice at once.
func TestSeatBlockedOnBlockedText(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	base := a.Profiles
	a.Profiles = func(ctx context.Context) map[string]Profile {
		ps := base(ctx)
		p := ps["fake"]
		setField(&p, "BlockedTexts", []string{"fake seat ready"})
		ps["fake"] = p
		return ps
	}
	req := seatReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the blocked notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == "seat_blocked"
	})
	select {
	case o := <-ch:
		t.Fatalf("blocked ended the stage: %+v", o)
	default:
	}
	cancel()
	get(t, ch)
}

// A detached seat keeps its login (the next process adopts it); sweeping its session once the
// stage is closed removes the copy.
func TestADetachedSeatKeepsItsLoginUntilSwept(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := loginSeat(t, fm, "silent")
	req := seatReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the session", func() bool { return len(fm.TypedInto(SessionName(req.Job))) == 2 })
	cancel()
	var re *runner.Error
	if o := get(t, ch); !errors.As(o.err, &re) || re.Class != runner.ErrDetached {
		t.Fatalf("err = %v, want detached", o.err)
	}
	if _, err := os.Stat(loginCopy(req)); err != nil {
		t.Fatalf("a detached seat still needs its login: %v", err)
	}
	killed, err := a.Sweep(context.Background(), func(int64) bool { return false })
	if err != nil || len(killed) != 1 {
		t.Fatalf("swept %v %v", killed, err)
	}
	if _, err := os.Stat(loginCopy(req)); err == nil {
		t.Fatal("a swept session's stage must not keep the login copy")
	}
}

// A malformed interactive RESULT file is announced to the seat exactly once.
func TestInteractiveSeatReportsMalformedResultOnce(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the session", func() bool { return len(fm.TypedInto(name)) == 2 })
	home := HomeDir(req.StageDir)
	if err := os.WriteFile(filepath.Join(home, ResultFile), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rejected result", func() bool {
		_, err := os.Stat(filepath.Join(home, ResultFile))
		return err != nil
	})
	time.Sleep(100 * time.Millisecond)
	count := 0
	for _, s := range fm.TypedInto(name) {
		if strings.Contains(s, "could not read RESULT.json") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("parse-error messages = %d, want 1; typed=%v", count, fm.TypedInto(name))
	}
	if err := a.Kill(context.Background(), 42, req.StageDir); err != nil {
		t.Fatal(err)
	}
	_ = get(t, ch)
}

// A wrong-shaped interactive RESULT is answered once, and a second one cancels the stage.
func TestInteractiveSeatCancelsOnSecondWrongShapedResult(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	req := seatReq(t, "reviewer")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the session", func() bool { return len(fm.TypedInto(name)) == 2 })
	home := HomeDir(req.StageDir)
	wrong := []byte(`{"status":"done","summary":"did it"}`)
	if err := os.WriteFile(filepath.Join(home, ResultFile), wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rejected result", func() bool {
		_, err := os.Stat(filepath.Join(home, ResultFile))
		return err != nil
	})
	time.Sleep(100 * time.Millisecond)
	count := 0
	for _, s := range fm.TypedInto(name) {
		if strings.Contains(s, "rejected RESULT.json") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("wrong-shape replies = %d, want 1; typed=%v", count, fm.TypedInto(name))
	}
	if err := os.WriteFile(filepath.Join(home, ResultFile), wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if !errors.Is(o.err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", o.err)
	}
}

// An interactive seat that keeps writing malformed results keeps only the
// newest rejected files (the UNIFIED-22 pile-up), as a queue seat does.
func TestInteractiveSeatCapsRejectedResults(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the session", func() bool { return len(fm.TypedInto(name)) == 2 })
	home := HomeDir(req.StageDir)
	for i := 0; i < 2; i++ {
		if err := os.WriteFile(filepath.Join(home, ResultFile), []byte("{bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the rejected result", func() bool {
			_, err := os.Stat(filepath.Join(home, ResultFile))
			return err != nil
		})
	}
	o := get(t, ch)
	if !errors.Is(o.err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled after the second wrong answer", o.err)
	}
	rejected, _ := filepath.Glob(filepath.Join(home, "RESULT.rejected.*.json"))
	if len(rejected) > rejectedResultsKept {
		t.Fatalf("kept %d rejected results, want at most %d", len(rejected), rejectedResultsKept)
	}
}

// eventList collects events from the seat's goroutine for a test goroutine that polls it.
type eventList struct {
	mu   sync.Mutex
	list []string
}

func (l *eventList) add(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.list = append(l.list, s)
}

func (l *eventList) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.list...)
}

func TestAStoredProfileWithoutEndedTextsStillRecognisesAnEndedSession(t *testing.T) {
	stored := Profile{TmuxSession: "s", ResetCommand: "/new", ReadyText: "Enter a coding task"}
	if got := endedCount(stored, "Error\nYour free session ended, so the agent stopped here.\nEnter a coding task\n"); got != 1 {
		t.Fatalf("endedCount = %d, want 1", got)
	}
}

func TestFreebuffProfileRecognisesAnEndedSession(t *testing.T) {
	if got := endedCount(Freebuff(), "Error\nYour free session ended, so the agent stopped here. Send a message to start a new session and continue.\nEnter a coding task or / for commands\n"); got != 1 {
		t.Fatalf("endedCount = %d, want 1", got)
	}
	// "session ended before this request" is a refusal the session survives, not an ended session:
	// it is answered with a recover message, never a restart.
	if got := endedCount(Freebuff(), "Error\nYour session ended before this request started. Send your message again to start a new one.\n"); got != 0 {
		t.Fatalf("endedCount on the 'before this request' screen = %d, want 0", got)
	}
	if got := endedCount(Freebuff(), "Enter a coding task or / for commands\n"); got != 0 {
		t.Fatalf("endedCount on an ordinary screen = %d, want 0", got)
	}
}

func TestEndedCountIgnoresSourceTextWhileWorkingOrIdle(t *testing.T) {
	prof := Freebuff()
	working := "package x\n// free session ended in the docs\nfunc f(){}\nworking...\nAdd to the current task\n"
	if got := endedCount(prof, working); got != 0 {
		t.Fatalf("working screen with source words: got %d, want 0", got)
	}
	idleSource := "package x\n// free session ended in the docs\nfunc f(){}\nfunc g(){}\nfunc h(){}\nfunc i(){}\nfunc j(){}\nfunc k(){}\nfunc l(){}\nfunc m(){}\nEnter a coding task or / for commands\n"
	if got := endedCount(prof, idleSource); got != 0 {
		t.Fatalf("idle screen with source words: got %d, want 0", got)
	}
	ended := "Error\nYour free session ended, so the agent stopped here. Send a message to start a new session and continue.\nEnter a coding task or / for commands\n"
	if got := endedCount(prof, ended); got != 1 {
		t.Fatalf("ended screen: got %d, want 1", got)
	}
}

// A command run inside a seat that exceeds the limit is stopped with all it started; the
// seat's terminal program and its session stay alive and the seat hears why.
func TestSeatTerminalSurvivesInnerCommand(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	dir := t.TempDir()
	cmdPIDFile := filepath.Join(dir, "cmd.pid")
	childPIDFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "fakeseat.sh")
	body := "#!/bin/sh\n" +
		"echo \"fake seat ready\"\n" +
		"read -r line\n" +
		"echo \"got: $line\"\n" +
		"result=$(printf '%s\\n' \"$line\" | sed -n 's/.*write \\(.*RESULT\\.json\\) as.*/\\1/p')\n" +
		"\"$SHELL\" -c 'echo $$ > " + cmdPIDFile + "; sleep 60 & echo $! > " + childPIDFile + "; wait'\n" +
		"printf '{\"status\":\"done\",\"summary\":\"inner command stopped\"}' > \"$result\"\n" +
		"while true; do sleep 1; done\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	a := fakeSeat(t, fm, "done", nil)
	base := a.Profiles
	a.Profiles = func(ctx context.Context) map[string]Profile {
		ps := base(ctx)
		p := ps["fake"]
		p.Command = []string{"/bin/sh", script}
		ps["fake"] = p
		return ps
	}
	eng := &engine.Engine{}
	a.Engine = eng
	req := seatReq(t, "worker")
	name := SessionName(req.Job)
	ch := runAsync(a, context.Background(), req)
	var tracked []engine.TrackedCommand
	waitFor(t, "the inner command tracked", func() bool {
		tracked = eng.TrackedCommands()
		return len(tracked) == 1
	})
	cmdPID := waitForPIDFile(t, cmdPIDFile)
	childPID := waitForPIDFile(t, childPIDFile)
	if tracked[0].PID != cmdPID || tracked[0].Kind != "seat" || tracked[0].Role != "worker" || tracked[0].Cancel == nil {
		t.Fatalf("tracked = %+v, want the inner command %d with its own cancel", tracked[0], cmdPID)
	}
	stopped := engine.MemoryStopped{Amount: 2, Limit: 1}
	tracked[0].Cancel(stopped)
	waitForDead(t, cmdPID)
	waitForDead(t, childPID)
	if ok, _ := fm.Has(context.Background(), name); !ok {
		t.Fatal("stopping the inner command ended the seat session")
	}
	if dead, _ := fm.Dead(context.Background(), name); dead {
		t.Fatal("stopping the inner command ended the seat's terminal program")
	}
	waitFor(t, "the stop reason on the seat screen", func() bool {
		screen, _ := fm.Capture(context.Background(), name, 0)
		return strings.Contains(screen, stopped.Error())
	})
	o := get(t, ch)
	if o.err != nil || !strings.Contains(o.res.Final, "inner command stopped") {
		t.Fatalf("after the stop: final %q err %v", o.res.Final, o.err)
	}
}

// A command recorded in the seat's command folder is registered with the engine within two
// seconds, not left unwatched until the next screen poll.
func TestSeatCommandTrackedWithinTwoSeconds(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	a := fakeSeat(t, fm, "silent", nil)
	a.Engine = &engine.Engine{}
	// Slower than the 2s bound, so a screen poll in the wait loop cannot pass this test.
	a.Poll = 5 * time.Second
	events := &eventList{}
	req := seatReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	// A seat screen event means the wait loop finished a pass, so any command poll it makes
	// per pass has already run; the next one is a whole a.Poll away.
	waitFor(t, "the first seat screen", func() bool { return slices.Contains(events.snapshot(), "seat.screen") })
	cmdsDir := filepath.Join(HomeDir(req.StageDir), seatCommandsDir)
	pid := 812345
	start := time.Now()
	if err := os.WriteFile(filepath.Join(cmdsDir, strconv.Itoa(pid)+".cmd"), []byte("grow-memory"), 0o600); err != nil {
		t.Fatal(err)
	}
	var tracked engine.TrackedCommand
	waitFor(t, "the seat command tracked", func() bool {
		for _, c := range a.Engine.TrackedCommands() {
			if c.PID == pid {
				tracked = c
				return true
			}
		}
		return false
	})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("seat command tracked after %v, want within 2s", elapsed)
	}
	if tracked.Kind != "seat" || tracked.Role != "worker" || tracked.Command != "grow-memory" || tracked.Cancel == nil {
		t.Fatalf("tracked = %+v, want the seat command with its own cancel", tracked)
	}
	cancel()
	get(t, ch)
	if left := a.Engine.TrackedCommands(); len(left) != 0 {
		t.Fatalf("tracked commands after the stage ended = %+v, want none", left)
	}
}

// waitForPIDFile reads a PID the test script wrote, waiting for the file and a valid value.
func waitForPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no PID written to %s", path)
	return 0
}

// waitForDead waits until the process has ended.
func waitForDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d is still alive", pid)
}

// writeSeatScript writes a fake seat script for a test and returns its path.
func writeSeatScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "grokseat.sh")
	if err := os.WriteFile(p, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// grokSeat is an adapter with one Grok profile that runs script, recording home rest calls.
func grokSeat(t *testing.T, fm *mux.Fake, prof Profile, a *Adapter) *Adapter {
	t.Helper()
	if a == nil {
		a = &Adapter{}
	}
	a.Mux = func(context.Context) (mux.Multiplexer, error) { return fm, nil }
	a.Profiles = func(context.Context) map[string]Profile { return map[string]Profile{"grok": prof} }
	a.Instance = "test-instance"
	a.Board = &runner.SeatBoard{}
	a.Poll = 5 * time.Millisecond
	return a
}

func TestGrokProfileIsSelectable(t *testing.T) {
	prof, err := (&Adapter{}).profile(context.Background(), "grok")
	if err != nil {
		t.Fatalf("profile grok: %v", err)
	}
	if len(prof.Command) == 0 || prof.Command[0] != "grok" {
		t.Fatalf("Command = %v, want grok", prof.Command)
	}
	if prof.ConfigDir != "~/.grok" {
		t.Fatalf("ConfigDir = %q, want ~/.grok", prof.ConfigDir)
	}
	if len(prof.CopyFiles) == 0 || len(prof.LinkFiles) == 0 {
		t.Fatalf("CopyFiles = %v, LinkFiles = %v; want login copy and binary link", prof.CopyFiles, prof.LinkFiles)
	}
	if prof.ResetCommand != "/new" || prof.ModelCommand != "/model" {
		t.Fatalf("ResetCommand = %q, ModelCommand = %q; want /new and /model", prof.ResetCommand, prof.ModelCommand)
	}
	if len(prof.HaltTexts) != 0 {
		t.Fatalf("HaltTexts = %v; one sign-in runs two sessions", prof.HaltTexts)
	}
	got := Grok()
	if got.OutOfUsageText != "" || got.BackAgainText != "" {
		t.Fatalf("out-of-usage = %q, back-again = %q; want both empty by default", got.OutOfUsageText, got.BackAgainText)
	}
	b, err := json.Marshal(Profile{OutOfUsageText: "x", BackAgainText: "y"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"out_of_usage_text":"x"`) || !strings.Contains(string(b), `"back_again_text":"y"`) {
		t.Fatalf("profile JSON = %s; want out_of_usage_text and back_again_text", b)
	}
}

func TestGrokOutOfUsageRestsAndClears(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	goOut := filepath.Join(t.TempDir(), "go-out")
	goAgain := filepath.Join(t.TempDir(), "go-again")
	script := writeSeatScript(t, `#!/bin/sh
echo "grok ready"
read -r line
echo "got: $line"
while [ ! -f "$SEAT_GO" ]; do sleep 0.01; done
echo "You are out of usage for now"
while [ ! -f "$SEAT_GO2" ]; do sleep 0.01; done
printf '\f'
echo "You have usage again"
while true; do sleep 1; done
`)
	prof := Profile{
		Command:        []string{"/bin/sh", script},
		StartupWait:    Duration(2 * time.Second),
		ReadyText:      "grok ready",
		SubmitKeys:     []string{"Enter"},
		Home:           "shared",
		OutOfUsageText: "out of usage",
		BackAgainText:  "usage again",
		Env:            map[string]string{"SEAT_GO": goOut, "SEAT_GO2": goAgain},
	}
	type restCall struct {
		home, reason string
		until        time.Time
	}
	restCh := make(chan restCall, 4)
	clearCh := make(chan string, 4)
	a := grokSeat(t, fm, prof, nil)
	a.RestHome = func(_ context.Context, home, reason string, until time.Time) error {
		restCh <- restCall{home, reason, until}
		return nil
	}
	a.ClearHomeRest = func(_ context.Context, home string) error {
		clearCh <- home
		return nil
	}
	req := seatReq(t, "worker")
	req.Model = "grok"
	req.Backend.Name = "grok"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	if err := os.WriteFile(goOut, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-restCh:
		if r.home != "shared" || r.reason != "out of usage" {
			t.Fatalf("rest = %+v, want home shared and reason out of usage", r)
		}
		if !r.until.After(time.Now().AddDate(50, 0, 0)) {
			t.Fatalf("out-of-usage rest until %s; want far in the future", r.until)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("out-of-usage screen did not rest the home")
	}
	if err := os.WriteFile(goAgain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case home := <-clearCh:
		if home != "shared" {
			t.Fatalf("cleared home = %q, want shared", home)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("back-again screen did not clear the home rest")
	}
	cancel()
	get(t, ch)
}

func TestGrokFailureRestsHome30m(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	script := writeSeatScript(t, `#!/bin/sh
echo "grok ready"
read -r line
echo "got: $line"
echo "session closing"
exit 3
`)
	prof := Profile{
		Command:     []string{"/bin/sh", script},
		StartupWait: Duration(2 * time.Second),
		ReadyText:   "grok ready",
		SubmitKeys:  []string{"Enter"},
		Home:        "home-1",
	}
	now := time.Unix(1700000000, 0).UTC()
	type restCall struct {
		home, reason string
		until        time.Time
	}
	restCh := make(chan restCall, 4)
	a := grokSeat(t, fm, prof, nil)
	a.Clock = func() time.Time { return now }
	a.RestHome = func(_ context.Context, home, reason string, until time.Time) error {
		restCh <- restCall{home, reason, until}
		return nil
	}
	req := seatReq(t, "worker")
	req.Model = "grok"
	req.Backend.Name = "grok"
	get(t, runAsync(a, context.Background(), req))
	select {
	case r := <-restCh:
		if r.home != "home-1" || r.reason != "failed" || !r.until.Equal(now.Add(30*time.Minute)) {
			t.Fatalf("rest = %+v, want home-1, reason failed, until %s", r, now.Add(30*time.Minute))
		}
	default:
		t.Fatal("a Grok seat ending without a result did not rest the home")
	}
	screen, err := os.ReadFile(filepath.Join(req.StageDir, "seat-screen.txt"))
	if err != nil || !strings.Contains(string(screen), "session closing") {
		t.Fatalf("seat-screen.txt = %q (%v); want the last screen", screen, err)
	}
}
