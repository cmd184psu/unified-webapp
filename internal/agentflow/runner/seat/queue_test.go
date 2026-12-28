package seat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const ownerSession = "owner-seat"

// queueSeat starts a fake owner-run session (as the owner would) and an adapter whose "q"
// profile is a queue seat on it. The queue file already holds the owner's own brief.
func queueSeat(t *testing.T, mode string) (*Adapter, *mux.Fake, string) {
	t.Helper()
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("testdata/queueseat.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QSEAT_MODE=" + mode, "QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "owner seat idle")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				HaltTexts: []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	return a, fm, queue
}

func queueReq(t *testing.T, role string) runner.Request {
	req := seatReq(t, role)
	req.Model = "q"
	return req
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// anyOpeningLine is a pattern for the built-in lines a job starts with, up to the path of the task file.
func anyOpeningLine() string {
	var starts []string
	for _, line := range store.DefaultOpeningLines {
		starts = append(starts, regexp.QuoteMeta(strings.Split(line, "{queue}")[0]))
	}
	return "(?:" + strings.Join(starts, "|") + ")"
}

func TestQueueSeatIsNudgedAndReports(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	req := queueReq(t, "worker")
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res.Final))
	if err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res.Final, err)
	}
	st, _ := readQueueState(req.StageDir)
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	want := regexp.MustCompile(`^` + anyOpeningLine() + regexp.QuoteMeta(st.TaskFile+" "+st.Result) + `\|<Enter>\|<Enter>$`)
	if !want.MatchString(typed) {
		t.Fatalf("nudge missing RESULT.json path")
	}
	if got := readFile(t, queue); got != "# The owner's brief\n\nKeep this.\n" {
		t.Fatalf("queue file after the stage = %q: the block must go and the owner's text stay", got)
	}
	if fi, _ := os.Stat(queue); fi.Mode().Perm() != 0o640 {
		t.Fatalf("queue file mode %v changed", fi.Mode().Perm())
	}
	if alive, _ := fm.Has(context.Background(), ownerSession); !alive {
		t.Fatal("the owner's session must never be killed")
	}
}

func TestQueueBlockNamesTheWorktreeAndAnAbsoluteResult(t *testing.T) {
	a, _, queue := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	waitFor(t, "the task and state", func() bool {
		st, ok := readQueueState(req.StageDir)
		return ok && st.TaskFile != ""
	})
	st, _ := readQueueState(req.StageDir)
	text := readFile(t, st.TaskFile)
	if got := readFile(t, queue); got != "# The owner's brief\n\nKeep this.\n" {
		t.Fatalf("the seat's own file was written: %q", got)
	}
	if !strings.Contains(text, "`"+req.Workdir+"`") || !strings.Contains(text, "Add a feature.") {
		t.Fatalf("task file = %q", text)
	}
	if !filepath.IsAbs(st.Result) || !strings.Contains(text, st.Result) {
		t.Fatalf("result path %q must be absolute and in the task", st.Result)
	}
	cancel()
	get(t, ch)
}

// The attention notice tells the person how to reach the seat: the command of the multiplexer the
// seat runs on (termctl on the terminal service), never a hardcoded tmux command.
func TestQueueSeatNoticeNamesTheMultiplexersAttachCommand(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, queueReq(t, "worker"))
	waitFor(t, "the attention notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked && strings.Contains(n.Message, "nudged 3 times")
	})
	n, _ := a.Board.Get(42)
	want := fm.AttachCommand(ownerSession)
	if !strings.Contains(n.Message, want) || strings.Contains(strings.ToLower(n.Message), "tmux") {
		t.Fatalf("the notice must name %q and no tmux command: %q", want, n.Message)
	}
	if n.Attach != want {
		t.Fatalf("the notice's attach command = %q, want %q", n.Attach, want)
	}
	cancel()
	get(t, ch)
}

func TestADeafQueueSeatIsNudgedThreeTimesThenNeedsAttention(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the attention notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked && strings.Contains(n.Message, "nudged 3 times")
	})
	time.Sleep(300 * time.Millisecond) // more than one nudge wait: no fourth nudge
	st, _ := readQueueState(req.StageDir)
	named := regexp.QuoteMeta(st.TaskFile + " " + st.Result)
	want := regexp.MustCompile(`^(` + anyOpeningLine() + named + `\|<Enter>\|<Enter>\|?){3}$`)
	if got := strings.Join(fm.TypedInto(ownerSession), "|"); !want.MatchString(got) {
		t.Fatalf("unexpected nudge sequence: %q", got)
	}
	cancel()
	var re *runner.Error
	if o := get(t, ch); !errors.As(o.err, &re) || re.Class != runner.ErrDetached {
		t.Fatalf("a stopped queue seat call detaches (the task stays queued): %v", o.err)
	}
}

func TestAQueueSeatShowingAHaltTextGetsNoKeys(t *testing.T) {
	a, fm, queue := queueSeat(t, "halt")
	bg := context.Background()
	if err := fm.Kill(bg, ownerSession); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("testdata/queueseat.sh")
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	loginScript := filepath.Join(t.TempDir(), "queueseat-login.sh")
	loginBody := strings.Replace(string(body), "Your paid session is in use elsewhere. Take over to move it here", "Press ENTER to login", 1)
	if err := os.WriteFile(loginScript, []byte(loginBody), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(bg, mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", loginScript},
		Env: []string{"QSEAT_MODE=halt", "QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's login session", func() bool {
		s, _ := fm.Capture(bg, ownerSession, 0)
		return strings.Contains(s, "Press ENTER to login")
	})
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			HaltTexts: []string{"Press ENTER to login"}}}
	}
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(bg)
	ch := runAsync(a, ctx, req)
	waitFor(t, "the halt notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatQuestion && strings.Contains(n.Message, "Press ENTER to login")
	})
	time.Sleep(100 * time.Millisecond)
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("typed %q into a session showing a halt text", typed)
	}
	if err := a.Answer(context.Background(), 42, req.StageDir, "yes"); err == nil {
		t.Fatal("an answer must be refused while the halt text shows")
	}
	cancel()
	get(t, ch)
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("typed %q", typed)
	}
}

func TestQueueSeatQuestionAndAnswer(t *testing.T) {
	a, _, _ := queueSeat(t, "question")
	req := queueReq(t, "worker")
	ch := runAsync(a, context.Background(), req)
	waitFor(t, "the question", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatQuestion && strings.Contains(n.Message, "tabs or spaces?")
	})
	if err := a.Answer(context.Background(), 42, req.StageDir, "tabs"); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if o.err != nil || !strings.Contains(o.res.Final, "used tabs") {
		t.Fatalf("%s %v", o.res.Final, o.err)
	}
}

func TestCancellingAQueueSeatOnlyRemovesItsTask(t *testing.T) {
	a, fm, queue := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "a nudge", func() bool { return len(fm.TypedInto(ownerSession)) >= 3 })
	if !a.Alive(context.Background(), 42, req.StageDir) || a.Attach(context.Background(), 42, req.StageDir) != "tmux attach -t "+ownerSession {
		t.Fatal("a queued stage is alive and attaches to the owner's session")
	}
	if err := a.Kill(context.Background(), 42, req.StageDir); err != nil {
		t.Fatal(err)
	}
	cancel()
	o := get(t, ch)
	var re *runner.Error
	if errors.As(o.err, &re) && re.Class == runner.ErrDetached {
		t.Fatalf("a cancelled queue seat must not detach: %v", o.err)
	}
	if got := readFile(t, queue); got != "# The owner's brief\n\nKeep this.\n" {
		t.Fatalf("queue file = %q", got)
	}
	if alive, _ := fm.Has(context.Background(), ownerSession); !alive {
		t.Fatal("cancel must not touch the owner's session")
	}
	if a.Alive(context.Background(), 42, req.StageDir) {
		t.Fatal("a cancelled stage is not adoptable")
	}
	if killed, _ := a.Sweep(context.Background(), func(int64) bool { return false }); len(killed) != 0 {
		t.Fatalf("sweep killed %v", killed)
	}
}

