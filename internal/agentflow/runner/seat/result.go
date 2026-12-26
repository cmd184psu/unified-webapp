package seat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
)

// takenResultFile is a result AF has read and accepted.
const takenResultFile = "RESULT.final.json"

// errNoCheckWord refuses a finished result that does not repeat the check word at the end of its task.
var errNoCheckWord = errors.New("end_marker is missing or wrong: read the whole task to its last line, then copy the check word given there")

// taskFileName is the file a round's task is written to. It comes from the other half of the round's digest, so that
// the name, which the seat is told first, does not give the check word away.
func taskFileName(round string) string { return "TASK-" + round[8:] + ".md" }

// checkWord is the word at the end of a block, which the result must repeat.
func checkWord(round string) string { return "cw-" + round[:8] }

// checkEndMarker refuses a finished result that does not repeat the block's check word. A block
// written before check words has none, and a question or a blocked report need not carry it.
func checkEndMarker(want string, rep seatkit.Report) error {
	if want == "" || rep.Status != seatkit.StatusDone || strings.TrimSpace(rep.EndMarker) == want {
		return nil
	}
	return errNoCheckWord
}

// takeResult moves a finished result away once the seat has ended its turn. A model looks its result over in the
// same turn, and one that finds the file gone searches the whole drive for it. What it corrected counts.
func (a *Adapter) takeResult(ctx context.Context, m mux.Multiplexer, form string, st queueState, prof Profile, final string) string {
	a.awaitTurnEnd(ctx, m, st.Session, prof)
	dir := filepath.Dir(st.Result)
	if rep, ok, err := readReport(dir); err == nil && ok && rep.Status == seatkit.StatusDone && checkEndMarker(st.Marker, rep) == nil {
		if corrected, err := seatkit.Final(form, rep); err == nil {
			final = corrected
		}
	}
	_ = os.Rename(st.Result, filepath.Join(dir, takenResultFile))
	return final
}

// putBackTaken makes a result that was taken but not recorded readable again. A restart between
// the two left the stage waiting for a result it already had.
func putBackTaken(st queueState) {
	taken := filepath.Join(filepath.Dir(st.Result), takenResultFile)
	if _, err := os.Stat(st.Result); err == nil {
		return // the seat has written another one since
	}
	b, err := os.ReadFile(taken)
	if err != nil {
		return
	}
	if rep, err := seatkit.ParseReport(b); err == nil && checkEndMarker(st.Marker, rep) == nil {
		_ = os.Rename(taken, st.Result)
	}
}

// turnWatch tells a seat at work from one whose screen only still shows the old words: a working seat's
// screen keeps moving, because it counts the seconds.
type turnWatch struct {
	seen  string
	moved time.Time
}

func (w *turnWatch) atWork(prof Profile, screen string, now time.Time) bool {
	if ReadScreenState(prof, screen) != ScreenStateWorking {
		return false
	}
	if screen != w.seen || w.moved.IsZero() {
		w.seen, w.moved = screen, now
	}
	return now.Sub(w.moved) < turnStillWait
}

// stillWriting says the seat has not ended its turn. A long answer is written in steps, so a result that
// cannot be used yet is left alone until then, but no longer than turnEndWait after the file last changed.
func (a *Adapter) stillWriting(ctx context.Context, m mux.Multiplexer, w *turnWatch, st queueState, prof Profile) bool {
	file, err := os.Stat(st.Result)
	if err != nil || a.now().Sub(file.ModTime()) >= turnEndWait {
		return false
	}
	screen, err := m.Capture(ctx, st.Session, 200)
	return err == nil && w.atWork(prof, screen, a.now())
}

// awaitCheckWord sends a seat whose result only lacks the check word back to the last line of its task,
// once, and gives it time to add the word. It is false when that time is over. The word itself is not
// told: it proves that the seat has read the whole task.
func (a *Adapter) awaitCheckWord(ctx context.Context, m mux.Multiplexer, req runner.Request, st *queueState, prof Profile) bool {
	if !st.MarkerAsked.IsZero() {
		return a.now().Sub(st.MarkerAsked) < nudgeWait(prof)
	}
	a.typeLine(ctx, m, st.Session, fmt.Sprintf("RESULT.json is missing its check word. Read the last line of %s, which gives it, and add it to RESULT.json as \"end_marker\". "+
		"If there were parts of the task you had not read, read them and correct the result too.", lastTaskFile(st.TaskFile)))
	st.MarkerAsked = a.now()
	st.Engaged = true // it has the task: never nudge it again
	_ = saveQueueState(req.StageDir, st)
	return true
}

// refuseResult puts a result AF cannot use aside. The first time the seat is told what was wrong and writes
// it again, which is no matter for the owner. The second time refuseResult is true: the seat loses the task.
func (a *Adapter) refuseResult(ctx context.Context, m mux.Multiplexer, req runner.Request, st *queueState, what string, why error) bool {
	dir := filepath.Dir(st.Result)
	if err := os.Rename(st.Result, filepath.Join(dir, fmt.Sprintf("RESULT.rejected.%d.json", a.now().UnixNano()))); err != nil {
		return false
	}
	capRejectedResults(dir)
	if rejectedResultCount(dir) >= 2 {
		return true
	}
	a.typeLine(ctx, m, st.Session, "agentflow "+what+" RESULT.json ("+oneLine(why.Error())+"); required shape: "+queueSchema(req.AnswerForm(), st.Marker)+". Write it again as TASK.md describes.")
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "seat.result_refused", Text: fmt.Sprintf("agentflow %s the result of %s: %s", what, st.Session, oneLine(why.Error()))})
	}
	return false
}

// loseTask takes the task from a seat whose results cannot be used. The attempt goes on with another seat.
func (a *Adapter) loseTask(ctx context.Context, m mux.Multiplexer, req runner.Request, st *queueState, prof Profile, why string) (runner.Result, error) {
	a.keepBlockedScreen(ctx, m, req, st.Session)
	a.stopSeat(ctx, m, st.Session, prof)
	st.Cancelled = true
	_ = writeQueueState(req.StageDir, *st)
	attach := m.AttachCommand(st.Session)
	if a.Board != nil {
		a.Board.Set(runner.SeatNotice{Stage: req.Job.Stage, Kind: runner.SeatBlocked, Message: fmt.Sprintf("%s. Attach with `%s`", why, attach),
			Since: a.now(), Session: st.Session, Attach: attach})
	}
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s: %s; re-picking", st.Session, why)})
	}
	return gaveUp("seat %s: %s", st.Session, why)
}

// keepBlockedScreen keeps what a seat was showing when it was marked blocked, so the cause can be read later.
func (a *Adapter) keepBlockedScreen(ctx context.Context, m mux.Multiplexer, req runner.Request, session string) {
	screen, err := m.Capture(ctx, session, 60)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(req.StageDir, "blocked-screen.txt"), []byte(screen), 0o600)
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "seat.blocked_screen", Text: lastLines(screen, 12)})
	}
}

// typeLine types one line into a session and sends it.
func (a *Adapter) typeLine(ctx context.Context, m mux.Multiplexer, session, line string) {
	_ = m.SendText(ctx, session, line)
	_ = m.SendKeys(ctx, session, "Enter")
}
