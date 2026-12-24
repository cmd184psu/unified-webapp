package seat

// Queue mode (AF-11b): a seat the owner runs by hand in their own terminal session (the
// deepseek4 / freebuff-beam seats), working from a queue file. agentflow never starts, kills
// or sandboxes that session. It writes the stage's task into the queue file as a marked block,
// nudges the seat with one short line (naming the task file, Enter, a pause, Enter), and reads
// the seat's RESULT.json like any other seat. A profile with tmux_session set is a queue seat.
//
// This is the only path on which agentflow types into a session it did not start, and only
// once the owner has configured such a profile. A halt text on the screen (a login, a "take
// over" prompt) stops all typing and lists the stage as needing attention instead.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
)

// Queue-mode defaults.
const (
	DefaultNudgeText = "do this task: {queue}"
	defaultNudgeWait = 60 * time.Second
	maxNudges        = 3
	queueStateFile   = "queue-seat.json"
	queueDirName     = "queue"
	// rejectedResultsKept is how many RESULT.rejected.*.json files a stage keeps.
	rejectedResultsKept = 2
)

// queueState is what a queue seat keeps in the stage dir, so a restart adopts the stage.
type queueState struct {
	Session   string `json:"session"`
	QueueFile string `json:"queue_file"`
	// TaskFile holds this round's task and nothing else; the nudge names it. The queue file only
	// points at it.
	TaskFile  string    `json:"task_file,omitempty"`
	Result    string    `json:"result"`
	Profile   string    `json:"profile"`
	Nudges    int       `json:"nudges"`
	LastNudge time.Time `json:"last_nudge"`
	// Engaged: the screen changed after a nudge, so the seat took the task; no more nudges.
	Engaged   bool `json:"engaged"`
	Questions int  `json:"questions"`
	// Cancelled: the stage was cancelled; its block is gone from the queue file.
	Cancelled bool `json:"cancelled"`
	// Round identifies the prompt this round of the stage was started for. A corrective follow-up reuses the stage
	// directory with a new prompt and so starts a fresh round; a restart brings the same prompt and adopts the stage.
	Round string `json:"round,omitempty"`
	// Marker is the check word of the block written for this round.
	Marker string `json:"marker,omitempty"`
}