func TestARestartAdoptsAQueuedStageWithoutWritingItAgain(t *testing.T) {
	a, fm, queue := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "a nudge", func() bool { return len(fm.TypedInto(ownerSession)) >= 3 })
	cancel()
	get(t, ch)
	before := readFile(t, queue)
	st, _ := readQueueState(req.StageDir)
	ch = runAsync(a, context.Background(), req) // the next process
	time.Sleep(50 * time.Millisecond)
	if got := readFile(t, queue); got != before {
		t.Fatalf("the adopted stage rewrote the queue file:\n%s", got)
	}
	if err := os.WriteFile(st.Result, []byte(`{"status":"done","summary":"by hand","end_marker":"`+st.Marker+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := get(t, ch); o.err != nil || !strings.Contains(o.res.Final, "by hand") {
		t.Fatalf("%s %v", o.res.Final, o.err)
	}
}

func TestQueueSeatSessionNotRunningIsAttentionNotACrash(t *testing.T) {
	a, fm, _ := queueSeat(t, "react")
	_ = fm.Kill(context.Background(), ownerSession)
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && strings.Contains(n.Message, "not running")
	})
	if names, _ := fm.List(context.Background(), ""); len(names) != 0 {
		t.Fatalf("agentflow must never start the owner's session: %v", names)
	}
	cancel()
	get(t, ch)
}

// Every task has its own file, so nothing from an earlier one can be read in place of it.
func TestQueueTasksHaveTheirOwnFiles(t *testing.T) {
	a, _, queue := queueSeat(t, "react")
	before := readFile(t, queue)
	var files []string
	for range 2 {
		req := queueReq(t, "worker")
		if res, err := a.Run(context.Background(), req); err != nil || !strings.Contains(res.Final, "queue task done") {
			t.Fatalf("%q %v", res.Final, err)
		}
		st, _ := readQueueState(req.StageDir)
		if filepath.Dir(st.TaskFile) != filepath.Dir(st.Result) || !strings.Contains(readFile(t, st.TaskFile), st.Result) {
			t.Fatalf("task file %q does not sit with its result %q and name it", st.TaskFile, st.Result)
		}
		files = append(files, st.TaskFile)
	}
	if files[0] == files[1] || readFile(t, queue) != before {
		t.Fatalf("files %v, seat file %q", files, readFile(t, queue))
	}
	if a.Holds(ownerSession) {
		t.Fatal("the seat is still held after its tasks")
	}
}

func TestQueueNudgeKeepsProfileInstructions(t *testing.T) {
	prof := Profile{NudgeText: "please check the release queue"}
	for sent := 0; sent < 4; sent++ {
		if got := QueueNudge(prof, sent).NudgeText; got != prof.NudgeText {
			t.Fatalf("custom reminder changed to %q", got)
		}
	}
}

func TestQueueNudgeVariesAndNeverRepeatsTheSameText(t *testing.T) {
	a := &Adapter{}
	prof := Profile{QueueFile: "/q/fb-1.md", NudgeTexts: []string{"Stage {stage}: read {queue}.", "Please open {queue} (task {stage}).", "Work is waiting in {queue} for stage {stage}."}}
	seen := map[string]bool{}
	for stage := int64(10); stage < 16; stage++ {
		got := a.queueNudge(prof, stage, "fb-1").NudgeText
		if strings.Contains(got, "{") || !strings.Contains(got, "/q/fb-1.md") || !strings.Contains(got, fmt.Sprint(stage)) {
			t.Fatalf("placeholders not filled: %q", got)
		}
		if seen[got] {
			t.Fatalf("stage %d repeated an earlier nudge: %q", stage, got)
		}
		seen[got] = true
	}
	// A single wording asked for twice in a row still comes out different the second time.
	one := Profile{NudgeText: "check the file"}
	first := a.queueNudge(one, 1, "fb-2").NudgeText
	second := a.queueNudge(one, 1, "fb-2").NudgeText
	if first == second {
		t.Fatalf("the same exact text was typed twice: %q", first)
	}
	// Another session may use the same text as the first one did.
	if other := a.queueNudge(one, 1, "fb-3").NudgeText; other != first {
		t.Fatalf("sessions are independent: %q vs %q", other, first)
	}
}

func TestQueueNudgeRateLimits(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := &Adapter{Clock: func() time.Time { return now }, NudgeMinGap: 30 * time.Second, NudgeHourlyMax: 3}
	if !a.nudgeAllowed("fb-1") {
		t.Fatal("the first nudge is allowed")
	}
	a.noteNudge("fb-1")
	if a.nudgeAllowed("fb-2") {
		t.Fatal("no nudge to any seat within the minimum gap")
	}
	now = now.Add(31 * time.Second)
	if !a.nudgeAllowed("fb-2") {
		t.Fatal("allowed after the gap")
	}
	a.noteNudge("fb-1")
	now = now.Add(31 * time.Second)
	a.noteNudge("fb-1")
	now = now.Add(31 * time.Second)
	if a.nudgeAllowed("fb-1") {
		t.Fatal("a fourth nudge to one session within the hour is refused")
	}
	if !a.nudgeAllowed("fb-3") {
		t.Fatal("the cap is per session")
	}
	now = now.Add(time.Hour)
	if !a.nudgeAllowed("fb-1") {
		t.Fatal("the cap frees up after an hour")
	}
	if !(&Adapter{}).nudgeAllowed("x") {
		t.Fatal("no limits configured means no limit")
	}
}

func TestQueueSeatUsesProfileNudgeTexts(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			NudgeTexts: []string{"check your queue {queue}: stage {stage} is waiting."}}}
	}
	req := queueReq(t, "worker")
	if _, err := a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	st, _ := readQueueState(req.StageDir)
	want := regexp.MustCompile(`^check your queue ` + regexp.QuoteMeta(st.TaskFile) + `: stage 42 is waiting\. ` + regexp.QuoteMeta(st.Result) + `\|<Enter>\|<Enter>$`)
	if got := strings.Join(fm.TypedInto(ownerSession), "|"); !want.MatchString(got) {
		t.Fatalf("typed %q, want %v", got, want)
	}
}

// A seat that prints a valid result without writing RESULT.json gets a notice naming the exact path.
// The screen fixture is the existing idle screen; the printed JSON object is the result.
func TestQueueSeatPrintedResultWithoutFileNamesTheResultPath(t *testing.T) {
	fixture, err := filepath.Abs("testdata/screens/idle.txt")
	if err != nil {
		t.Fatal(err)
	}
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "printed.sh")
	body := fmt.Sprintf("#!/bin/sh\ncat '%s'\necho '{\"status\":\"done\",\"summary\":\"printed only\"}'\nwhile read -r line; do :; done\n", fixture)
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "printed only")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(50 * time.Millisecond),
				HaltTexts: []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	var st queueState
	waitFor(t, "the queue state", func() bool {
		var ok bool
		st, ok = readQueueState(req.StageDir)
		return ok && st.Result != ""
	})
	waitFor(t, "the screen-result notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked && strings.Contains(n.Message, st.Result)
	})
	if _, err := os.Stat(st.Result); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("result file %q must not exist: %v", st.Result, err)
	}
	n, _ := a.Board.Get(42)
	if !strings.Contains(n.Message, "screen shows a valid result") {
		t.Fatalf("notice = %q, want it to say the screen shows a result", n.Message)
	}
	cancel()
	get(t, ch)
}

// A nudge that only made the screen change (an error, a puzzled reply) must not leave the stage waiting forever:
// once the screen has stood still, the seat is nudged again, and this time it understands.
func TestEngagedButSilentSeatIsNudgedAgain(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	a.EngagedStall = 100 * time.Millisecond
	// The seat had the second line last, so it gets the first one now.
	a.NudgeLoad = func() ([]byte, error) {
		return []byte(`{"lines":{"` + ownerSession + `":"check your queue {queue}"}}`), nil
	}
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			// The fake seat answers "got: ..." (a screen change, no work) to the first and acts on the second.
			NudgeTexts: []string{"please look at {queue}", "check your queue {queue}"}}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := a.Run(ctx, queueReq(t, "worker"))
	if err != nil {
		t.Fatalf("the stage never finished: %v", err)
	}
	if !strings.Contains(res.Final, "queue task done") {
		t.Fatalf("final %s", res.Final)
	}
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	if !strings.Contains(typed, "please look at") || !strings.Contains(typed, "check your queue") {
		t.Fatalf("expected a confusing nudge and then a second one, typed %q", typed)
	}
}

func TestSilentSeatRaisesAttentionAfterTheLastNudge(t *testing.T) {
	a, _, queue := queueSeat(t, "react")
	a.EngagedStall = 100 * time.Millisecond
	a.Profiles = func(context.Context) map[string]Profile {
		// Every wording confuses the fake seat: it changes its screen and never acts.
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(120 * time.Millisecond),
			NudgeTexts: []string{"look at {queue}", "see {queue}", "open {queue}"}}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, queueReq(t, "worker"))
	waitFor(t, "the attention notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked && strings.Contains(n.Message, "nudged 3 times")
	})
	cancel()
	get(t, ch)
}

