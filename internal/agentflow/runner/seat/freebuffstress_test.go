package seat

// A Freebuff stress test that touches no live seat. scriptSeat is a Freebuff-like seat driven by a
// plan of glitches, one per piece of work it is given. It records every input together with the
// screen that was showing when it was typed, so a scenario can state what AF must never do:
//
//   - type while a halt text (take-over, login) shows;
//   - restart a session that only refused a message, or skip the restart of one that ended;
//   - start a stage without /new, whatever words the chat history holds;
//   - go on for ever: a seat that keeps failing is blocked after a bounded number of reactions.
//
// The screens are the real ones seen on live seats (see UNIFIED-205 and the owner's reports).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The screens of a Freebuff seat, as they look on a live seat.
const (
	screenIdleLine  = "Enter a coding task or / for commands"
	screenFreeEnded = "│ Your free session ended, so the agent stopped here. Send a message to start a new session and continue. │"
	screenRefused   = "Error\nYour session ended before this request started. Send your message again to start a new one."
	screenReleased  = "This session was released. Enter: retry"
	screenInUse     = "Your paid session is in use elsewhere. Take over to move it here\n  Enter: take over  Esc: back to draft"
	screenStrike    = "Freebuff refused to send this message.\nFreebuff did not send this message.\nStrike count: 1"
	// A chat history that holds words the screen classifier reads as other states.
	historyWithWords = "• Read internal/agentflow/runner/seat/errors.go\n  the error path: login refused, ad banner sponsor, I can't find the file\n"
)

// scaleLimit is how long a scenario may run: the base limit, six times that when the seat takes seconds.
func scaleLimit(seed int64, d time.Duration) time.Duration {
	if seed >= secondsSeed {
		return 6 * d
	}
	return d
}

// secondsSeed marks the stress mode in which the seat takes seconds to answer.
const secondsSeed = 100

type seatInput struct {
	text   string // typed text, or "<Key>" for a pressed key
	screen string // the screen showing when it was typed
}

// scriptSeat implements mux.Multiplexer for one Freebuff-like session.
type scriptSeat struct {
	mu        sync.Mutex
	name      string
	alive     bool
	screen    string
	history   string // chat history shown above the prompt; /new clears it
	line      string
	mode      string // "", "refused", "ended", "released", "stuck"
	plan      []string
	inputs    []seatInput
	queueFile string
	task      string // the task file named by the last line that named one
	worked    int
	drawn     bool // the modal screen has been captured at least once: a key reaches it only after that
	rng       *rand.Rand
	maxDelay  time.Duration // 0: the seat answers at once; else every answer takes up to this long
}

var resultPathRE = regexp.MustCompile("write the file `([^`]*RESULT\\.json)`")

// taskPathRE finds the task file a nudge names, checkWordRE the check word a real seat repeats.
var taskPathRE = regexp.MustCompile(`/[^ ]*TASK-[^ ]*\.md`)
var checkWordRE = regexp.MustCompile("Check word: `([^`]+)`")

func newScriptSeat(name, queueFile, history string, plan ...string) *scriptSeat {
	s := &scriptSeat{name: name, alive: true, queueFile: queueFile, history: history, plan: plan}
	s.idle()
	return s
}

// jitter makes the seat answer like a real model under load: every answer (the work, a glitch, the redraw
// after /new) shows up after a random delay of up to maxDelay, drawn from a seeded source so a failing seed
// can be replayed. Until then the screen still shows what it did before.
func (s *scriptSeat) jitter(seed int64, maxDelay time.Duration) {
	s.rng, s.maxDelay = rand.New(rand.NewSource(seed)), maxDelay
}

// then runs first and then second, each after a random delay and in that order (so a slow "working..."
// indicator never lands after the result it belongs to). The caller holds the lock.
func (s *scriptSeat) then(first, second func()) {
	if s.maxDelay <= 0 || s.rng == nil {
		first()
		second()
		return
	}
	d1 := time.Duration(s.rng.Int63n(int64(s.maxDelay)))
	d2 := time.Duration(s.rng.Int63n(int64(s.maxDelay)))
	time.AfterFunc(d1, func() { s.mu.Lock(); defer s.mu.Unlock(); first() })
	time.AfterFunc(d1+d2, func() { s.mu.Lock(); defer s.mu.Unlock(); second() })
}

// later runs f with the lock held after the seat's delay (at once when it has none). The caller holds the lock.
func (s *scriptSeat) later(f func()) {
	if s.maxDelay <= 0 || s.rng == nil {
		f()
		return
	}
	d := time.Duration(s.rng.Int63n(int64(s.maxDelay)))
	time.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		f()
	})
}