// promptRound is a short digest of the prompt a queue stage is run for.
func promptRound(req runner.Request) string {
	text := req.Message
	if req.PromptPath != "" {
		if b, err := os.ReadFile(req.PromptPath); err == nil {
			text = string(b)
		}
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func readQueueState(stageDir string) (queueState, bool) {
	var s queueState
	if stageDir == "" {
		return s, false
	}
	b, err := os.ReadFile(filepath.Join(stageDir, queueStateFile))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

// queueMu serializes queue state writes: the run loop and a cancel both write the file.
var queueMu sync.Mutex

// saveQueueState writes the run loop's state, keeping a cancel written meanwhile.
func saveQueueState(stageDir string, s *queueState) error {
	queueMu.Lock()
	defer queueMu.Unlock()
	if cur, ok := readQueueState(stageDir); ok && cur.Cancelled {
		s.Cancelled = true
	}
	return writeQueueState(stageDir, *s)
}

func writeQueueState(stageDir string, s queueState) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := filepath.Join(stageDir, queueStateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(stageDir, queueStateFile))
}

// isQueue says the stage is worked by a queue seat.
func isQueue(stageDir string) bool {
	_, ok := readQueueState(stageDir)
	return ok
}

// expandPath resolves "~/x" against the server user's home; other paths must be absolute.
func expandPath(p string) (string, error) {
	if strings.HasPrefix(p, "~/") {
		return underHome(p)
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q must be absolute or start with ~/", p)
	}
	return filepath.Clean(p), nil
}

func writeKeepingMode(file, text string) error {
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(file); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".agentflow-tmp"
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// maxSeatBlock is the most a queue seat is handed. A seat's file reader cuts a file off at
// about 50,000 characters and a model may not ask for the rest.
const maxSeatBlock = 40 << 10

// checkWord is the word at the end of a block, which the result must repeat.
func checkWord(round string) string { return "cw-" + round[:8] }

// checkEndMarker refuses a finished result that does not repeat the block's check word. A block
// written before check words has none, and a question or a blocked report need not carry it.
func checkEndMarker(want string, rep seatkit.Report) error {
	if want == "" || rep.Status != seatkit.StatusDone || strings.TrimSpace(rep.EndMarker) == want {
		return nil
	}
	return fmt.Errorf("end_marker is missing or wrong: read the whole task to its last line, then copy the check word given there")
}

// queueTask is the block written into the queue file: how to report, where to work, and the stage
// prompt. How to report comes first because a seat's file reader cuts a long block off, and a seat
// that never reads that section writes no result.
func queueTask(req runner.Request, result string, sent ...int) (string, error) {
	prompt := req.Message
	if req.PromptPath != "" {
		b, err := os.ReadFile(req.PromptPath)
		if err != nil {
			return "", fmt.Errorf("read the stage prompt: %w", err)
		}
		prompt = string(b)
	}
	var b strings.Builder
	b.WriteString(BuildStageMessage(req, result, sent...))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "Write your result to the file `%s`: the task is not done until that file exists. ", result)
	b.WriteString("This holds even where the text further down says to answer with the JSON as your final message or to modify no file. ")
	b.WriteString("The last line of this task gives a check word. Put it in your result as \"end_marker\", so read to the end.")
	b.WriteString("\nNever delete or undo work: no rm, git rm, reset, checkout, restore, clean or stash. ")
	b.WriteString("If your task itself requires removing a file, use `safedelete <absolute path>`, then again with `--apply --yes`.")
	b.WriteString(seatkit.Instructions(req.Role, result))
	b.WriteString("\n---\n\n")
	fmt.Fprintf(&b, "Work only in the directory `%s` (a git worktree agentflow made for this task).", req.Workdir)
	if req.Role != "worker" && req.Role != "cleanup" {
		b.WriteString(" Do not change any file there: this is a review.")
	}
	b.WriteString("\n\n")
	b.WriteString(prompt)
	fmt.Fprintf(&b, "\n\n---\nEnd of this task. Check word: `%s`\n", checkWord(promptRound(req)))
	return b.String(), nil
}

// screenHasResultJSON reports whether screen contains a JSON object that parses as a stage result.
func screenHasResultJSON(screen string) bool {
	for i := 0; i < len(screen); i++ {
		if screen[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(screen[i:]))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			continue
		}
		if _, err := seatkit.ParseReport(raw); err == nil {
			return true
		}
	}
	return false
}

// nudgeWithResult makes the nudge text carry the stage's RESULT.json path.
func nudgeWithResult(prof Profile, result string) Profile {
	if result != "" && !strings.Contains(prof.NudgeText, result) {
		prof.NudgeText = strings.TrimSpace(prof.NudgeText) + " " + result
	}
	return prof
}

// screenResultMessage is the attention notice for a seat whose screen shows a result but wrote no file.
func screenResultMessage(result, attach string) string {
	return fmt.Sprintf("The seat's screen shows a valid result but no %s was written; attach with `%s`", result, attach)
}

// nudgeWait is how long a nudged screen may stand still before the next nudge.
func nudgeWait(prof Profile) time.Duration {
	if prof.NudgeWait > 0 {
		return time.Duration(prof.NudgeWait)
	}
	return defaultNudgeWait
}

func (a *Adapter) nudgeGap() time.Duration {
	if a.NudgeGap > 0 {
		return a.NudgeGap
	}
	return 2 * time.Second
}

// builtinNudges are the wordings a queue seat gets when its profile names none. Each names the
// file: a seat starts every task in a fresh chat and remembers no queue.
var builtinNudges = [...]string{DefaultNudgeText, "can you do this task? {queue}", "please take a look at {queue}"}

// QueueNudge rotates the built-in reminder while keeping explicit profile instructions verbatim.
func QueueNudge(prof Profile, sent int) Profile {
	if prof.NudgeText != "" {
		return prof
	}
	prof.NudgeText = builtinNudges[sent%len(builtinNudges)]
	return prof
}

// seatBusy reports whether the seat's screen, in its last thirty non-blank lines, shows one of the profile's busy texts.
func seatBusy(prof Profile, screen string) bool {
	if len(prof.BusyTexts) == 0 {
		return false
	}
	var lines []string
	for _, l := range strings.Split(screen, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	tail := strings.Join(lines, "\n")
	for _, b := range prof.BusyTexts {
		if b != "" && strings.Contains(tail, b) {
			return true
		}
	}
	return false
}

// nudgeMemory is what the adapter remembers of its nudges: the recent texts typed into each session, when each session
// was last nudged (within the hour), and when any session was. With NudgeLoad and NudgeSave it is kept across restarts.
type nudgeMemory struct {
	Loaded bool                   `json:"-"`
	Texts  map[string][]string    `json:"texts"`
	At     map[string][]time.Time `json:"at"`
	Any    time.Time              `json:"any"`
}

const nudgeTextsKept = 8

// nudgeLoad reads the saved memory once. It is called with nudgeMu held.
func (a *Adapter) nudgeLoad() {
	if a.nudgeState.Loaded {
		return
	}
	a.nudgeState.Loaded = true
	if a.nudgeState.Texts == nil {
		a.nudgeState.Texts = map[string][]string{}
	}
	if a.nudgeState.At == nil {
		a.nudgeState.At = map[string][]time.Time{}
	}
	if a.NudgeLoad == nil {
		return
	}
	if b, err := a.NudgeLoad(); err == nil && len(b) > 0 {
		var m nudgeMemory
		if json.Unmarshal(b, &m) == nil {
			if m.Texts != nil {
				a.nudgeState.Texts = m.Texts
			}
			if m.At != nil {
				a.nudgeState.At = m.At
			}
			a.nudgeState.Any = m.Any
		}
	}
}

// nudgeSave writes the memory. It is called with nudgeMu held; a failure is not worth stopping a stage for.
func (a *Adapter) nudgeSave() {
	if a.NudgeSave == nil {
		return
	}
	if b, err := json.Marshal(a.nudgeState); err == nil {
		_ = a.NudgeSave(b)
	}
}

// queueNudge is the nudge for one stage: a wording chosen from the profile's alternatives by stage and
// attempt, with the queue file and stage id filled in. It never types the same text twice in a row into a
// session: it prefers a wording the session has not had lately, else the one it had longest ago. The text is
// plain on purpose, with no time of day or counter; only a profile with a single wording, asked twice in a
// row, gets a "(reminder N)" tail, since nothing else can tell the two apart.
func (a *Adapter) queueNudge(prof Profile, stage int64, sent int, session string) Profile {
	var wordings []string // in the order this stage and attempt would try them
	switch n := len(prof.NudgeTexts); {
	case n > 0:
		for i := 0; i < n; i++ {
			wordings = append(wordings, prof.NudgeTexts[(int(stage%int64(n))+sent+i)%n])
		}
	case prof.NudgeText == "":
		for i := range builtinNudges {
			wordings = append(wordings, builtinNudges[(sent+i)%len(builtinNudges)])
		}
	default:
		wordings = []string{prof.NudgeText}
	}
	// Every nudge names the task file: nothing else tells the seat where its task is.
	for i := range wordings {
		if !strings.Contains(wordings[i], "{queue}") {
			wordings[i] += ", it's in {queue}"
		}
	}
	fill := strings.NewReplacer("{queue}", prof.QueueFile, "{stage}", fmt.Sprint(stage))
	a.nudgeMu.Lock()
	defer a.nudgeMu.Unlock()
	a.nudgeLoad()
	recent := a.nudgeState.Texts[session]
	last := ""
	if len(recent) > 0 {
		last = recent[len(recent)-1]
	}
	age := func(t string) int { // index in recent (newest last); -1: not typed lately
		for i := len(recent) - 1; i >= 0; i-- {
			if recent[i] == t {
				return i
			}
		}
		return -1
	}
	text, best := "", len(recent)+1
	for _, w := range wordings {
		t := strings.TrimSpace(fill.Replace(w))
		if t == last {
			continue
		}
		if g := age(t); g < best {
			text, best = t, g
		}
	}
	if text == "" { // one wording only, and it was the last thing typed
		base := strings.TrimSpace(fill.Replace(wordings[0]))
		text = base
		for i := 1; age(text) >= 0; i++ {
			text = fmt.Sprintf("%s (reminder %d)", base, i)
		}
	}
	recent = append(recent, text)
	if len(recent) > nudgeTextsKept {
		recent = recent[len(recent)-nudgeTextsKept:]
	}
	a.nudgeState.Texts[session] = recent
	a.nudgeSave()
	prof.NudgeText = text
	return prof
}

// nudgeAllowed says whether a nudge to session may go now: not sooner than NudgeMinGap after the last nudge to any
// session, and not more than NudgeHourlyMax in an hour to this one. Both limits are off at zero.
func (a *Adapter) nudgeAllowed(session string) bool {
	a.nudgeMu.Lock()
	defer a.nudgeMu.Unlock()
	a.nudgeLoad()
	now := a.now()
	if a.NudgeMinGap > 0 && !a.nudgeState.Any.IsZero() && now.Sub(a.nudgeState.Any) < a.NudgeMinGap {
		return false
	}
	if a.NudgeHourlyMax > 0 {
		recent := 0
		for _, t := range a.nudgeState.At[session] {
			if now.Sub(t) < time.Hour {
				recent++
			}
		}
		if recent >= a.NudgeHourlyMax {
			return false
		}
	}
	return true
}

// noteNudge records a nudge that was typed.
func (a *Adapter) noteNudge(session string) {
	a.nudgeMu.Lock()
	defer a.nudgeMu.Unlock()
	a.nudgeLoad()
	now := a.now()
	a.nudgeState.Any = now
	keep := a.nudgeState.At[session][:0]
	for _, t := range a.nudgeState.At[session] {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	a.nudgeState.At[session] = append(keep, now)
	a.nudgeSave()
}

// nudge types the nudge text, Enter, waits, and presses Enter again, unless a halt text shows.
func (a *Adapter) nudge(ctx context.Context, m mux.Multiplexer, session string, prof Profile) error {
	_, err := a.nudgeResult(ctx, m, session, prof)
	return err
}

// nudgeResult is nudge with the delivery boundary: after the first Enter the
// submitted prompt has reached the session even if the later confirmation fails.
func (a *Adapter) nudgeResult(ctx context.Context, m mux.Multiplexer, session string, prof Profile) (NudgeResult, error) {
	if screen, err := m.Capture(ctx, session, 200); err != nil {
		return NudgeResult{}, err
	} else if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return NudgeResult{}, errHalted
	}
	text := prof.NudgeText
	if text == "" {
		text = DefaultNudgeText
	}
	text = strings.ReplaceAll(text, "{queue}", prof.QueueFile)
	if err := m.SendText(ctx, session, text); err != nil {
		return NudgeResult{}, err
	}
	result := NudgeResult{Typed: true}
	time.Sleep(200 * time.Millisecond) // some TUIs drop a key pressed in the same burst as a paste
	if err := m.SendKeys(ctx, session, "Enter"); err != nil {
		return result, err
	}
	result.Submitted = true
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	case <-time.After(a.nudgeGap()):
	}
	// The screen may have changed since the first Enter: a take-over or login prompt must not get a key.
	if screen, err := m.Capture(ctx, session, 200); err != nil {
		return result, err
	} else if halted(prof, screen) != "" || inUseHalt(prof, screen) {
		return result, errHalted
	} else if retryShown(prof, screen) {
		// A second Enter would press "retry" and lose the message just typed; the queue loop answers
		// the retry screen itself and gives the stage again.
		return result, nil
	}
	return result, m.SendKeys(ctx, session, "Enter")
}

// askedFiles are the files a seat's question names in needs_files; none when the report has no such list.
func askedFiles(report string) []runner.SeatFile {
	b, err := os.ReadFile(report)
	if err != nil {
		return nil
	}
	rep, err := seatkit.ParseReport(b)
	if err != nil {
		return nil
	}
	var files []runner.SeatFile
	if json.Unmarshal(rep.NeedsFiles, &files) != nil {
		return nil
	}
	return files
}

// ErrGaveUp marks a stage AF took away from a seat that could not do it, as opposed to one somebody stopped.
var ErrGaveUp = errors.New("seat given up on")

// gaveUp ends a stage as a failure of this seat: the attempt goes on, on another backend. Reporting it as a cancel
// threw the whole attempt away.
func gaveUp(format string, args ...any) (runner.Result, error) {
	return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrCrash, Msg: fmt.Sprintf(format, args...), Cause: ErrGaveUp}
}