// The engine answers a rejected reply with a corrective follow-up: the same stage, a new prompt. A queue seat must get
// a fresh block and nudge for it, not be treated as an adopted stage that has nothing left to do.
func TestCorrectiveFollowUpStartsAFreshQueueRound(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	req := queueReq(t, "worker")
	if _, err := a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	second := req
	second.PromptPath = filepath.Join(req.StageDir, "corrective.md")
	if err := os.WriteFile(second.PromptPath, []byte("Your previous reply could not be accepted: unknown field. Reply again."), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := a.Run(ctx, second); err != nil {
		t.Fatalf("the corrective round never ran: %v", err)
	}
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	if strings.Count(typed, "|<Enter>|<Enter>") != 2 { // one nudge, with its two Enters, per round
		t.Fatalf("each round is nudged once, typed %q", typed)
	}
	if got := readFile(t, queue); strings.Contains(got, "agentflow stage") {
		t.Fatalf("the corrective block must be gone when the round ends: %q", got)
	}
}

// The seat writes its result before its turn ends. Handed back then, it turned the correction of that very reply away
// as busy, and the finished reply was lost.
func TestCorrectionReachesASeatThatWasStillPrinting(t *testing.T) {
	a, fm, queue := queueSeat(t, "wrapping")
	prof := Profile{TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
		ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"agent working..."}}}
	a.Profiles = func(context.Context) map[string]Profile { return map[string]Profile{"q": prof} }
	req := queueReq(t, "worker")
	if _, err := a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if s, _ := fm.Capture(context.Background(), ownerSession, 200); ReadScreenState(prof, s) == ScreenStateWorking {
		t.Fatalf("the seat was handed back while still working: %q", s)
	}
	second := req
	second.PromptPath = filepath.Join(req.StageDir, "corrective.md")
	if err := os.WriteFile(second.PromptPath, []byte("Your previous reply could not be accepted. Reply again."), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := a.Run(ctx, second); err != nil {
		t.Fatalf("the corrective round never ran: %v", err)
	}
}

func TestRestartWithTheSamePromptStillAdopts(t *testing.T) {
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the task", func() bool { st, ok := readQueueState(req.StageDir); return ok && st.TaskFile != "" })
	cancel()
	get(t, ch)
	events := &eventList{}
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	ctx2, cancel2 := context.WithCancel(context.Background())
	ch2 := runAsync(a, ctx2, req)
	waitFor(t, "adoption", func() bool {
		for _, e := range events.snapshot() {
			if e == "seat.adopted" {
				return true
			}
		}
		return false
	})
	cancel2()
	get(t, ch2)
}

// A restart must not make the adapter repeat itself: the same stage re-nudged by a fresh adapter that reads the same
// state file never types a text it typed recently, and the rate limits carry over.
func TestNudgeMemorySurvivesARestart(t *testing.T) {
	var saved []byte // stands in for the service's database row
	prof := Profile{QueueFile: "/q/fb-1.md", NudgeTexts: []string{"Stage {stage} is ready in {queue}.", "Please open {queue} for stage {stage}."}}
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	newAdapter := func() *Adapter {
		return &Adapter{NudgeLoad: func() ([]byte, error) { return saved, nil }, NudgeSave: func(b []byte) error { saved = append([]byte(nil), b...); return nil }, Clock: func() time.Time { return now }, NudgeMinGap: 30 * time.Second, NudgeHourlyMax: 3}
	}
	typed := map[string]bool{}
	prev := ""
	first := newAdapter()
	for i := 0; i < 3; i++ {
		// a fresh adapter each time, as after each restart, asking again for the very same stage and attempt
		a := newAdapter()
		got := a.queueNudge(prof, 6077, "fb-1").NudgeText
		if got == prev {
			t.Fatalf("restart %d typed the same text twice in a row: %q", i, got)
		}
		prev = got
		typed[got] = true
	}
	first.noteNudge("fb-1")
	restarted := newAdapter()
	if restarted.nudgeAllowed("fb-1") || restarted.nudgeAllowed("fb-2") {
		t.Fatal("the minimum gap must carry over a restart")
	}
	now = now.Add(31 * time.Second)
	restarted.noteNudge("fb-1")
	now = now.Add(31 * time.Second)
	restarted.noteNudge("fb-1")
	now = now.Add(31 * time.Second)
	if newAdapter().nudgeAllowed("fb-1") {
		t.Fatal("the hourly cap must carry over a restart")
	}
	if len(saved) == 0 {
		t.Fatal("nothing was saved")
	}
}

func TestSeatBusyLooksOnlyAtTheBottomOfTheScreen(t *testing.T) {
	prof := Profile{BusyTexts: []string{"working..."}}
	history := strings.Repeat("old output line\n", 5) + " working...   12s   Esc\n" + strings.Repeat("later output line\n", 40)
	if seatBusy(prof, history) {
		t.Fatal("a working line far up in the history is not the seat's state")
	}
	if !seatBusy(prof, "x\n\n working...  3s\n\n\n  > Add to the current task\n\n") {
		t.Fatal("a working line near the bottom means the seat is busy")
	}
	if seatBusy(Profile{}, " working... ") {
		t.Fatal("no busy texts configured: never busy")
	}
}

// A queue seat whose compacted screen matches a profile blocked_texts entry raises a SeatBlocked notice.
func TestQueueSeatBlockedOnBlockedText(t *testing.T) {
	a, _, queue := queueSeat(t, "deaf")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			BlockedTexts: []string{"owner seat idle"}}}
	}
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the blocked notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked
	})
	select {
	case o := <-ch:
		t.Fatalf("blocked ended the stage: %+v", o)
	default:
	}
	cancel()
	get(t, ch)
}

// An idle queue seat is reset to idle (/new) before it is given the task.
func TestQueueIdleSeatGetsResetThenTask(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ResetCommand: "/new", SubmitKeys: []string{"Enter"},
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere"}}}
	}
	if _, err := a.Run(context.Background(), queueReq(t, "worker")); err != nil {
		t.Fatal(err)
	}
	typed := fm.TypedInto(ownerSession)
	if len(typed) < 5 || typed[0] != "/new" || typed[1] != "<Enter>" {
		t.Fatalf("typed %v, want /new then Enter before the task", typed)
	}
	if !strings.Contains(typed[2], "TASK-") {
		t.Fatalf("typed %v, want the nudge after the reset", typed)
	}
}

// A working queue seat is not reset and gets no task.
func TestQueueWorkingSeatGetsNoResetOrTask(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ResetCommand: "/new", SubmitKeys: []string{"Enter"},
			ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"owner seat idle"}},
			BusyTexts:   []string{"owner seat idle"},
			HaltTexts:   []string{"in use elsewhere"}}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, queueReq(t, "worker"))
	time.Sleep(200 * time.Millisecond)
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("a working seat was reset or nudged: %v", typed)
	}
	if got := readFile(t, queue); strings.Contains(got, "agentflow stage 42 begin") {
		t.Fatalf("a working seat still got the task block:\n%s", got)
	}
	cancel()
	get(t, ch)
}

// A queue seat with context use over the limit is reset during polling.
func TestQueueSeatResetOnContextUseOverLimit(t *testing.T) {
	// Build a queue seat whose screen carries a context-use figure above the limit.
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "q.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'owner seat idle'\necho 'context: 90%'\nwhile read -r line; do\n  [ -z \"$line\" ] && continue\n  named=$(printf '%s\\n' \"$line\" | sed -n 's/^[^/]*\\(\\/[^ ]*TASK-[^ ]*\\.md\\).*/\\1/p'); [ -n \"$named\" ] && task=$named\n  case \"$line\" in\n  *TASK-*)\n    result=$(sed -n 's/.*write the file `\\(.*RESULT\\.json\\)`.*/\\1/p' \"$task\" | head -1)\n    word=$(sed -n 's/.*Check word: `\\([^`]*\\)`.*/\\1/p' \"$task\" | head -1)\n    printf '{\"status\":\"done\",\"summary\":\"queue task done\",\"end_marker\":\"%s\"}' \"$word\" > \"$result\"\n    ;;\n  *) echo \"got: $line\" ;;\n  esac\ndone\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "owner seat idle")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				ResetCommand: "/new", SubmitKeys: []string{"Enter"},
				ContextUsePattern: `context:\\s*(\\d+)%`,
				ContextUseLimit:   50,
				ScreenTexts:       map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
				HaltTexts:         []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	if _, err := a.Run(context.Background(), queueReq(t, "worker")); err != nil {
		t.Fatal(err)
	}
	typed := fm.TypedInto(ownerSession)
	joined := strings.Join(typed, "|")
	if !strings.Contains(joined, "/new") {
		t.Fatalf("typed %v, want a reset on high context use", typed)
	}
}