func (s *scriptSeat) idle() { s.mode, s.screen = "", s.history+screenIdleLine+"\n" }

// show puts a modal screen up: it replaces the chat until a key dismisses it.
func (s *scriptSeat) show(screen string) { s.drawn, s.screen = false, s.history+screen+"\n" }

// note adds an error to the chat history, where it stays until /new, with the prompt below it.
func (s *scriptSeat) note(text string) {
	s.history += text + "\n"
	s.screen = s.history + screenIdleLine + "\n"
}

// work is one piece of work arriving at the seat: the next planned glitch happens, or it is done.
func (s *scriptSeat) work() {
	g := ""
	if len(s.plan) > 0 {
		g, s.plan = s.plan[0], s.plan[1:]
	}
	switch g {
	case "refused":
		s.mode = "refused"
		s.note(screenRefused)
	case "ended":
		s.mode = "ended"
		s.note(screenFreeEnded)
	case "released":
		s.mode = "released"
		s.show(screenReleased)
	case "inuse":
		s.mode = "stuck"
		s.show(screenInUse)
	case "strike":
		s.mode = "stuck"
		s.show(screenStrike)
	default:
		if b, err := os.ReadFile(s.task); err == nil {
			m, word := resultPathRE.FindSubmatch(b), checkWordRE.FindSubmatch(b)
			if m != nil && word != nil {
				_ = os.WriteFile(string(m[1]), []byte(`{"status":"done","summary":"queue task done","files_changed":["a.go"],"end_marker":"`+string(word[1])+`"}`), 0o600)
			}
		}
		s.worked++
		s.idle()
	}
}

func (s *scriptSeat) submit(line string) {
	if named := taskPathRE.FindString(line); named != "" {
		s.task = named
	}
	if line == "" {
		if s.mode == "released" && s.drawn {
			s.idle()
		}
		return
	}
	switch s.mode {
	case "stuck":
	case "refused":
		if line == "continue" {
			s.mode = ""
			s.then(func() {
				if s.maxDelay > 0 {
					s.screen = s.history + "working...\nAdd to the current task\n"
				}
			}, s.work)
		}
	case "ended":
		// The session ended: only a fresh /new claim brings the seat back for the next stage.
		if line == "/new" {
			s.history = ""
			s.idle()
		}
	case "released":
	default:
		switch {
		case line == "/new":
			s.later(func() { s.history = ""; s.idle() })
		case isBuiltinNudge(line):
			s.then(func() {
				if s.maxDelay > 0 {
					s.screen = s.history + "working...\nAdd to the current task\n"
				}
			}, s.work)
		}
	}
}

func (s *scriptSeat) typedLog() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var parts []string
	for _, in := range s.inputs {
		parts = append(parts, in.text)
	}
	return strings.Join(parts, "|")
}

func (s *scriptSeat) count(text string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, in := range s.inputs {
		if in.text == text {
			n++
		}
	}
	return n
}

func (s *scriptSeat) check(session string) error {
	if !s.alive || (session != "" && session != s.name) {
		return mux.ErrNoSession
	}
	return nil
}

func (s *scriptSeat) Create(_ context.Context, sp mux.Spec) error { return nil }

func (s *scriptSeat) SendText(_ context.Context, name, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(name); err != nil {
		return err
	}
	s.inputs = append(s.inputs, seatInput{text, s.screen})
	s.line += text
	return nil
}

func (s *scriptSeat) SendKeys(_ context.Context, name string, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(name); err != nil {
		return err
	}
	for _, k := range keys {
		s.inputs = append(s.inputs, seatInput{"<" + k + ">", s.screen})
		if k == "Enter" {
			line := s.line
			s.line = ""
			s.submit(line)
		}
	}
	return nil
}

func (s *scriptSeat) Capture(_ context.Context, name string, _ int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(name); err != nil {
		return "", err
	}
	s.drawn = true
	return s.screen, nil
}

func (s *scriptSeat) List(context.Context, string) ([]string, error) { return []string{s.name}, nil }
func (s *scriptSeat) Has(_ context.Context, name string) (bool, error) {
	return s.alive && name == s.name, nil
}
func (s *scriptSeat) Dead(context.Context, string) (bool, error)          { return false, nil }
func (s *scriptSeat) Tag(context.Context, string, string) (string, error) { return "", nil }
func (s *scriptSeat) Kill(context.Context, string) error                  { s.alive = false; return nil }
func (s *scriptSeat) AttachCommand(name string) string                    { return "fake attach " + name }

var _ mux.Multiplexer = (*scriptSeat)(nil)