// turnEndWait bounds how long an accepted result waits for the seat to finish its turn. A working seat's screen
// keeps moving (it counts the seconds), so one that has stood still for turnStillWait is only showing old text.
const turnEndWait = 5 * time.Minute

var turnStillWait = 10 * time.Second

// awaitTurnEnd waits for the working sign to go: the result file appears while the seat is still printing, and a
// seat handed back then turns away as busy whatever it is given next, a correction of this very reply included.
func (a *Adapter) awaitTurnEnd(ctx context.Context, m mux.Multiplexer, session string, prof Profile) {
	seen, moved, start := "", time.Now(), time.Now()
	for time.Since(start) < turnEndWait {
		screen, err := m.Capture(ctx, session, 200)
		if err != nil || ReadScreenState(prof, screen) != ScreenStateWorking {
			return
		}
		if screen != seen {
			seen, moved = screen, time.Now()
		} else if time.Since(moved) >= turnStillWait {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.poll()):
		}
	}
}

// runQueue works a stage through a queue seat.
func (a *Adapter) runQueue(ctx context.Context, m mux.Multiplexer, req runner.Request, profName string, prof Profile) (runner.Result, error) {
	stage := req.Job.Stage
	defer a.hold(prof.TmuxSession, stage)()
	// A seat that is resting after a refusal takes no new stage until its rest ends.
	if info := a.refusalRest(prof.TmuxSession); info != nil && a.now().Before(info.until) {
		return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrSeatBusy, Msg: fmt.Sprintf("seat %s is resting after a refusal until %s; the stage is re-picked", prof.TmuxSession, info.until.Format(time.RFC3339))}
	}
	// A seat that is resting after showing the in-use-elsewhere text takes no new stage until its rest ends.
	if until, ok := a.inUseRest(prof.TmuxSession); ok && a.now().Before(until) {
		return runner.Result{Incomplete: true, ErrClass: runner.ErrSeatInUse}, &runner.Error{Class: runner.ErrSeatInUse, Msg: fmt.Sprintf("seat %s is resting after being in use elsewhere until %s", prof.TmuxSession, until.Format(time.RFC3339))}
	}
	if a.Debug != nil && a.Debug(ctx) && req.StageDir != "" {
		if tm := newTraceMux(m, filepath.Join(req.StageDir, TraceFile), prof.TmuxSession); tm != nil {
			m = tm
			traceNote(m, fmt.Sprintf("stage %d starts on session %s (profile %s, effort %d)", stage, prof.TmuxSession, profName, req.Job.Effort))
		}
	}
	endedHandled, endedRestarts := 0, 0
	retryHandled, retries := false, 0
	var retryAt time.Time
	recoverHandled, recovers := 0, 0
	stageResetDone := false
	contextResetDone := false
	st, have := readQueueState(req.StageDir)
	if have && st.Cancelled {
		return gaveUp("this stage was already given up on seat %s (rejected results or no result)", prof.TmuxSession)
	}
	if a.Store != nil {
		_, _ = a.Store.ClearInUseSeatRest(ctx, req.Backend.Name, req.Model)
	}
	a.clearInUseRest(prof.TmuxSession)
	round := promptRound(req)
	if have && st.Round != "" && st.Round != round {
		// The engine is sending this stage a corrective follow-up: start a fresh round,
		// instead of adopting a stage that has already given its answer.
		have = false
	}
	if !have {
		dir, err := filepath.Abs(filepath.Join(req.StageDir, queueDirName))
		if err != nil {
			return failed(runner.ErrCrash, "seat: stage dir", err)
		}
		result := filepath.Join(dir, ResultFile)
		body, err := queueTask(req, result, a.messageSendCount(prof.TmuxSession))
		if err != nil {
			return failed(runner.ErrCrash, "seat: "+err.Error(), err)
		}
		// Refused before the seat is touched: it goes to a backend that can take it.
		if len(body) > maxSeatBlock {
			msg := fmt.Sprintf("seat: the task is %d KiB, over the %d KiB a seat reads in one go", len(body)>>10, maxSeatBlock>>10)
			return failed(runner.ErrContext, msg, errors.New(msg))
		}
		if screen, err := m.Capture(ctx, prof.TmuxSession, 200); err == nil {
			if ReadScreenState(prof, screen) == ScreenStateWorking {
				// A working seat takes no task: write nothing (no block, no state) so the
				// engine re-picks the stage later.
				return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrSeatBusy, Msg: fmt.Sprintf("seat %s looks busy (its screen shows a working sign); the stage is re-picked later", prof.TmuxSession)}
			}
			if IdleState(prof, screen) && !inUseHalt(prof, screen) {
				// Before a stage, an idle seat always gets /new (D2/AC2); the
				// ContextUseLimit gate applies only to between-message resets.
				if rerr := resetToIdle(ctx, m, prof.TmuxSession, prof, true); rerr != nil {
					if ctx.Err() != nil {
						return a.queueStopped(ctx, req.StageDir)
					}
				} else {
					stageResetDone = true
					if prof.ContextUseLimit > 0 {
						if use, ok := ContextUse(prof, screen); ok && use > prof.ContextUseLimit {
							contextResetDone = true
						}
					}
				}
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return failed(runner.ErrCrash, "seat: stage dir", err)
		}
		st = queueState{Session: prof.TmuxSession, Result: result, Profile: profName, Round: round, Marker: checkWord(round)}
		_ = os.Remove(st.Result)
		if !a.AllowMessage(st.Session, body) {
			return failed(runner.ErrCrash, "seat: recent message refused", nil)
		}
		st.TaskFile = filepath.Join(dir, "TASK-"+st.Marker+".md")
		if err := os.WriteFile(st.TaskFile, []byte(body), 0o600); err != nil {
			return failed(runner.ErrCrash, "seat: write the task file: "+err.Error(), err)
		}
		if err := saveQueueState(req.StageDir, &st); err != nil {
			return failed(runner.ErrCrash, "seat: "+err.Error(), err)
		}
		if req.OnEvent != nil {
			req.OnEvent(runner.Event{Type: "seat.queued", Text: fmt.Sprintf("task written to %s for session %s", st.TaskFile, st.Session)})
		}
	} else if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "seat.adopted", Text: "queue seat " + st.Session + " adopted"})
	}
	if st.TaskFile != "" {
		prof.QueueFile = st.TaskFile // what "{queue}" in a nudge names
	}
	board := a.Board
	if board == nil {
		board = &runner.SeatBoard{}
	}
	attach := m.AttachCommand(st.Session)
	resDir := filepath.Dir(st.Result)
	finish := func() {
		board.Clear(stage)
	}
	notice := func(kind, msg string) {
		if n, ok := board.Get(stage); ok && n.Kind == kind && n.Message == msg {
			return
		}
		traceNote(m, "notice "+kind+": "+msg)
		if kind == runner.SeatBlocked {
			// Keep what the seat was showing when it was marked blocked, so the cause can be read later.
			if scr, err := m.Capture(ctx, st.Session, 60); err == nil {
				_ = os.WriteFile(filepath.Join(req.StageDir, "blocked-screen.txt"), []byte(scr), 0o600)
				if req.OnEvent != nil {
					req.OnEvent(runner.Event{Type: "seat.blocked_screen", Text: lastLines(scr, 12)})
				}
			}
		}
		board.Set(runner.SeatNotice{Stage: stage, Kind: kind, Message: msg, Since: a.now(), Session: st.Session, Attach: attach})
	}
	clearOwn := func(marker string) {
		if n, ok := board.Get(stage); ok && strings.Contains(n.Message, marker) {
			board.Clear(stage)
		}
	}
	lastScreen, lastChange := "", a.now()
	silent := false
	// reportedWrongShape remembers that the current wrong-shaped RESULT file has
	// already been answered, so a file that survives a poll is not answered again;
	// it is cleared when a later poll reads an accepted (or no) result file.
	reportedWrongShape := false
	var guarded time.Time
	for {
		// A review that changes what it is reviewing is stopped at once; the engine puts the
		// files back when the stage ends.
		if req.Damaged != nil && a.now().Sub(guarded) >= a.guardEvery() {
			guarded = a.now()
			if files := req.Damaged(ctx); len(files) > 0 {
				msg := fmt.Sprintf("The seat changed files while reviewing (%s) and was stopped. Attach with `%s`", strings.Join(files, ", "), attach)
				notice(runner.SeatBlocked, msg)
				a.stopSeat(ctx, m, st.Session, prof)
				st.Cancelled = true
				_ = writeQueueState(req.StageDir, st)
				return failed(runner.ErrCrash, "seat: "+msg, errors.New(msg))
			}
		}
		if rep, ok, err := readReport(resDir); err != nil {
			if rerr := os.Rename(st.Result, filepath.Join(resDir, fmt.Sprintf("RESULT.rejected.%d.json", a.now().UnixNano()))); rerr == nil {
				capRejectedResults(resDir)
				if rejectedResultCount(resDir) >= 2 {
					notice(runner.SeatBlocked, fmt.Sprintf("The seat wrote %d rejected RESULT files; attach with `%s`", rejectedResultCount(resDir), attach))
					a.stopSeat(ctx, m, st.Session, prof)
					st.Cancelled = true
					_ = writeQueueState(req.StageDir, st)
					if a.Board != nil {
						a.Board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("The seat wrote %d rejected RESULT files; attach with `%s`", rejectedResultCount(resDir), attach), Since: a.now(), Session: st.Session, Attach: attach})
					}
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s after %d rejected RESULT files; re-picking", st.Session, rejectedResultCount(resDir))})
					}
					return gaveUp("seat %s wrote %d results that could not be read", st.Session, rejectedResultCount(resDir))
				} else {
					notice(runner.SeatQuestion, fmt.Sprintf("The seat wrote an unreadable %s (%s); it was set aside. Attach with `%s`", st.Result, oneLine(err.Error()), attach))
				}
				if !reportedWrongShape {
					_ = m.SendText(ctx, st.Session, "agentflow could not read RESULT.json ("+oneLine(err.Error())+"); required shape: "+queueSchema(req.Role, st.Marker)+". Write it again as TASK.md describes.")
					_ = m.SendKeys(ctx, st.Session, "Enter")
					reportedWrongShape = true
				}
			}
		} else {
			reportedWrongShape = false
			if ok {
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatBlocked {
					board.Clear(stage)
				}
				switch rep.Status {
				case seatkit.StatusQuestion:
					st.Questions++
					st.Engaged = true // it has the task: never nudge it again
					_ = os.Rename(st.Result, filepath.Join(resDir, fmt.Sprintf("QUESTION.%d.json", st.Questions)))
					_ = os.WriteFile(filepath.Join(resDir, "QUESTION.open"), []byte(rep.Question), 0o600)
					_ = saveQueueState(req.StageDir, &st)
				default:
					final, ferr := seatkit.Final(req.Role, rep)
					if ferr == nil {
						ferr = checkEndMarker(st.Marker, rep)
					}
					if ferr != nil {
						if rerr := os.Rename(st.Result, filepath.Join(resDir, fmt.Sprintf("RESULT.rejected.%d.json", a.now().UnixNano()))); rerr == nil {
							capRejectedResults(resDir)
							if rejectedResultCount(resDir) >= 2 {
								notice(runner.SeatBlocked, fmt.Sprintf("agentflow rejected the seat's RESULT.json (%s). Attach with `%s`", oneLine(ferr.Error()), attach))
								a.stopSeat(ctx, m, st.Session, prof)
								st.Cancelled = true
								_ = writeQueueState(req.StageDir, st)
								if a.Board != nil {
									a.Board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("agentflow rejected the seat's RESULT.json (%s). Attach with `%s`", oneLine(ferr.Error()), attach), Since: a.now(), Session: st.Session, Attach: attach})
								}
								if req.OnEvent != nil {
									req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s after rejected RESULT.json; re-picking", st.Session)})
								}
								return gaveUp("seat %s wrote results AF rejected: %s", st.Session, oneLine(ferr.Error()))
							} else {
								notice(runner.SeatQuestion, fmt.Sprintf("agentflow rejected the seat's RESULT.json (%s). Attach with `%s`", oneLine(ferr.Error()), attach))
							}
							if !reportedWrongShape {
								_ = m.SendText(ctx, st.Session, "agentflow rejected RESULT.json: "+oneLine(ferr.Error())+"; required shape: "+queueSchema(req.Role, st.Marker)+". Write it again as TASK.md describes.")
								_ = m.SendKeys(ctx, st.Session, "Enter")
								reportedWrongShape = true
							}
						}
						break
					}
					_ = os.Rename(st.Result, filepath.Join(resDir, "RESULT.final.json"))
					a.awaitTurnEnd(ctx, m, st.Session, prof)
					finish()
					return runner.Result{Final: final}, nil
				}
			}
		}
		questionOpen := false
		if q, err := os.ReadFile(filepath.Join(resDir, "QUESTION.open")); err == nil {
			questionOpen = true
			msg := "The seat asks: " + oneLine(string(q))
			if n, ok := board.Get(stage); !ok || n.Kind != runner.SeatQuestion || n.Message != msg {
				board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatQuestion, Message: msg, Since: a.now(), Session: st.Session, Attach: attach,
					Question: string(q), Files: askedFiles(filepath.Join(resDir, fmt.Sprintf("QUESTION.%d.json", st.Questions)))})
			}
		}
		alive, err := m.Has(ctx, st.Session)
		switch {
		case err == nil && !alive:
			notice(runner.SeatQuestion, fmt.Sprintf("The seat's session %q is not running; agentflow never starts it. Start it, and the seat is nudged.", st.Session))
		case err == nil:
			clearOwn("is not running")
			screen, cerr := m.Capture(ctx, st.Session, 200)
			if cerr != nil {
				break
			}
			if inUseHalt(prof, screen) {
				login := a.seatInUseLogin(ctx, req, prof, HomeDir(req.StageDir))
				now := a.now()
				until := now.Add(a.seatInUseRestDuration(ctx))
				st.Cancelled = true
				_ = writeQueueState(req.StageDir, st)
				a.recordInUseRest(st.Session, until)
				if a.Store != nil {
					_, _ = a.Store.RestSeat(ctx, req.Backend.Name, req.Model, "in use: "+login, 1, now, until)
				}
				return runner.Result{Incomplete: true, ErrClass: runner.ErrSeatInUse}, &runner.Error{Class: runner.ErrSeatInUse, Msg: fmt.Sprintf("seat %s is in use elsewhere (%s); resting until %s, the stage is re-picked", st.Session, login, until.Format(time.RFC3339))}
			}
			if h := halted(prof, screen); h != "" {
				notice(runner.SeatQuestion, fmt.Sprintf("The seat shows %q and needs the owner; agentflow types nothing until it is gone. Attach with `%s`", h, attach))
				break
			}
			clearOwn("needs the owner")
			blockedNow := ""
			if bt := blockedText(prof, screen); bt != "" {
				blockedNow = bt
				notice(runner.SeatBlocked, fmt.Sprintf("The seat screen shows %q and needs the owner; attach with `%s`", bt, attach))
			}
			// Report the seat's screen state on every poll, with how long it has
			// been in that state, so the stage line and event stream reflect it.
			screenState := ReadScreenState(prof, screen)
			noResult := true
			if _, err := os.Stat(st.Result); err == nil {
				noResult = false
			}
			limit := a.idleThreshold(prof, req)
			if req.OnEvent != nil {
				text := string(screenState)
				switch screenState {
				case ScreenStateWorking:
					text = fmt.Sprintf("working for %d minutes", int(a.now().Sub(lastChange)/time.Minute))
				case ScreenStateIdle:
					if noResult {
						text = "idle with no result"
					}
				case ScreenStateRefused:
					text = "refused"
				}
				req.OnEvent(runner.Event{Type: "seat.state", Text: text})
			}
			// A refused screen (freebuff declined the message) cancels this queue task, re-picks the
			// stage without counting against it, records the strike count, and rests the seat.
			if ReadScreenState(prof, screen) == ScreenStateRefused {
				strike := RefusedStrike(screen)
				if strike <= 0 {
					strike = 1
				}
				reset := parseRefusalReset(screen, a.now())
				st.Cancelled = true
				_ = writeQueueState(req.StageDir, st)
				a.recordRefusalRest(st.Session, strike, reset, a.now())
				until := reset
				info := a.refusalRest(st.Session)
				finalStrike := strike
				if info != nil {
					if info.strike > 0 {
						finalStrike = info.strike
					}
					if !info.until.IsZero() {
						until = info.until
					}
				}
				// Bridge the refusal to the persistent store (FR4) so the Seats
				// page and the engine see the rest and it survives a restart.
				backend := req.Backend.Name
				model := req.Model
				if a.Store != nil {
					_, _ = a.Store.RestSeat(ctx, backend, model, "refused", finalStrike, a.now(), until)
				}
				for _, hook := range []interface{}{a.OnRefusalRest, a.OnRefusedRest, a.RefusalRestHook, a.RestSeatHook} {
					invokeRefusalRestHook(ctx, hook, st.Session, backend, model, finalStrike, until, a.now())
				}
				if a.Board != nil {
					a.Board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("%s refused the message (strike %d); resting until %s. Attach with `%s`", st.Session, strike, until.Format(time.RFC3339), attach), Since: a.now(), Session: st.Session, Attach: attach})
				}
				if req.OnEvent != nil {
					req.OnEvent(runner.Event{Type: "seat.refused", Text: fmt.Sprintf("%s refused the message (strike %d); resting until %s", st.Session, strike, until.Format(time.RFC3339))})
				}
				return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrSeatBusy, Msg: fmt.Sprintf("seat %s refused the message and rests until %s; the stage is re-picked", st.Session, until.Format(time.RFC3339))}
			}
			// The program stopped and asks for one Enter to start again ("This session was released"): press it
			// once and give the stage again, up to maxEndedRestarts times in a stage (UNIFIED-205).
			if !retryShown(prof, screen) {
				retryHandled = false
			} else if (!retryHandled || a.now().Sub(retryAt) >= 2*a.poll()) && noResult {
				// A retry screen that is up again two polls after it was answered is a new one (or the
				// answer did not clear it): answer it again, up to maxEndedRestarts times in a stage.
				retryHandled, retryAt = true, a.now()
				if retries >= maxEndedRestarts {
					notice(runner.SeatBlocked, fmt.Sprintf("%s asked to retry %d times in this stage; attach with `%s`", st.Session, retries, attach))
				} else if err := a.retryReleasedSession(ctx, m, st.Session, prof, stage, st.Result); err != nil {
					if ctx.Err() != nil {
						return a.queueStopped(ctx, req.StageDir)
					}
				} else {
					retries++
					st.Engaged, st.LastNudge = true, a.now()
					_ = saveQueueState(req.StageDir, &st)
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.session_retried", Text: fmt.Sprintf("%s was waiting to retry; pressed Enter and submitted the stage again (%d of %d)", st.Session, retries, maxEndedRestarts)})
					}
					if s, err := m.Capture(ctx, st.Session, 200); err == nil {
						screen = s
						lastScreen, lastChange = stillView(prof, s), a.now()
					}
				}
			}
			// The program refused the last message ("Your session ended before this request started") but the
			// session lives on: ask it to recover so the job it has carries on. Nothing is restarted or
			// resubmitted. A seat that keeps refusing is blocked after maxEndedRestarts.
			if n := recoverCount(prof, screen); st.Nudges == 0 || n < recoverHandled {
				recoverHandled = n
			} else if n > recoverHandled && noResult {
				if recovers >= maxEndedRestarts {
					recoverHandled = n
					notice(runner.SeatBlocked, fmt.Sprintf("%s refused the message %d times in this stage; attach with `%s`", st.Session, recovers, attach))
				} else if err := a.recoverSession(ctx, m, st.Session, prof); err != nil {
					if ctx.Err() != nil {
						return a.queueStopped(ctx, req.StageDir)
					}
				} else {
					recovers++
					st.LastNudge = a.now()
					_ = saveQueueState(req.StageDir, &st)
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.session_recovered", Text: fmt.Sprintf("%s refused the message; asked it to recover (%d of %d)", st.Session, recovers, maxEndedRestarts)})
					}
					if s, err := m.Capture(ctx, st.Session, 200); err == nil {
						screen = s
						lastScreen, lastChange = stillView(prof, s), a.now()
					}
					recoverHandled = n // the count that was answered: a refusal that comes straight back is a new one
				}
			}
			// The seat's session ended under a running stage: it sits at an idle prompt and will never write the
			// result. Start a new session and give it the stage again. The new session knows nothing of the stage,
			// so this is not a nudge and does not count against the nudge limit; a seat whose sessions keep ending
			// is blocked after maxEndedRestarts.
			if n := endedCount(prof, screen); st.Nudges == 0 || n < endedHandled {
				endedHandled = n
			} else if n > endedHandled && noResult {
				if endedRestarts >= maxEndedRestarts {
					endedHandled = n
					notice(runner.SeatBlocked, fmt.Sprintf("%s's session ended %d times in this stage; attach with `%s`", st.Session, endedRestarts, attach))
				} else if base, err := a.restartEndedSession(ctx, m, st.Session, prof, stage, st.Result); err != nil {
					if ctx.Err() != nil {
						return a.queueStopped(ctx, req.StageDir)
					}
				} else {
					endedHandled = base
					endedRestarts++
					st.Engaged, st.LastNudge = true, a.now()
					_ = saveQueueState(req.StageDir, &st)
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.session_restarted", Text: fmt.Sprintf("%s's session ended; started a new one and submitted the stage again (%d of %d)", st.Session, endedRestarts, maxEndedRestarts)})
					}
					if s, err := m.Capture(ctx, st.Session, 200); err == nil {
						screen = s
						lastScreen, lastChange = stillView(prof, s), a.now()
					}
				}
			}
			// Reset an idle seat to idle before a stage is given to it, and during
			// polling when its context use is over the limit.
			resetNow := false
			if st.Nudges == 0 && !stageResetDone && resetReady(prof, screen) {
				resetNow = true
				stageResetDone = true
			}
			highContext := false
			if prof.ContextUseLimit > 0 {
				if use, ok := ContextUse(prof, screen); ok && use > prof.ContextUseLimit {
					highContext = true
				}
			}
			if !resetNow && highContext && !contextResetDone && resetReady(prof, screen) {
				resetNow = true
				contextResetDone = true
			}
			if highContext && resetNow {
				contextResetDone = true
			}
			if !highContext {
				contextResetDone = false
			}
			if resetNow {
				if err := ResetToIdle(ctx, m, st.Session, prof); err != nil {
					if ctx.Err() != nil {
						return a.queueStopped(ctx, req.StageDir)
					}
				} else if s, err := m.Capture(ctx, st.Session, 200); err == nil {
					screen = s
				}
			}
			view := stillView(prof, screen)
			if view != lastScreen {
				if lastScreen != "" && st.Nudges > 0 && !st.Engaged {
					traceNote(m, fmt.Sprintf("the screen changed after nudge %d: treated as the seat taking the task (an error box looks the same)", st.Nudges))
					st.Engaged = true
					_ = saveQueueState(req.StageDir, &st)
					clearOwn("nudged")
				}
				lastScreen, lastChange = view, a.now()
				if req.OnEvent != nil {
					req.OnEvent(runner.Event{Type: "seat.screen"})
				}
				if silent {
					silent = false
					clearOwn("shown nothing new")
				}
			}
			if blockedNow == "" && rejectedResultCount(resDir) < 2 && st.Nudges < maxNudges {
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatBlocked {
					board.Clear(stage)
				}
			}
			// A screen change after a nudge only suggests the seat took the task: it may as well be an error
			// ("your session ended") or a puzzled reply. A seat that took it keeps changing its screen while it
			// works, so an engaged stage whose screen has stood still for the stall time with no result is
			// nudged again, within the same limits as any nudge.
			if st.Engaged && !questionOpen && a.EngagedStall > 0 && st.Nudges < maxNudges &&
				a.now().Sub(lastChange) >= a.EngagedStall && a.now().Sub(st.LastNudge) >= nudgeWait(prof) {
				st.Engaged = false
				_ = saveQueueState(req.StageDir, &st)
				if req.OnEvent != nil {
					req.OnEvent(runner.Event{Type: "seat.stalled", Text: fmt.Sprintf("%s showed nothing new for %s after a nudge and wrote no result; nudging again", st.Session, a.EngagedStall.Round(time.Second))})
				}
			}
			if st.Engaged || questionOpen {
				// An engaged seat that has had its nudges, reads idle, wrote no result and has stood
				// still for the idle limit is cancelled and re-picked, like one that never reacted.
				// Never while it reads working, has a question open or shows a halt.
				if st.Engaged && !questionOpen && st.Nudges >= maxNudges &&
					screenState == ScreenStateIdle && noResult && limit > 0 &&
					a.now().Sub(lastChange) >= limit {
					_ = resetToIdle(ctx, m, st.Session, prof, true)
					st.Cancelled = true
					_ = writeQueueState(req.StageDir, st)
					if a.Board != nil {
						a.Board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("%s cancelled after %s idle with no result; re-picking. Attach with `%s`", st.Session, limit.Round(time.Second), attach), Since: a.now(), Session: st.Session, Attach: attach})
					}
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s after %s idle with no result; re-picking", st.Session, limit.Round(time.Second))})
					}
					return gaveUp("seat %s was idle for %s with no result", st.Session, limit.Round(time.Second))
				}
				if st.Engaged && !questionOpen && a.EngagedStall > 0 && st.Nudges >= maxNudges && !silent && a.now().Sub(lastChange) >= a.EngagedStall {
					silent = true
					if screenHasResultJSON(screen) {
						notice(runner.SeatBlocked, screenResultMessage(st.Result, attach))
					} else {
						notice(runner.SeatBlocked, fmt.Sprintf("The seat was nudged %d times, took the task, then showed nothing new for %s and wrote no result; attach with `%s`", st.Nudges, a.EngagedStall.Round(time.Second), attach))
					}
				}
				if req.Budget > 0 && !silent && a.now().Sub(lastChange) >= req.Budget {
					silent = true
					if _, ok := board.Get(stage); !ok {
						notice(runner.SeatSilent, fmt.Sprintf("The seat has shown nothing new for %s; attach with `%s`", req.Budget.Round(time.Second), attach))
					}
				}
				break
			}
			if st.Nudges > 0 && a.now().Sub(st.LastNudge) < nudgeWait(prof) {
				break
			}
			if st.Nudges >= maxNudges {
				// After the profile's idle limit with no result, cancel and re-pick
				// the stage and reset the seat instead of leaving it blocked.
				if screenState == ScreenStateIdle && noResult && limit > 0 && a.now().Sub(lastChange) >= limit {
					_ = resetToIdle(ctx, m, st.Session, prof, true)
					st.Cancelled = true
					_ = writeQueueState(req.StageDir, st)
					if a.Board != nil {
						a.Board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("%s cancelled after %s idle with no result; re-picking. Attach with `%s`", st.Session, limit.Round(time.Second), attach), Since: a.now(), Session: st.Session, Attach: attach})
					}
					if req.OnEvent != nil {
						req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s after %s idle with no result; re-picking", st.Session, limit.Round(time.Second))})
					}
					return gaveUp("seat %s was idle for %s with no result", st.Session, limit.Round(time.Second))
				}
				if screenHasResultJSON(screen) {
					notice(runner.SeatBlocked, screenResultMessage(st.Result, attach))
				} else {
					notice(runner.SeatBlocked, fmt.Sprintf("The seat was nudged %d times and its screen never changed; attach with `%s`", st.Nudges, attach))
				}
				break
			}
			if seatBusy(prof, screen) {
				break // working on something, whoever gave it: wait until it is idle
			}
			if !a.nudgeAllowed(st.Session) {
				break // rate limited: the next poll tries again
			}
			traceNote(m, fmt.Sprintf("nudging: screen state %v, not busy, %d nudge(s) so far, last nudge %s ago, engaged=%v", screenState, st.Nudges, a.now().Sub(st.LastNudge).Round(time.Second), st.Engaged))
			if err := a.nudge(ctx, m, st.Session, nudgeWithResult(a.queueNudge(prof, stage, st.Nudges, st.Session), st.Result)); err != nil {
				if ctx.Err() != nil {
					return a.queueStopped(ctx, req.StageDir)
				}
				break
			}
			a.noteNudge(st.Session)
			st.Nudges++
			st.LastNudge = a.now()
			// A seat that is idle with no result gets at most one nudge before the
			// profile's limit cancels and re-picks it.
			if screenState == ScreenStateIdle && noResult && limit > 0 {
				st.Nudges = maxNudges
			}
			_ = saveQueueState(req.StageDir, &st)
			if req.OnEvent != nil {
				req.OnEvent(runner.Event{Type: "seat.nudged", Text: fmt.Sprintf("nudged %s (%d of %d)", st.Session, st.Nudges, maxNudges)})
			}
			// What the nudge itself put on the screen is the new baseline.
			if s, err := m.Capture(ctx, st.Session, 200); err == nil {
				lastScreen, lastChange = stillView(prof, s), a.now()
			}
		}
		select {
		case <-ctx.Done():
			return a.queueStopped(ctx, req.StageDir)
		case <-time.After(a.poll()):
		}
	}
}