// A queue seat with repeated rejected RESULT files raises a SeatBlocked notice.
func TestQueueSeatBlockedOnRepeatedRejectedResults(t *testing.T) {
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the queue state", func() bool {
		_, ok := readQueueState(req.StageDir)
		return ok
	})
	st, _ := readQueueState(req.StageDir)
	if err := os.WriteFile(st.Result, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first rejected result", func() bool {
		_, err := os.Stat(st.Result)
		return err != nil
	})
	if err := os.WriteFile(st.Result, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the blocked notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked
	})
	cancel()
	get(t, ch)
}

// The first malformed RESULT file is between AF and the seat: the seat is told, the owner is not called.
func TestQueueSeatFirstMalformedResultIsNotForTheOwner(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the queue state", func() bool {
		_, ok := readQueueState(req.StageDir)
		return ok
	})
	st, _ := readQueueState(req.StageDir)
	if err := os.WriteFile(st.Result, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the reply to the seat", func() bool {
		return strings.Contains(strings.Join(fm.TypedInto(ownerSession), "|"), "could not read RESULT.json")
	})
	if n, ok := a.Board.Get(42); ok && strings.Contains(n.Message, "RESULT") {
		t.Fatalf("a single malformed result called the owner: %+v", n)
	}
	cancel()
	get(t, ch)
}

// A queue seat answers exactly one wrong-shaped RESULT per wrong file, and cancels after the second.
func TestQueueSeatWrongShapeRepliedOnceAndCancelledOnSecondUnreadable(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	waitFor(t, "the queue state", func() bool {
		_, ok := readQueueState(req.StageDir)
		return ok
	})
	st, _ := readQueueState(req.StageDir)
	// An unreadable file: neither parseable nor schema-valid.
	if err := os.WriteFile(st.Result, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first rejected result", func() bool {
		_, err := os.Stat(st.Result)
		return err != nil
	})
	time.Sleep(100 * time.Millisecond)
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	schema := queueSchema(req.Role, regexp.MustCompile(`"end_marker":"([^"]+)"`).FindStringSubmatch(typed + `"end_marker":"none"`)[1])
	if !strings.Contains(typed, "could not read RESULT.json") || !strings.Contains(typed, "required shape: "+schema) {
		t.Fatalf("expected one 'could not read RESULT.json' reply with the schema; typed=%v", typed)
	}
	if strings.Count(typed, "required shape: "+schema) != 1 {
		t.Fatalf("expected exactly one 'required shape: ' message; typed=%v", typed)
	}
	if err := os.WriteFile(st.Result, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if !errors.Is(o.err, ErrGaveUp) {
		t.Fatalf("err = %v, want ErrGaveUp", o.err)
	}
	if !o.res.Incomplete {
		t.Fatal("expected incomplete result")
	}
	if n, ok := a.Board.Get(42); !ok || n.Kind != runner.SeatBlocked {
		t.Fatalf("board notice = %+v, want SeatBlocked", n)
	}
	// After cancel there is still only one wrong-shape reply.
	typed = strings.Join(fm.TypedInto(ownerSession), "|")
	if strings.Count(typed, "required shape: "+schema) != 1 {
		t.Fatalf("wrong-shape replies after cancel = %d, want 1; typed=%v", strings.Count(typed, "required shape: "+schema), typed)
	}
}

// A queue seat answers exactly one schema-invalid RESULT per wrong file, and cancels after the second.
func TestQueueSeatWrongShapeRepliedOnceAndCancelledOnSecondSchemaInvalid(t *testing.T) {
	a, fm, _ := queueSeat(t, "deaf")
	req := queueReq(t, "reviewer")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := runAsync(a, ctx, req)
	waitFor(t, "the queue state", func() bool {
		_, ok := readQueueState(req.StageDir)
		return ok
	})
	st, _ := readQueueState(req.StageDir)
	// Schema-invalid but parseable: the seat rejects it via Final().
	wrong := []byte(`{"status":"done","summary":"did it"}`)
	if err := os.WriteFile(st.Result, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first rejected result", func() bool {
		_, err := os.Stat(st.Result)
		return err != nil
	})
	time.Sleep(100 * time.Millisecond)
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	schema := queueSchema(req.Role, regexp.MustCompile(`"end_marker":"([^"]+)"`).FindStringSubmatch(typed + `"end_marker":"none"`)[1])
	if !strings.Contains(typed, "rejected RESULT.json") || !strings.Contains(typed, "required shape: "+schema) {
		t.Fatalf("expected one 'rejected RESULT.json' reply with the schema; typed=%v", typed)
	}
	if strings.Count(typed, "required shape: "+schema) != 1 {
		t.Fatalf("expected exactly one 'required shape: ' message; typed=%v", typed)
	}
	if err := os.WriteFile(st.Result, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	o := get(t, ch)
	if !errors.Is(o.err, ErrGaveUp) {
		t.Fatalf("err = %v, want ErrGaveUp", o.err)
	}
	if !o.res.Incomplete {
		t.Fatal("expected incomplete result")
	}
	if n, ok := a.Board.Get(42); !ok || n.Kind != runner.SeatBlocked {
		t.Fatalf("board notice = %+v, want SeatBlocked", n)
	}
	// After cancel there is still only one wrong-shape reply.
	typed = strings.Join(fm.TypedInto(ownerSession), "|")
	if strings.Count(typed, "required shape: "+schema) != 1 {
		t.Fatalf("wrong-shape replies after cancel = %d, want 1; typed=%v", strings.Count(typed, "required shape: "+schema), typed)
	}
}

// queueTask builds its block with the per-stage message builder.
func TestQueueTaskUsesBuildStageMessage(t *testing.T) {
	req := seatReq(t, "worker")
	body, err := queueTask(req, "/tmp/result.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, BuildStageMessage(req, "/tmp/result.json")) {
		t.Fatalf("queue task block does not contain the stage message: %q", body)
	}
}

// The opening line only points at the task file ("please take a look at ..."), and a seat has taken that at
// its word: it read the file and asked whether to go on. So the file itself says, first, that it is a job.
func TestQueueTaskSaysFirstThatItIsAJob(t *testing.T) {
	text, err := queueTask(runner.Request{Role: "worker", Workdir: "/w", Message: "Port the truce."}, "/q/RESULT.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "This is a job for you to do now") {
		t.Errorf("the task file starts with %.80q", text)
	}
	if !strings.Contains(text[:400], "Do not ask whether to start") {
		t.Errorf("the seat is not told to start without asking: %.400q", text)
	}
}

// How to report comes before the stage prompt, so a reader that cuts a long block off has seen it.
func TestQueueTaskSaysWhereToWriteBeforeThePrompt(t *testing.T) {
	req := seatReq(t, "reviewer")
	req.PromptPath = ""
	req.Message = "THE STAGE PROMPT"
	body, err := queueTask(req, "/tmp/result.json")
	if err != nil {
		t.Fatal(err)
	}
	finish := strings.Index(body, "When you stop, write the file `/tmp/result.json`")
	prompt := strings.Index(body, req.Message)
	if finish < 0 || prompt < 0 || finish > prompt {
		t.Fatalf("finish instructions at %d, prompt at %d: %q", finish, prompt, body)
	}
}

// A repeated stage message is refused by the recent-message rule.
func TestQueueRecentMessageRefused(t *testing.T) {
	a := &Adapter{}
	session := ownerSession
	req := seatReq(t, "worker")
	body, err := queueTask(req, "/tmp/result.json")
	if err != nil {
		t.Fatal(err)
	}
	if !a.AllowMessage(session, body) {
		t.Fatal("the first message should be allowed")
	}
	if a.AllowMessage(session, body) {
		t.Fatal("a repeated message should be refused")
	}
}

// Rejected RESULT files beyond the cap are removed, keeping the newest.
func TestRejectedResultFilesAreCapped(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 10; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("RESULT.rejected.%d.json", i)), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	capRejectedResults(dir)
	if got := rejectedResultCount(dir); got != rejectedResultsKept {
		t.Fatalf("rejected count = %d, want %d", got, rejectedResultsKept)
	}
	if _, err := os.Stat(filepath.Join(dir, "RESULT.rejected.0.json")); err == nil {
		t.Fatal("the oldest rejected file should have been removed")
	}
}