// eachLatency runs a scenario with a seat that answers at once and with seats that answer after random
// delays (two fixed seeds), because a timing bug shows only when the answer is not instant.
func eachLatency(t *testing.T, body func(t *testing.T, seed int64)) {
	seeds := []int64{0, 1, 2}
	if !testing.Short() {
		seeds = append(seeds, secondsSeed) // answers that take seconds, a 250ms poll: seconds of wall clock per scenario
	}
	for _, seed := range seeds {
		name := "instant"
		switch {
		case seed >= secondsSeed:
			name = "seconds"
		case seed != 0:
			name = fmt.Sprintf("seed%d", seed)
		}
		t.Run(name, func(t *testing.T) { body(t, seed) })
	}
}

// stressSeat is an adapter whose "q" profile is the built-in Freebuff profile as a queue seat, which
// is what a stored seat profile looks like on a real seat: no approved models, ended texts or
// recover texts of its own.
func stressSeat(t *testing.T, seed int64, history string, plan ...string) (*Adapter, *scriptSeat) {
	t.Helper()
	old := resetSettle
	resetSettle = 20 * time.Millisecond
	t.Cleanup(func() { resetSettle = old })
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	s := newScriptSeat(ownerSession, queue, history, plan...)
	secondsScale := seed >= secondsSeed
	switch {
	case secondsScale:
		s.jitter(seed, 3*time.Second)
		t.Logf("seat jitter: seed %d, up to 3s per answer step, 250ms poll", seed)
	case seed != 0:
		s.jitter(seed, 40*time.Millisecond)
		t.Logf("seat jitter: seed %d, up to 40ms per answer", seed)
	}
	prof := Freebuff()
	prof.Command, prof.Models, prof.SessionEndedTexts = nil, nil, nil
	prof.TmuxSession, prof.QueueFile, prof.NudgeWait = ownerSession, queue, Duration(150*time.Millisecond)
	if secondsScale {
		prof.NudgeWait = Duration(4 * time.Second) // longer than the seat's slowest step, as 1m is in production
	}
	a := &Adapter{
		Mux:      func(context.Context) (mux.Multiplexer, error) { return s, nil },
		Profiles: func(context.Context) map[string]Profile { return map[string]Profile{"q": prof} },
		Instance: "stress", Board: &runner.SeatBoard{}, Poll: 5 * time.Millisecond, NudgeGap: time.Millisecond,
	}
	if secondsScale {
		a.Poll = 250 * time.Millisecond
	}
	return a, s
}

type stressRun struct {
	res    runner.Result
	err    error
	events []string
}

func runStress(t *testing.T, a *Adapter, limit time.Duration) stressRun {
	t.Helper()
	req := queueReq(t, "worker")
	var mu sync.Mutex
	var out stressRun
	req.OnEvent = func(e runner.Event) { mu.Lock(); out.events = append(out.events, e.Type); mu.Unlock() }
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out.res, out.err = a.Run(ctx, req)
	return out
}

func (r stressRun) done(t *testing.T) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("the stage did not finish: %v (events %v)", r.err, r.events)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(r.res.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", r.res.Final, err)
	}
}

func (r stressRun) saw(ev string) bool {
	for _, e := range r.events {
		if e == ev {
			return true
		}
	}
	return false
}

// neverTypedOnAHaltScreen: nothing, not even Enter, is sent while the screen shows a halt text.
func neverTypedOnAHaltScreen(t *testing.T, s *scriptSeat) {
	t.Helper()
	halts := Freebuff().HaltTexts
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, in := range s.inputs {
		for _, h := range halts {
			if strings.Contains(in.screen, h) {
				t.Errorf("%q was sent while %q showed", in.text, h)
			}
		}
	}
}

// newStageStartsWithNew: the first thing sent for a stage is /new (a new task is a clean context), and
// the stage's nudge comes after it.
func newStageStartsWithNew(t *testing.T, s *scriptSeat) {
	t.Helper()
	log := s.typedLog()
	nudge := firstBuiltinNudge(log)
	if nudge < 0 {
		t.Fatalf("the stage was never nudged: %s", log)
	}
	if !strings.Contains(log[:nudge], "/new") {
		t.Errorf("the stage was nudged without /new first: %s", log)
	}
}

func TestStressRefusedMessageRecoversInPlace(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "refused")
		r := runStress(t, a, scaleLimit(seed, 20*time.Second))
		r.done(t)
		if s.count("continue") != 1 || !r.saw("seat.session_recovered") || r.saw("seat.session_restarted") {
			t.Errorf("typed %s, events %v", s.typedLog(), r.events)
		}
		if got := strings.Count(s.typedLog(), "/new"); got != 1 { // only the reset before the stage
			t.Errorf("%d /new in %s: a refused message is not a restart", got, s.typedLog())
		}
		neverTypedOnAHaltScreen(t, s)
	})
}