// queueSchema is the shape a queue seat is shown when its report is refused: the role's shape
// with the check word of its task.
func queueSchema(role, marker string) string {
	shape := resultSchema(role)
	if marker == "" {
		return shape
	}
	return strings.Replace(shape, `"status":"done",`, `"status":"done","end_marker":"`+marker+`",`, 1)
}

// queueStopped ends a queue seat's call whose context is done: cancelled after a cancel,
// otherwise detached (the queue block stays and the next process adopts the stage).
func (a *Adapter) queueStopped(ctx context.Context, stageDir string) (runner.Result, error) {
	if st, ok := readQueueState(stageDir); ok && st.Cancelled {
		return runner.Result{Incomplete: true}, ctx.Err()
	}
	return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrDetached, Msg: "queue seat keeps the task", Cause: ctx.Err()}
}

// cancelQueue marks the stage cancelled and does nothing else: the owner's session is never
// touched.
func (a *Adapter) cancelQueue(stage int64, stageDir string) error {
	queueMu.Lock()
	st, ok := readQueueState(stageDir)
	if !ok {
		queueMu.Unlock()
		return nil
	}
	st.Cancelled = true
	err := writeQueueState(stageDir, st)
	queueMu.Unlock()
	if err != nil {
		return err
	}
	if a.Board != nil {
		a.Board.Clear(stage)
	}
	return nil
}