// A refused screen cancels the queue task, records the strike count, and rests the seat.
func TestQueueSeatRefusedRestsAndCancels(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "q.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Freebuff refused to send this message.'\necho 'Strike count: 2'\nwhile read -r line; do :; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "refused")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				ScreenTexts: map[ScreenState][]string{ScreenStateRefused: {"refused"}},
				HaltTexts:   []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	req := queueReq(t, "worker")
	events := []string{}
	req.OnEvent = func(e runner.Event) { events = append(events, e.Type+":"+e.Text) }
	o := get(t, runAsync(a, context.Background(), req))
	if !turnedAway(o.err) {
		t.Fatalf("err = %v, want seat busy", o.err)
	}
	if !o.res.Incomplete {
		t.Fatal("expected incomplete result")
	}
	if got := readFile(t, queue); strings.Contains(got, "agentflow stage") {
		t.Fatalf("queue block not removed: %q", got)
	}
	foundEvent := false
	for _, e := range events {
		if strings.Contains(e, "refused") && strings.Contains(e, "2") {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Fatalf("no refused event with strike count: %v", events)
	}
	n, ok := a.Board.Get(42)
	if !ok || n.Kind != runner.SeatBlocked || !strings.Contains(n.Message, "2") {
		t.Fatalf("board notice = %+v, want SeatBlocked with strike count", n)
	}
	// Resting: a second run the same day returns without sending a message.
	req2 := queueReq(t, "worker")
	req2.StageDir = req.StageDir
	// new stage dir not needed; reuse would be cancelled. Use fresh stage dir by new req.
	freshReq := queueReq(t, "worker")
	o2 := get(t, runAsync(a, context.Background(), freshReq))
	var re2 *runner.Error
	if !errors.As(o2.err, &re2) || re2.Class != runner.ErrSeatBusy {
		t.Fatalf("second run err = %v, want a seat_busy error (resting)", o2.err)
	}
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("a resting seat was nudged: %v", typed)
	}
}

// Refused words only in scrollback above an idle prompt are not a refusal: the stage is not
// cancelled and the seat is not rested.
func TestQueueSeatRefusedWordsInScrollbackAreNotRefused(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "q.sh")
	body := "#!/bin/sh\necho 'the agent cannot do that; the request was refused.'\n" +
		"i=0\nwhile [ $i -lt 20 ]; do echo \"earlier line $i\"; i=$((i+1)); done\n" +
		"echo 'owner seat idle'\nwhile read -r line; do :; done\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "owner seat idle")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				ScreenTexts: map[ScreenState][]string{
					ScreenStateIdle:    {"owner seat idle"},
					ScreenStateRefused: {"refused", "cannot"},
				},
				HaltTexts: []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the seat to be nudged", func() bool { return len(fm.TypedInto(ownerSession)) > 0 })
	time.Sleep(50 * time.Millisecond)
	if info := a.refusalRest(ownerSession); info != nil {
		t.Fatalf("scrollback words rested the seat: %+v", info)
	}
	if st, ok := readQueueState(req.StageDir); ok && st.Cancelled {
		t.Fatal("scrollback words cancelled the queue task")
	}
	if n, ok := a.Board.Get(42); ok && n.Kind == runner.SeatBlocked && strings.Contains(n.Message, "refused") {
		t.Fatalf("scrollback words raised a refusal notice: %+v", n)
	}
	cancel()
	get(t, ch)
}

// A refused screen with a strike count of 1 and a future reset time rests the seat
// until that reset time, and the notice and event carry both the strike count and it.
func TestQueueSeatRefusedStrikeOneRestsUntilResetTime(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "q.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Freebuff refused to send this message.'\necho 'Strike count: 1'\necho 'Try again at 14:30:00'\nwhile read -r line; do :; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "refused")
	})
	a := &Adapter{
		Clock: func() time.Time { return now },
		Mux:   func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				ScreenTexts: map[ScreenState][]string{ScreenStateRefused: {"refused"}},
				HaltTexts:   []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	req := queueReq(t, "worker")
	events := []string{}
	req.OnEvent = func(e runner.Event) { events = append(events, e.Type+":"+e.Text) }
	o := get(t, runAsync(a, context.Background(), req))
	if !turnedAway(o.err) {
		t.Fatalf("err = %v, want seat busy", o.err)
	}
	reset := time.Date(2026, 12, 10, 14, 30, 0, 0, time.Local)
	n, ok := a.Board.Get(42)
	if !ok || n.Kind != runner.SeatBlocked || !strings.Contains(n.Message, "1") || !strings.Contains(n.Message, reset.Format(time.RFC3339)) {
		t.Fatalf("board notice = %+v, want SeatBlocked with strike count and reset time", n)
	}
	foundEvent := false
	for _, e := range events {
		if strings.Contains(e, "refused") && strings.Contains(e, "1") && strings.Contains(e, reset.Format(time.RFC3339)) {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Fatalf("no refused event with strike count and reset time: %v", events)
	}
	freshReq := queueReq(t, "worker")
	o2 := get(t, runAsync(a, context.Background(), freshReq))
	var re2 *runner.Error
	if !errors.As(o2.err, &re2) || re2.Class != runner.ErrSeatBusy {
		t.Fatalf("second run err = %v, want a seat_busy error (resting)", o2.err)
	}
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("a resting seat was nudged: %v", typed)
	}
}

// A seat that shows it is busy is not nudged; once it is idle it is.
func TestBusySeatIsNotNudgedUntilItIsIdle(t *testing.T) {
	a, fm, queue := queueSeat(t, "react")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(100 * time.Millisecond),
			BusyTexts: []string{"owner seat idle"}}} // the fake shows this line from the start
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := queueReq(t, "worker")
	ch := runAsync(a, ctx, req)
	waitFor(t, "the task", func() bool { st, ok := readQueueState(req.StageDir); return ok && st.TaskFile != "" })
	time.Sleep(600 * time.Millisecond)
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("a busy seat was nudged: %q", typed)
	}
	cancel()
	get(t, ch)
}

// A queue seat showing the in-use-elsewhere text ends with ErrSeatInUse, drops its block,
// marks the stage cancelled, records the rest, and never receives typed text or Enter.
func TestQueueSeatInUseNeverTakesOver(t *testing.T) {
	a, fm, queue := queueSeat(t, "halt")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	o := get(t, runAsync(a, ctx, req))
	var re *runner.Error
	if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("err = %v, want ErrSeatInUse", o.err)
	}
	if !o.res.Incomplete || o.res.ErrClass != runner.ErrSeatInUse {
		t.Fatalf("result = %+v, want incomplete ErrSeatInUse", o.res)
	}
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("typed %q into a queue seat showing the in-use screen", typed)
	}
	if got := readFile(t, queue); got != "# The owner's brief\n\nKeep this.\n" {
		t.Fatalf("queue file after in-use = %q: the block must be dropped and the owner's text stay", got)
	}
	st, ok := readQueueState(req.StageDir)
	if !ok || !st.Cancelled {
		t.Fatalf("queue state = %+v, want it marked cancelled", st)
	}
	if until, ok := a.inUseRest(ownerSession); !ok || !until.After(a.now()) {
		t.Fatalf("in-use rest = %v, %v; want a future rest", until, ok)
	}
}

// The in-use screen records a persistent rest with the login; while resting the queue seat is
// skipped with ErrSeatInUse and gets no block, and a normal start clears both rests.
func TestQueueSeatInUseRecordsRestAndClearsOnNormalStart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	st, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UpdateSettings(ctx, "test", map[string]string{"seat_in_use_rest": "5m"}); err != nil {
		t.Fatal(err)
	}
	a, fm, queue := queueSeat(t, "halt")
	a.Store = st
	a.Clock = func() time.Time { return now }
	req := queueReq(t, "worker")
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	o := get(t, runAsync(a, runCtx, req))
	var re *runner.Error
	if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("err = %v, want ErrSeatInUse", o.err)
	}
	rests, err := st.SeatRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	until := now.Add(5 * time.Minute)
	if len(rests) != 1 || rests[0].Backend != "fb" || rests[0].Model != "q" ||
		!strings.HasPrefix(rests[0].Reason, "in use:") || rests[0].Until != until.UnixMilli() {
		t.Fatalf("seat rests = %+v, want one in-use rest until %s", rests, until.Format(time.RFC3339))
	}
	// While resting, the seat takes no stage and gets nothing typed into it.
	restingReq := queueReq(t, "worker")
	o = get(t, runAsync(a, ctx, restingReq))
	if !errors.As(o.err, &re) || re.Class != runner.ErrSeatInUse {
		t.Fatalf("while resting err = %v, want ErrSeatInUse", o.err)
	}
	if got := readFile(t, queue); strings.Contains(got, "agentflow stage") {
		t.Fatalf("a resting seat still got a block: %q", got)
	}
	if typed := fm.TypedInto(ownerSession); len(typed) != 0 {
		t.Fatalf("a resting seat was nudged: %q", typed)
	}
	// After the rest ends, the same seat in react mode gets a normal start that clears both rests.
	now = now.Add(6 * time.Minute)
	if err := fm.Kill(ctx, ownerSession); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("testdata/queueseat.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(ctx, mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QSEAT_MODE=react", "QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's react session", func() bool {
		s, _ := fm.Capture(ctx, ownerSession, 0)
		return strings.Contains(s, "owner seat idle")
	})
	if _, err := a.Run(ctx, queueReq(t, "worker")); err != nil {
		t.Fatalf("after the rest: %v", err)
	}
	rests, err = st.SeatRests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rests) != 0 {
		t.Fatalf("normal start kept seat rests %+v", rests)
	}
	if _, ok := a.inUseRest(ownerSession); ok {
		t.Fatal("normal start kept the in-memory in-use rest")
	}
}

