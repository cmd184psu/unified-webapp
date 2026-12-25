package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// memoryFree sets how much memory the computer has left.
func (r *chainRun) memoryFree(gb uint64) {
	r.eng.deps.Meter.Set(computer.Use{Processors: 10, Disk: 1, MemoryFree: gb * gib, MemoryTotal: 24 * gib})
}

// runs says which checks run now.
func (r *chainRun) runs() string {
	var names []string
	for _, c := range r.eng.RunningChecks() {
		names = append(names, c.Name)
	}
	return strings.Join(names, ",")
}

// When memory gets short, the newest check stops and waits. It runs again when there is room, and that result counts.
func TestAShortageOfMemoryStopsTheNewestCheck(t *testing.T) {
	run, _, cfg := unfinishedWork(t)
	ctx, e := t.Context(), run.eng
	e.deps.Meter = computer.NewMeter()
	run.memoryFree(8)
	if err := run.st.UpdateSettings(ctx, "t", map[string]string{"verify_slots": "2"}); err != nil {
		t.Fatal(err)
	}
	older := e.room.place("proj", "OLD") // before T1, also when both start in the same moment
	olderRoom, err := older.Enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer older.Leave()

	// The check takes for ever the first time.
	marks := cfg.Spec.StageHome
	script := `echo run >> "$HOME/runs"; [ -e "$HOME/again" ] || sleep 600`
	done := make(chan []verify.CommandResult, 1)
	go runInRoom(t, cfg, []verify.Argv{{"/bin/sh", "-c", script}}, done)
	waitFor(t, "both checks to run", func() bool { return run.runs() == "OLD,T1" && fileHas(marks, "runs", "run") })

	run.memoryFree(4)
	e.guardMemory(ctx)
	if run.runs() != "OLD,T1" {
		t.Fatalf("a check was stopped while enough memory was free: %s are left", run.runs())
	}
	writeFile(t, filepath.Join(marks, "again"), "")
	run.memoryFree(2)
	e.guardMemory(ctx)
	if run.runs() != "OLD" || olderRoom.Err() != nil {
		t.Fatalf("the newest check should have stopped; %s are left", run.runs())
	}
	select {
	case got := <-done:
		t.Fatalf("a check that was stopped has a result: %+v", got)
	default:
	}
	if e.room.free(ctx) {
		t.Error("there is no room while memory is short")
	}
	run.memoryFree(8)
	if got := <-done; len(got) != 1 || got[0].Failed() {
		t.Errorf("the repeated check: %+v", got)
	}
}

func runInRoom(t *testing.T, cfg verify.FeedbackConfig, cmds []verify.Argv, done chan<- []verify.CommandResult) {
	got, err := verify.RunFeedback(t.Context(), cfg, cmds)
	if err != nil {
		t.Errorf("the check: %v", err)
	}
	done <- got
}

func fileHas(dir, name, text string) bool {
	data, err := os.ReadFile(filepath.Join(dir, name))
	return err == nil && strings.Contains(string(data), text)
}

// A check that needs more memory than there is does not go round for ever.
func TestACheckThatNeverFitsEnds(t *testing.T) {
	run, _, _ := unfinishedWork(t)
	big := run.eng.room.place("proj", "big")
	for range turnsOut {
		inRoom, err := big.Enter(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := run.eng.room.clearOne(); !ok || inRoom.Err() == nil {
			t.Fatal("the check did not have to leave")
		}
		big.Leave()
	}
	if _, err := big.Enter(t.Context()); err == nil || !strings.Contains(err.Error(), "ran short of memory") {
		t.Errorf("after %d times it says %v", turnsOut, err)
	}
}