// rejectedResultCount counts RESULT.rejected.*.json files in the stage's result directory.
func rejectedResultCount(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "RESULT.rejected.") && strings.HasSuffix(name, ".json") {
			n++
		}
	}
	return n
}

// rejectedResultCap aliases for compatibility with callers/tests.
const (
	rejectedResultCap       = rejectedResultsKept
	maxRejectedResults      = rejectedResultsKept
	maxRejectedResultFiles  = rejectedResultsKept
	rejectedResultFilesKept = rejectedResultsKept
)

// capRejectedResults removes the oldest RESULT.rejected.*.json files in dir beyond
// rejectedResultsKept, returning the number kept.
func capRejectedResults(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	type item struct {
		name   string
		key    int64
		hasKey bool
	}
	var files []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "RESULT.rejected.") || !strings.HasSuffix(name, ".json") {
			continue
		}
		it := item{name: name}
		middle := strings.TrimPrefix(name, "RESULT.rejected.")
		middle = strings.TrimSuffix(middle, ".json")
		if n, err := strconv.ParseInt(middle, 10, 64); err == nil {
			it.key = n
			it.hasKey = true
		}
		files = append(files, it)
	}
	if len(files) <= rejectedResultsKept {
		return len(files)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].hasKey && files[j].hasKey {
			return files[i].key < files[j].key
		}
		return files[i].name < files[j].name
	})
	for i := 0; i < len(files)-rejectedResultsKept; i++ {
		_ = os.Remove(filepath.Join(dir, files[i].name))
	}
	return rejectedResultsKept
}