// State reporting: a seat that is idle when the stage starts and shows a working sign
// afterwards reports "working for N minutes" through seat.state.
func TestQueueSeatReportsWorkingState(t *testing.T) {
	a, _, queue := queueSeat(t, "working")
	a.Clock = func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local) }
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{
				ScreenStateIdle:    {"owner seat idle"},
				ScreenStateWorking: {"agent working..."},
			},
			HaltTexts: []string{"in use elsewhere"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) {
		if e.Type == "seat.state" {
			events.add(e.Text)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the working-for state event", func() bool {
		for _, e := range events.snapshot() {
			if strings.HasPrefix(e, "working for ") && strings.HasSuffix(e, " minutes") {
				return true
			}
		}
		return false
	})
	cancel()
	get(t, ch)
}

// State reporting: an idle seat with no result reports "idle with no result".
func TestQueueSeatReportsIdleState(t *testing.T) {
	a, _, queue := queueSeat(t, "deaf")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) {
		if e.Type == "seat.state" {
			events.add(e.Text)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "idle state event", func() bool {
		for _, e := range events.snapshot() {
			if e == "idle with no result" {
				return true
			}
		}
		return false
	})
	cancel()
	get(t, ch)
}

// State reporting: a refused seat reports "refused".
func TestQueueSeatReportsRefusedState(t *testing.T) {
	fm := &mux.Fake{}
	t.Cleanup(fm.KillAll)
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "q.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Freebuff refused to send this message.'\necho 'Strike count: 1'\necho 'Try again at 14:30:00'\nwhile read -r line; do :; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
		Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's session", func() bool {
		s, _ := fm.Capture(context.Background(), ownerSession, 0)
		return strings.Contains(s, "refused")
	})
	a := &Adapter{
		Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
				ScreenTexts: map[ScreenState][]string{ScreenStateRefused: {"refused"}},
				HaltTexts:   []string{"in use elsewhere"}}}
		},
		Instance: "test-instance",
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	events := []string{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) {
		if e.Type == "seat.state" {
			events = append(events, e.Text)
		}
	}
	o := get(t, runAsync(a, context.Background(), req))
	if !turnedAway(o.err) {
		t.Fatalf("err = %v", o.err)
	}
	found := false
	for _, e := range events {
		if e == "refused" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no refused state event: %v", events)
	}
}

// Single nudge then cancel/re-pick after the profile's limit.
func TestQueueSeatSingleNudgeThenCancelRepick(t *testing.T) {
	a, fm, queue := queueSeat(t, "deaf")
	a.IdleTimeout = 100 * time.Millisecond
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere"}}}
	}
	req := queueReq(t, "worker")
	o := get(t, runAsync(a, context.Background(), req))
	if !errors.Is(o.err, ErrGaveUp) {
		t.Fatalf("err = %v, want ErrGaveUp", o.err)
	}
	if got := readFile(t, queue); strings.Contains(got, "agentflow stage") {
		t.Fatalf("queue block not removed: %q", got)
	}
	count := 0
	for _, s := range fm.TypedInto(ownerSession) {
		if strings.Contains(s, "queue") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("typed nudges = %d, want 1: %v", count, fm.TypedInto(ownerSession))
	}
}

// A stage the queue adapter turns away is its own class (runner.ErrSeatBusy: the engine re-picks it in
// the same attempt and counts nothing), and the error says why. It used to be a bare "context
// canceled", which the engine treated as a stop and answered by abandoning the attempt.
func TestQueueTurnedAwayStageSaysWhy(t *testing.T) {
	a, _, queue := queueSeat(t, "react")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere"}}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := a.Run(ctx, queueReq(t, "worker"))
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrSeatBusy {
		t.Fatalf("a stage turned away from a busy seat must be a seat_busy error, got %v", err)
	}
	if !strings.Contains(err.Error(), "looks busy") {
		t.Fatalf("the error does not say why: %q", err)
	}
}

// R9: a free Freebuff session can end in the middle of a stage. AF treats it as the end of that
// seat's session and not as a refusal: no in-chat continuation, no notice or strike, and the job goes
// back to the queue. The next run claims the seat with a fresh /new and finishes the stage.
func TestQueueSeatRequeuesAnEndedSessionAndReclaimsIt(t *testing.T) {
	a, fm := stressSeat(t, 0, "", "ended")
	req := queueReq(t, "worker")
	res, err := a.Run(context.Background(), req)
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
		t.Fatalf("err = %v, want ErrSeatBusy saying the free session ended", err)
	}
	if !res.Incomplete {
		t.Fatal("expected incomplete result")
	}
	if st, ok := readQueueState(req.StageDir); !ok || !st.Cancelled {
		t.Fatalf("queue state = %+v (ok %v), want cancelled", st, ok)
	}
	if _, ok := a.Board.Get(42); ok {
		t.Fatalf("an ended session left a board notice: %+v", a.Board)
	}
	typed := fm.typedLog()
	if strings.Contains(typed, "please go on where you stopped:") || fm.count("continue") != 0 {
		t.Fatalf("an ended session was asked to go on in chat: %s", typed)
	}
	before := fm.typedLog()
	res2, err2 := a.Run(context.Background(), queueReq(t, "worker"))
	if err2 != nil {
		t.Fatal(err2)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res2.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res2.Final, err)
	}
	if seg := strings.TrimPrefix(fm.typedLog(), before); !startsWithFreshClaim(seg) {
		t.Fatalf("the next run did not claim the seat with a fresh /new: %q", seg)
	}
}

// UNIFIED-205: a seat whose session was released shows "This session was released ... Enter: retry".
// One Enter starts it again; the adapter presses it once and submits the stage again.
func TestQueueSeatPressesEnterOnAReleasedSessionAndSubmitsTheStageAgain(t *testing.T) {
	a, fm, queue := queueSeat(t, "released")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ScreenTexts: map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:   []string{"in use elsewhere", "Take over to move it here"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res.Final, err)
	}
	retried := false
	for _, e := range events.snapshot() {
		if e == "seat.session_retried" {
			retried = true
		}
	}
	if !retried {
		t.Fatalf("no seat.session_retried event: %v (typed %s)", events.snapshot(), strings.Join(fm.TypedInto(ownerSession), "|"))
	}
}

// Enter is never pressed where it would take over the owner's own session.
func TestRetryShownNeverAnswersAHaltPrompt(t *testing.T) {
	prof := Freebuff()
	if !retryShown(prof, "This session was released.\nEnter: retry") {
		t.Fatal("a released session must be retried")
	}
	for _, screen := range []string{
		"Your paid session is in use elsewhere. Take over to move it here\nThis session was released. Enter: retry",
		"This session was released\nPress ENTER to login",
	} {
		if retryShown(prof, screen) {
			t.Fatalf("Enter must not be pressed on %q", screen)
		}
	}
	if retryShown(prof, "Enter a coding task") {
		t.Fatal("an idle seat needs no retry")
	}
}

// UNIFIED-205: when a seat is marked blocked the screen it showed is kept in the stage directory,
// so the cause can be read later.
func TestQueueSeatKeepsItsScreenWhenMarkedBlocked(t *testing.T) {
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the attention notice", func() bool {
		n, ok := a.Board.Get(42)
		return ok && n.Kind == runner.SeatBlocked
	})
	waitFor(t, "the kept screen", func() bool {
		b, err := os.ReadFile(filepath.Join(req.StageDir, "blocked-screen.txt"))
		return err == nil && strings.Contains(string(b), "owner seat idle")
	})
	cancel()
	get(t, ch)
}

