package seat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
)

// nothingChanged says whether a seat reports its work as done although no file changed and it gives no reason.
// Either it wrote into another folder, or nothing was needed and it did not say so. It is asked only once.
func (a *Adapter) nothingChanged(ctx context.Context, req runner.Request, st queueState, rep seatkit.Report) bool {
	if req.Unchanged == nil || st.ChangeAsked || rep.Status != seatkit.StatusDone || rep.NoChangesReason != "" {
		return false
	}
	return req.Unchanged(ctx)
}

// askForChange puts the result aside and asks the seat, which still knows the job, to put it right.
func (a *Adapter) askForChange(ctx context.Context, m mux.Multiplexer, req runner.Request, st *queueState) {
	aside := filepath.Join(filepath.Dir(st.Result), "RESULT.unchanged.json")
	if err := os.Rename(st.Result, aside); err != nil {
		return
	}
	st.ChangeAsked = true
	st.Engaged = true // it has the task: never nudge it again
	_ = saveQueueState(req.StageDir, st)
	a.typeLine(ctx, m, st.Session, fmt.Sprintf("agentflow sees no changed file in %s. If you changed files, they are in another folder: write them again in that one, by their full path. "+
		"If the task needs no change, say why in \"no_changes_reason\". Then write your result to %s again.", req.Workdir, st.Result))
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "seat.no_change", Text: fmt.Sprintf("%s reported done, but nothing changed in its folder; asked once", st.Session)})
	}
}