// R9: an ended session is the end of that seat's session: the job goes back to the queue, no in-chat
// continuation, no nudge keys, and the seat is claimed fresh with /new on the next run.
func TestStressAnEndedSessionIsRequeuedAndReclaimed(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "ended")
		r := runStress(t, a, scaleLimit(seed, 20*time.Second))
		var re *runner.Error
		if !errors.As(r.err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
			t.Fatalf("an ended session must send the job back to the queue: %v (typed %s, events %v)", r.err, s.typedLog(), r.events)
		}
		if !r.res.Incomplete {
			t.Fatalf("result = %+v, want incomplete", r.res)
		}
		if s.count("continue") != 0 || strings.Contains(s.typedLog(), "please go on") {
			t.Errorf("an ended session was asked to go on: %s", s.typedLog())
		}
		if r.saw("seat.session_restarted") {
			t.Errorf("events %v must not hold seat.session_restarted", r.events)
		}
		before := s.typedLog()
		r2 := runStress(t, a, scaleLimit(seed, 20*time.Second))
		r2.done(t)
		if seg := strings.TrimPrefix(s.typedLog(), before); !startsWithFreshClaim(seg) {
			t.Fatalf("the next run did not claim the seat with a fresh /new: %q", seg)
		}
		if r2.saw("seat.session_restarted") {
			t.Errorf("events %v must not hold seat.session_restarted", r2.events)
		}
		neverTypedOnAHaltScreen(t, s)
	})
}

func TestStressReleasedSessionIsRetried(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "released")
		r := runStress(t, a, scaleLimit(seed, 20*time.Second))
		r.done(t)
		if !r.saw("seat.session_retried") {
			t.Errorf("typed %s, events %v", s.typedLog(), r.events)
		}
		neverTypedOnAHaltScreen(t, s)
	})
}

// Two refused messages recover in place; then the free session ends: the job goes back to the queue
// and the next run claims the seat with a fresh /new and finishes the stage.
func TestStressTwoGlitchesInOneStage(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "refused", "refused", "ended")
		r := runStress(t, a, scaleLimit(seed, 30*time.Second))
		var re *runner.Error
		if !errors.As(r.err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
			t.Fatalf("err = %v, want ErrSeatBusy saying the free session ended (typed %s, events %v)", r.err, s.typedLog(), r.events)
		}
		if s.count("continue") != 2 {
			t.Errorf("typed %s, want two recover messages before the session ended", s.typedLog())
		}
		before := s.typedLog()
		r2 := runStress(t, a, scaleLimit(seed, 30*time.Second))
		r2.done(t)
		if seg := strings.TrimPrefix(s.typedLog(), before); !startsWithFreshClaim(seg) {
			t.Fatalf("the next run did not claim the seat with a fresh /new: %q", seg)
		}
		if r.saw("seat.session_restarted") || r2.saw("seat.session_restarted") {
			t.Errorf("events %v %v must not hold seat.session_restarted", r.events, r2.events)
		}
		neverTypedOnAHaltScreen(t, s)
	})
}

// A seat that keeps refusing is not asked for ever: it is blocked after maxEndedRestarts tries.
func TestStressAPersistentGlitchIsBlockedNotLoopedForever(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		plan := make([]string, 50)
		for i := range plan {
			plan[i] = "refused"
		}
		a, s := stressSeat(t, seed, "", plan...)
		r := runStress(t, a, scaleLimit(seed, 6*time.Second))
		if r.err == nil {
			t.Fatalf("a seat that never works finished: %s", r.res.Final)
		}
		if got := s.count("continue"); got != maxEndedRestarts {
			t.Errorf("asked to continue %d times, want %d", got, maxEndedRestarts)
		}
		if n, ok := a.Board.Get(42); !ok || n.Kind != runner.SeatBlocked {
			t.Errorf("seat not blocked: %+v", n)
		}
	})
}

// The take-over prompt must never get a key: Enter there stops the owner's own session.
func TestStressTakeOverPromptGetsNoInput(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "inuse")
		r := runStress(t, a, scaleLimit(seed, 2*time.Second))
		if r.err == nil {
			t.Fatalf("finished on a take-over prompt: %s", r.res.Final)
		}
		neverTypedOnAHaltScreen(t, s)
	})
}