// Freebuff sometimes answers "Your session ended before this request started. Send your message again to
// start a new one." The session survives and only needs a message to recover: the seat is told to
// continue and carries on with the job it has. No /new, no new session, and a profile that stores
// no recover texts (every stored seat profile) gets the same reaction from the built-in defaults.
func TestQueueSeatRecoversARefusedMessageWithoutRestarting(t *testing.T) {
	a, fm, queue := queueSeat(t, "refused")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond),
			ResetCommand: "/new",
			ScreenTexts:  map[ScreenState][]string{ScreenStateIdle: {"owner seat idle"}},
			HaltTexts:    []string{"in use elsewhere"}}}
	}
	events := &eventList{}
	req := queueReq(t, "worker")
	req.OnEvent = func(e runner.Event) { events.add(e.Type) }
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := schema.Parse[schema.WorkerOut](json.RawMessage(res.Final)); err != nil || w.Summary != "queue task done" {
		t.Fatalf("final %s: %v", res.Final, err)
	}
	typed := strings.Join(fm.TypedInto(ownerSession), "|")
	if !strings.Contains(typed, "continue") {
		t.Fatalf("the seat was not told to continue: %s", typed)
	}
	// The one /new is the ordinary reset before a stage starts; none may follow the error.
	if i := strings.Index(typed, "continue"); i < 0 || strings.Contains(typed[:i][regexp.MustCompile(anyOpeningLine()).FindStringIndex(typed)[0]:], "/new") || strings.Contains(typed[i:], "/new") {
		t.Fatalf("a restart (/new) was typed after the error; the job must carry on in the same session: %s", typed)
	}
	var recovered, restarted bool
	for _, e := range events.snapshot() {
		recovered = recovered || e == "seat.session_recovered"
		restarted = restarted || e == "seat.session_restarted"
	}
	if !recovered || restarted {
		t.Fatalf("events %v: want seat.session_recovered and no seat.session_restarted", events.snapshot())
	}
}

// Nothing is typed to recover while a halt text or the in-use-elsewhere prompt shows.
func TestRecoverCountNeverAnswersAHaltPrompt(t *testing.T) {
	prof := Freebuff()
	glitch := "Error\nYour session ended before this request started. Send your message again to start a new one."
	if got := recoverCount(prof, glitch); got != 1 {
		t.Fatalf("recoverCount = %d, want 1", got)
	}
	if got := recoverCount(prof, glitch+"\n"+glitch); got != 2 {
		t.Fatalf("two glitches = %d, want 2", got)
	}
	if got := recoverCount(prof, "Enter a coding task"); got != 0 {
		t.Fatalf("ordinary screen = %d, want 0", got)
	}
	for _, screen := range []string{
		"Your paid session is in use elsewhere. Take over to move it here\n" + glitch,
		glitch + "\nPress ENTER to login",
	} {
		if got := recoverCount(prof, screen); got != 0 {
			t.Fatalf("recoverCount = %d on %q: nothing may be typed there", got, screen)
		}
	}
}

// A nudge reads like a person wrote it: no time of day, no counter, and never the same text twice in a row,
// with the wordings a Freebuff profile carries today.
func TestQueueNudgeIsPlainAndNeverTwiceInARow(t *testing.T) {
	a := &Adapter{}
	prof := Profile{QueueFile: "/q/fb-1.md", NudgeTexts: []string{"do this task: {queue}", "can you do this task? {queue}"}}
	stamp := regexp.MustCompile(`\d\d:\d\d|reminder`)
	last := ""
	for stage := int64(1); stage <= 12; stage++ {
		got := a.queueNudge(prof, stage, "fb-1").NudgeText
		if stamp.MatchString(got) {
			t.Fatalf("the nudge carries a clock or a counter: %q", got)
		}
		if !strings.Contains(got, "/q/fb-1.md") || got == last {
			t.Fatalf("stage %d: %q (last %q)", stage, got, last)
		}
		last = got
	}
	// A profile with no wordings of its own rotates the built-in ones, also with no suffix.
	last = ""
	for stage := int64(1); stage <= 6; stage++ {
		got := a.queueNudge(Profile{QueueFile: "/q/x.md"}, stage, "fb-9").NudgeText
		if stamp.MatchString(got) || got == last {
			t.Fatalf("built-in wording, stage %d: %q (last %q)", stage, got, last)
		}
		last = got
	}
}

// Debug mode records everything a queue seat was typed and shown, in the stage folder; off, it writes nothing.
func TestQueueSeatTraceRecordsEverythingWhenDebugIsOn(t *testing.T) {
	for _, on := range []bool{true, false} {
		a, fm, queue := queueSeat(t, "react")
		a.Debug = func(context.Context) bool { return on }
		a.Profiles = func(context.Context) map[string]Profile {
			return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(150 * time.Millisecond)}}
		}
		req := queueReq(t, "worker")
		if _, err := a.Run(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(req.StageDir, TraceFile))
		if !on {
			if err == nil {
				t.Fatalf("debug mode is off but a trace was written: %s", raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("debug mode is on but there is no trace: %v", err)
		}
		kinds := map[string]int{}
		var typed []string
		var notes []string
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var rec struct {
				Kind string   `json:"kind"`
				Text string   `json:"text"`
				Keys []string `json:"keys"`
				T    string   `json:"t"`
			}
			if err := json.Unmarshal([]byte(line), &rec); err != nil || rec.T == "" {
				t.Fatalf("a trace line is not JSON with a time: %q (%v)", line, err)
			}
			kinds[rec.Kind]++
			switch rec.Kind {
			case "typed":
				typed = append(typed, rec.Text)
			case "note":
				notes = append(notes, rec.Text)
			}
		}
		if kinds["typed"] == 0 || kinds["keys"] == 0 || kinds["screen"] == 0 || kinds["note"] == 0 {
			t.Fatalf("the trace is missing a kind of record: %v", kinds)
		}
		want := regexp.MustCompile("^" + anyOpeningLine()) // the fake seat answers the built-in lines
		if len(typed) == 0 || !want.MatchString(typed[0]) {
			t.Fatalf("the nudge text was not recorded in full: %q", typed)
		}
		if typedLog := strings.Join(fm.TypedInto(ownerSession), "|"); !want.MatchString(typedLog) {
			t.Fatalf("the trace changed what was sent: %q", typedLog)
		}
		if !strings.Contains(strings.Join(notes, "\n"), "nudging:") {
			t.Fatalf("no decision note for the nudge: %q", notes)
		}
	}
}

// limitQueueSeat builds a queue-seat adapter on the in-memory script seat and a fresh store.
func limitQueueSeat(t *testing.T, history string, now time.Time, plan ...string) (*Adapter, *scriptSeat, *store.Store) {
	t.Helper()
	old := resetSettle
	resetSettle = 20 * time.Millisecond
	t.Cleanup(func() { resetSettle = old })
	queue := filepath.Join(t.TempDir(), "seat.md")
	if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	fm := newScriptSeat(ownerSession, queue, history, plan...)
	db, err := store.Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	prof := Freebuff()
	prof.Home = "home-shared"
	prof.TmuxSession, prof.QueueFile = ownerSession, queue
	prof.NudgeWait = Duration(50 * time.Millisecond)
	prof.ModelWait = Duration(10 * time.Millisecond)
	a := &Adapter{
		Store:    db,
		Clock:    func() time.Time { return now },
		Mux:      func(context.Context) (mux.Multiplexer, error) { return fm, nil },
		Profiles: func(context.Context) map[string]Profile { return map[string]Profile{"q": prof} },
		Board:    &runner.SeatBoard{},
		Poll:     5 * time.Millisecond,
		NudgeGap: time.Millisecond,
	}
	return a, fm, db
}