// Aliases for compatibility with callers/tests that use a different name.
func pruneRejectedResults(dir string) int   { return capRejectedResults(dir) }
func trimRejectedResults(dir string) int    { return capRejectedResults(dir) }
func capRejectedResultFiles(dir string) int { return capRejectedResults(dir) }

// refusalRest tracks a seat's refusal strikes and rest deadline in memory.
type refusalRest struct {
	strike int
	day    time.Time
	until  time.Time
}

var (
	refusalRestsMu sync.Mutex
	refusalRests   = map[*Adapter]map[string]*refusalRest{}
)

func (a *Adapter) refusalRest(session string) *refusalRest {
	refusalRestsMu.Lock()
	defer refusalRestsMu.Unlock()
	if refusalRests[a] == nil {
		refusalRests[a] = map[string]*refusalRest{}
	}
	return refusalRests[a][session]
}

func (a *Adapter) recordRefusalRest(session string, strike int, reset, now time.Time) {
	refusalRestsMu.Lock()
	defer refusalRestsMu.Unlock()
	if refusalRests[a] == nil {
		refusalRests[a] = map[string]*refusalRest{}
	}
	info := refusalRests[a][session]
	dayStart := midnightLocalStartSeat(now)
	if info == nil || !midnightLocalStartSeat(info.day).Equal(dayStart) {
		info = &refusalRest{strike: 0, day: dayStart}
	}
	if strike > info.strike {
		info.strike = strike
	} else {
		info.strike++
	}
	if info.strike >= 2 {
		info.until = midnightLocalNextSeat(now)
	} else {
		info.until = reset
	}
	refusalRests[a][session] = info
}