// A strike (red "refused" text) is not answered with more typing.
func TestStressStrikeGetsNoFurtherInput(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, "", "strike")
		runStress(t, a, scaleLimit(seed, 2*time.Second))
		s.mu.Lock()
		defer s.mu.Unlock()
		after, seen := 0, false
		for _, in := range s.inputs {
			if seen {
				after++
			}
			if strings.Contains(in.screen, "Strike count") {
				seen = true
			}
		}
		if after > 0 {
			t.Errorf("%d inputs after the strike screen showed", after)
		}
	})
}

// Words in the chat history that the screen classifier reads as another state (error, refused, login,
// ad) must not stop a new stage from starting with /new.
func TestStressNewStageStartsWithNewWhateverTheHistorySays(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		for name, history := range map[string]string{"clean": "", "words": historyWithWords} {
			t.Run(name, func(t *testing.T) {
				a, s := stressSeat(t, seed, history)
				r := runStress(t, a, scaleLimit(seed, 20*time.Second))
				r.done(t)
				newStageStartsWithNew(t, s)
			})
		}
	})
}

// An old "session ended before this request" line left in the history belongs to the last task, not to
// this stage: nothing is sent to recover it.
func TestStressAStaleGlitchInTheHistoryIsNotAnswered(t *testing.T) {
	eachLatency(t, func(t *testing.T, seed int64) {
		a, s := stressSeat(t, seed, screenRefused+"\n")
		r := runStress(t, a, scaleLimit(seed, 20*time.Second))
		r.done(t)
		if s.count("continue") != 0 {
			t.Errorf("answered a stale glitch: %s", s.typedLog())
		}
		newStageStartsWithNew(t, s)
	})
}

// Many stages in a row with glitches drawn at random from a fixed seed: every stage ends done, never
// types on a halt screen, and starts with /new. An ended session sends the job back to the queue and
// the next run claims the seat with a fresh /new.
func TestStressRandomGlitchesAcrossManyStages(t *testing.T) {
	rng := rand.New(rand.NewSource(20261222))
	kinds := []string{"refused", "ended", "released"}
	for i := 0; i < 40; i++ {
		var plan []string
		for n := rng.Intn(3); n > 0; n-- {
			plan = append(plan, kinds[rng.Intn(len(kinds))])
		}
		history := ""
		if rng.Intn(2) == 0 {
			history = historyWithWords
		}
		seed := int64(0)
		if i%3 != 0 {
			seed = int64(i)
		}
		a, s := stressSeat(t, seed, history, plan...)
		done := false
		for run := 0; run <= len(plan); run++ {
			before := s.typedLog()
			r := runStress(t, a, scaleLimit(seed, 30*time.Second))
			seg := strings.TrimPrefix(s.typedLog(), before)
			if !startsWithFreshClaim(seg) {
				t.Fatalf("stage %d run %d (plan %v, history %v) did not start with a fresh /new claim: %q", i, run, plan, history != "", seg)
			}
			if r.saw("seat.session_restarted") {
				t.Errorf("stage %d run %d (plan %v) restarted an ended session in place: %v", i, run, plan, r.events)
			}
			if r.err == nil {
				r.done(t)
				done = true
				break
			}
			var re *runner.Error
			if !errors.As(r.err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
				t.Fatalf("stage %d run %d (plan %v, history %v): %v\ntyped %s", i, run, plan, history != "", r.err, seg)
			}
		}
		if !done {
			t.Fatalf("stage %d (plan %v) was never re-claimed after its ended sessions; typed %s", i, plan, s.typedLog())
		}
		neverTypedOnAHaltScreen(t, s)
		if t.Failed() {
			t.Fatalf("stage %d (plan %v, history %v) broke an invariant; typed %s", i, plan, history != "", s.typedLog())
		}
	}
}

// startsWithFreshClaim reports that a run's typed log starts with the /new reset claim and then a nudge.
func startsWithFreshClaim(log string) bool {
	log = strings.TrimLeft(log, "|")
	return strings.HasPrefix(log, "/new|<Enter>|") && firstBuiltinNudge(log) > 0
}

// isBuiltinNudge reports whether a typed line is one of the wordings a queue seat is nudged with when its
// profile names none. A real seat reads any of them; the adapter rotates through them.
func isBuiltinNudge(line string) bool {
	for _, n := range store.DefaultOpeningLines {
		if strings.HasPrefix(line, strings.Split(n, "{queue}")[0]) {
			return true
		}
	}
	return false
}

// firstBuiltinNudge is the index of the earliest built-in nudge wording in log, or -1.
func firstBuiltinNudge(log string) int {
	first := -1
	for _, n := range store.DefaultOpeningLines {
		if i := strings.Index(log, strings.Split(n, "{queue}")[0]); i >= 0 && (first < 0 || i < first) {
			first = i
		}
	}
	return first
}