// adoptQueueStage seeds the stage's queue state so runQueue adopts the stage and polls at once.
func adoptQueueStage(t *testing.T, req runner.Request, nudges int) queueState {
	t.Helper()
	task := filepath.Join(t.TempDir(), "task.md")
	if err := os.WriteFile(task, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := queueState{Session: ownerSession, QueueFile: task, TaskFile: task, Profile: "q", Marker: "cw-1",
		Nudges: nudges, Engaged: nudges > 0, Result: filepath.Join(req.StageDir, queueDirName, ResultFile)}
	if err := writeQueueState(req.StageDir, st); err != nil {
		t.Fatal(err)
	}
	return st
}

// R1: through runQueue, a refusal records the home and model used up and returns the job to the
// queue; the seat is not nudged, no seat_blocked notice or strike follows, and nothing counts as a
// failed try.
func TestLimitQueueRefusalRecordsHomeAndModel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		text   string
		reason string
		until  time.Duration
	}{
		{"hours", limitHoursText + " It resets in about 3 hours.", store.RefusalHours, 3 * time.Hour},
		{"daily", limitDaily5h, store.RefusalDailyLimit, 5 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
			a, fm, db := limitQueueSeat(t, "│ "+tc.text+" │\n", now)
			req := queueReq(t, "worker")
			req.SeatModel = "Fake Model Fast"
			adoptQueueStage(t, req, 1)
			events := &eventList{}
			req.OnEvent = func(e runner.Event) { events.add(e.Type) }
			res, err := a.Run(context.Background(), req)
			if !res.Incomplete {
				t.Errorf("result = %+v, want incomplete", res)
			}
			var re *runner.Error
			if !errors.As(err, &re) || re.Class != runner.ErrSeatBusy {
				t.Fatalf("err = %v, want a seat_busy error that puts the job back in the queue", err)
			}
			if st, ok := readQueueState(req.StageDir); !ok || !st.Cancelled {
				t.Errorf("queue state = %+v (ok %v), want cancelled", st, ok)
			}
			typed := fm.typedLog()
			if strings.Contains(typed, "<Enter>") || strings.Contains(typed, req.StageDir) {
				t.Fatalf("a refused seat was nudged: %q", typed)
			}
			for _, ev := range events.snapshot() {
				if ev == "seat.nudged" || ev == "seat.refused" {
					t.Errorf("refusal event %q: %v", ev, events.snapshot())
				}
			}
			if n, ok := a.Board.Get(42); ok && n.Kind == runner.SeatBlocked {
				t.Fatalf("a refusal raised SeatBlocked: %q", n.Message)
			}
			if rests, err := db.SeatRests(context.Background()); err != nil || len(rests) != 0 {
				t.Fatalf("seat rests = %+v (err %v), want none", rests, err)
			}
			rows, err := db.ListHomeUsedUp(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 {
				t.Fatalf("home used up = %+v, want one record", rows)
			}
			rec := rows[0]
			if rec.Home != "home-shared" || !store.HomeModelMatches(rec.Model, "Fake Model Fast") || rec.Reason != tc.reason {
				t.Errorf("record = %+v, want home home-shared, model Fake Model Fast, reason %q", rec, tc.reason)
			}
			if rec.Until != now.Add(tc.until).UnixMilli() {
				t.Errorf("record until = %v, want in %v", time.UnixMilli(rec.Until).Sub(now), tc.until)
			}
		})
	}
}

// R9: "Your free session ended, so the agent stopped here." is the end of the seat's session and not
// a refusal. AF records nothing against the home, model or seat, sends no nudge, raises no notice or
// strike, clears the board notice and re-queues the job. It acts from the first poll with zero
// nudges sent.
func TestLimitSessionEnded(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	checkEnded := func(t *testing.T, a *Adapter, db *store.Store, req runner.Request) {
		t.Helper()
		if st, ok := readQueueState(req.StageDir); !ok || !st.Cancelled {
			t.Errorf("queue state = %+v (ok %v), want cancelled", st, ok)
		}
		if _, ok := a.Board.Get(req.Job.Stage); ok {
			t.Errorf("board notice still set after the session ended")
		}
		rows, err := db.ListHomeUsedUp(context.Background())
		if err != nil || len(rows) != 0 {
			t.Errorf("home used up = %+v (err %v), want none", rows, err)
		}
		rests, err := db.SeatRests(context.Background())
		if err != nil || len(rests) != 0 {
			t.Errorf("seat rests = %+v (err %v), want none", rests, err)
		}
		state, err := db.GetSeatModelState(context.Background(), req.Backend.Name)
		if err != nil || !state.Reclaim || state.RefusedModel != "" {
			t.Errorf("seat model state = %+v (err %v), want reclaim and no refusal", state, err)
		}
	}

	t.Run("first poll with zero nudges", func(t *testing.T) {
		a, fm, db := limitQueueSeat(t, "│ "+limitEndedText+" │\n", now)
		req := queueReq(t, "worker")
		adoptQueueStage(t, req, 0)
		a.Board.Set(runner.SeatNotice{Stage: req.Job.Stage, Kind: runner.SeatBlocked, Message: "stale notice"})
		res, err := a.Run(context.Background(), req)
		if !res.Incomplete {
			t.Errorf("result = %+v, want incomplete", res)
		}
		var re *runner.Error
		if !errors.As(err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
			t.Fatalf("err = %v, want a seat_busy error saying the free session ended", err)
		}
		if typed := fm.typedLog(); typed != "" {
			t.Fatalf("the session-ended screen got input from the first poll: %q", typed)
		}
		checkEnded(t, a, db, req)
	})

	t.Run("after a nudge", func(t *testing.T) {
		a, fm, db := limitQueueSeat(t, "", now, "ended")
		req := queueReq(t, "worker")
		adoptQueueStage(t, req, 0)
		res, err := a.Run(context.Background(), req)
		if !res.Incomplete {
			t.Errorf("result = %+v, want incomplete", res)
		}
		var re *runner.Error
		if !errors.As(err, &re) || re.Class != runner.ErrSeatBusy || !strings.Contains(re.Msg, "free session ended") {
			t.Fatalf("err = %v, want a seat_busy error saying the free session ended", err)
		}
		if typed := fm.typedLog(); strings.Contains(typed, "continue") || strings.Contains(typed, "please go on") {
			t.Fatalf("an ended session was nudged again: %q", typed)
		}
		checkEnded(t, a, db, req)
	})
}

// turnedAway says the stage was handed back with the attempt kept, as for a busy seat.
func turnedAway(err error) bool {
	var re *runner.Error
	return errors.As(err, &re) && re.Class == runner.ErrSeatBusy
}

// failedCaptureMux is a transport whose screen cannot be read.
type failedCaptureMux struct {
	mux.Multiplexer
}

func (failedCaptureMux) Capture(context.Context, string, int) (string, error) {
	return "", errors.New("capture failed")
}

// A job (stage id from jobStageBase up) on a blank screen or a screen that cannot be read is a fault
// of the seat: it is given up on at once and never waits for the idle limit.
func TestJobBlankScreenIsNotIdle(t *testing.T) {
	const jobStage = int64(1) << 50
	prof := func(queue string) Profile {
		return Profile{TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(time.Minute), Idle: Duration(30 * time.Second),
			HaltTexts: []string{"in use elsewhere"}}
	}
	check := func(t *testing.T, a *Adapter, req runner.Request) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		start := time.Now()
		o := get(t, runAsync(a, ctx, req))
		elapsed := time.Since(start)
		if !errors.Is(o.err, ErrGaveUp) {
			t.Fatalf("job on an unreadable screen: err = %v, want ErrGaveUp", o.err)
		}
		var re *runner.Error
		if !errors.As(o.err, &re) || re.Class != runner.ErrCrash || !o.res.Incomplete {
			t.Fatalf("result = %+v, err = %v, want an incomplete seat fault", o.res, o.err)
		}
		if elapsed > time.Second {
			t.Fatalf("job on an unreadable screen returned after %s, want it given up at once", elapsed)
		}
	}
	t.Run("blank screen", func(t *testing.T) {
		fm := &mux.Fake{}
		t.Cleanup(fm.KillAll)
		queue := filepath.Join(t.TempDir(), "seat.md")
		if err := os.WriteFile(queue, []byte("# The owner's brief\n\nKeep this.\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(t.TempDir(), "blank.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '\\f'\nsleep 60\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := fm.Create(context.Background(), mux.Spec{Name: ownerSession, Argv: []string{"/bin/sh", script},
			Env: []string{"QUEUE_FILE=" + queue, "PATH=/usr/bin:/bin"}}); err != nil {
			t.Fatal(err)
		}
		a := &Adapter{
			Mux:      func(context.Context) (mux.Multiplexer, error) { return fm, nil },
			Profiles: func(context.Context) map[string]Profile { return map[string]Profile{"q": prof(queue)} },
			Instance: "test-instance",
			Board:    &runner.SeatBoard{},
			Poll:     5 * time.Millisecond,
			NudgeGap: time.Millisecond,
		}
		req := queueReq(t, "worker")
		req.Job.Stage = jobStage
		check(t, a, req)
	})
	t.Run("failed capture", func(t *testing.T) {
		a, fm, queue := queueSeat(t, "deaf")
		a.Mux = func(context.Context) (mux.Multiplexer, error) { return failedCaptureMux{fm}, nil }
		a.Profiles = func(context.Context) map[string]Profile { return map[string]Profile{"q": prof(queue)} }
		req := queueReq(t, "worker")
		req.Job.Stage = jobStage
		check(t, a, req)
	})
}