func midnightLocalStartSeat(now time.Time) time.Time {
	t := now.In(time.Local)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func midnightLocalNextSeat(now time.Time) time.Time {
	return midnightLocalStartSeat(now).Add(24 * time.Hour)
}

// parseRefusalReset scans screen for the first HH:MM or HH:MM:SS token and builds
// that time on now's local date. An unparseable or missing time, or a time not
// after now, falls back to the next midnight (the unparseable/missing case) or
// advances by 24 hours.
func parseRefusalReset(screen string, now time.Time) time.Time {
	re := regexp.MustCompile(`\b(\d{1,2}):(\d{2})(?::(\d{2}))?\b`)
	m := re.FindStringSubmatch(screen)
	if len(m) == 0 {
		return midnightLocalNextSeat(now)
	}
	hour, err1 := strconv.Atoi(m[1])
	minute, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return midnightLocalNextSeat(now)
	}
	second := 0
	if m[3] != "" {
		s, err := strconv.Atoi(m[3])
		if err != nil {
			return midnightLocalNextSeat(now)
		}
		second = s
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 {
		return midnightLocalNextSeat(now)
	}
	loc := time.Local
	t := now.In(loc)
	reset := time.Date(t.Year(), t.Month(), t.Day(), hour, minute, second, 0, loc)
	if !reset.After(now) {
		reset = reset.Add(24 * time.Hour)
	}
	return reset
}

// invokeRefusalRestHook calls a refusal-rest callback of any supported signature.
func invokeRefusalRestHook(ctx context.Context, hook interface{}, session, backend, model string, strike int, reset, now time.Time) {
	if hook == nil {
		return
	}
	v := reflect.ValueOf(hook)
	if v.Kind() != reflect.Func {
		return
	}
	t := v.Type()
	strs := []string{session, backend, model}
	si := 0
	args := make([]reflect.Value, t.NumIn())
	for i := 0; i < t.NumIn(); i++ {
		pt := t.In(i)
		if pt.Implements(reflect.TypeOf((*context.Context)(nil)).Elem()) {
			args[i] = reflect.ValueOf(ctx)
			continue
		}
		if pt == reflect.TypeOf("") {
			if si < len(strs) {
				args[i] = reflect.ValueOf(strs[si])
				si++
			} else {
				args[i] = reflect.ValueOf("")
			}
			continue
		}
		if pt.Kind() == reflect.Int || pt.Kind() == reflect.Int8 || pt.Kind() == reflect.Int16 || pt.Kind() == reflect.Int32 || pt.Kind() == reflect.Int64 {
			args[i] = reflect.ValueOf(strike).Convert(pt)
			continue
		}
		if pt == reflect.TypeOf(time.Time{}) {
			args[i] = reflect.ValueOf(reset)
			continue
		}
		// Unknown parameter: zero value.
		args[i] = reflect.Zero(pt)
	}
	defer func() { recover() }()
	v.Call(args)
}

// answerQueue types the owner's answer into the queue seat's session.
func (a *Adapter) answerQueue(ctx context.Context, stage int64, stageDir, text string) error {
	st, _ := readQueueState(stageDir)
	m, err := a.Mux(ctx)
	if err != nil {
		return err
	}
	prof, _ := a.profile(ctx, st.Profile)
	screen, err := m.Capture(ctx, st.Session, 200)
	if err != nil {
		return err
	}
	if h := halted(prof, screen); h != "" {
		return fmt.Errorf("seat: the session shows %q; answer it yourself with `%s`, agentflow types nothing there", h, m.AttachCommand(st.Session))
	}
	if err := m.SendText(ctx, st.Session, oneLine(text)); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	if err := m.SendKeys(ctx, st.Session, "Enter"); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(filepath.Dir(st.Result), "QUESTION.open"))
	if a.Board != nil {
		if n, ok := a.Board.Get(stage); ok && n.Kind == runner.SeatQuestion {
			a.Board.Clear(stage)
		}
	}
	return nil
}

