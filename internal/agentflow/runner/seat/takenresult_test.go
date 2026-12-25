package seat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// takenBeforeRestart leaves a stage as a restart leaves it when it comes after AF took the seat's result
// and before the result was recorded: still open, its result under the name of a taken one.
func takenBeforeRestart(t *testing.T, a *Adapter, req runner.Request, word string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ch := runAsync(a, ctx, req)
	waitFor(t, "the task", func() bool { st, ok := readQueueState(req.StageDir); return ok && st.TaskFile != "" })
	cancel()
	get(t, ch)
	st, _ := readQueueState(req.StageDir)
	if word == "" {
		word = st.Marker
	}
	taken := filepath.Join(filepath.Dir(st.Result), takenResultFile)
	report := `{"status":"done","summary":"written before the restart","end_marker":"` + word + `"}`
	if err := os.WriteFile(taken, []byte(report), 0o600); err != nil {
		t.Fatal(err)
	}
}

// runBriefly is the next process with the stage; it stops waiting for the seat after a moment.
func runBriefly(a *Adapter, req runner.Request) (runner.Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return a.Run(ctx, req)
}

func TestAResultTakenBeforeARestartIsNotLost(t *testing.T) {
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	takenBeforeRestart(t, a, req, "")
	if res, err := runBriefly(a, req); err != nil || !strings.Contains(res.Final, "written before the restart") {
		t.Fatalf("%q %v", res.Final, err)
	}
}

func TestAnEarlierRoundsResultIsNotTakenForThisOne(t *testing.T) {
	a, _, _ := queueSeat(t, "deaf")
	req := queueReq(t, "worker")
	takenBeforeRestart(t, a, req, "cw-another0")
	if res, _ := runBriefly(a, req); strings.Contains(res.Final, "written before the restart") {
		t.Fatal("a result with another round's check word was taken")
	}
}

// A model reads its result again in the turn that wrote it. The file must still be there, and a correction counts.
func TestAResultStaysUntilTheSeatEndsItsTurn(t *testing.T) {
	a, _, queue := queueSeat(t, "checks")
	a.Profiles = func(context.Context) map[string]Profile {
		return map[string]Profile{"q": {TmuxSession: ownerSession, QueueFile: queue, NudgeWait: Duration(3 * time.Second),
			ScreenTexts: map[ScreenState][]string{ScreenStateWorking: {"agent working..."}}}}
	}
	res, err := a.Run(t.Context(), queueReq(t, "worker"))
	if err != nil || !strings.Contains(res.Final, "looked over once more") {
		t.Fatalf("%q %v", res.Final, err)
	}
}

// The judge of a stuck task and the final check read as a reviewer does, but answer in their own form. A seat that is
// told both forms has its answer refused whatever it writes.
func TestASeatIsAskedForTheFormTheStageNeeds(t *testing.T) {
	a, _, _ := queueSeat(t, "judges")
	req := queueReq(t, "reviewer")
	req.Answer = "judge"
	res, err := a.Run(t.Context(), req)
	if err != nil || res.Final != `{"decision":"rewrite","reason":"the test may change"}` {
		t.Fatalf("%q %v", res.Final, err)
	}
	st, _ := readQueueState(req.StageDir)
	if task := readFile(t, st.TaskFile); strings.Contains(task, "verdict") || !strings.Contains(task, `"output"`) {
		t.Errorf("the task names the form of a review:\n%s", task)
	}
}