// lastLines is the last n non-empty lines of a screen.
func lastLines(screen string, n int) string {
	var lines []string
	for _, l := range strings.Split(screen, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// hold records that a stage or job is on the session, until the returned release is called.
func (a *Adapter) hold(session string, stage int64) func() {
	a.heldMu.Lock()
	defer a.heldMu.Unlock()
	if a.held == nil {
		a.held = map[string][]int64{}
	}
	a.held[session] = append(a.held[session], stage)
	return func() {
		a.heldMu.Lock()
		defer a.heldMu.Unlock()
		if i := slices.Index(a.held[session], stage); i >= 0 {
			a.held[session] = slices.Delete(a.held[session], i, i+1)
		}
	}
}

// Holds reports whether a stage or job is running on the queue seat's session.
func (a *Adapter) Holds(session string) bool {
	a.heldMu.Lock()
	defer a.heldMu.Unlock()
	return len(a.held[session]) > 0
}

// heldByAnother reports whether something other than stage is running on the session.
func (a *Adapter) heldByAnother(session string, stage int64) bool {
	a.heldMu.Lock()
	defer a.heldMu.Unlock()
	return slices.ContainsFunc(a.held[session], func(s int64) bool { return s != stage })
}

// stopSeat presses Esc on a seat that is still working. Nothing is sent to a seat showing a halt.
func (a *Adapter) stopSeat(ctx context.Context, m mux.Multiplexer, session string, prof Profile) {
	screen, err := m.Capture(ctx, session, 200)
	if err != nil || halted(prof, screen) != "" || inUseHalt(prof, screen) || ReadScreenState(prof, screen) != ScreenStateWorking {
		return
	}
	_ = m.SendKeys(ctx, session, "Escape")
}

// stopCancelled stops the seat of a cancelled stage: cancelling only agentflow's side would leave
// the agent working on, with nothing watching what it does.
func (a *Adapter) stopCancelled(ctx context.Context, stage int64, stageDir string) {
	st, ok := readQueueState(stageDir)
	if !ok || st.Cancelled || a.heldByAnother(st.Session, stage) {
		return
	}
	prof, err := a.profile(ctx, st.Profile)
	if err != nil {
		return
	}
	if m, err := a.Mux(ctx); err == nil {
		a.stopSeat(ctx, m, st.Session, prof)
	}
}

func (a *Adapter) guardEvery() time.Duration {
	if a.GuardEvery > 0 {
		return a.GuardEvery
	}
	return 10 * time.Second
}
