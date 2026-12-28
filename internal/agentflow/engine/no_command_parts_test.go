package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// toolRun is a build whose check needs a program that is not there yet.
type toolRun struct {
	*chainRun
	c      *chain
	tool   string
	commit string
	lacks  *verify.NoCommandError
}

func newToolRun(t *testing.T) toolRun {
	t.Helper()
	r := toolRun{tool: filepath.Join(t.TempDir(), "tool"), lacks: &verify.NoCommandError{Argv: verify.Argv{"sh", "run.sh"}, Output: "no tool"}}
	r.chainRun = newChainRun(t, []string{"sh run.sh"}, chainDefs()[:1])
	r.commitFile("run.sh", r.tool+"\n")
	r.commit = gitT(t, r.repo, "rev-parse", "HEAD")
	r.c = r.askerChain(t)
	return r
}

func (r toolRun) install(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(r.tool, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestStillMissingUntilTheProgramIsThere(t *testing.T) {
	r := newToolRun(t)
	if err := r.eng.stillMissing(bg, r.c.proj, r.effort, r.commit, nil); err != nil {
		t.Errorf("nothing was missing: %v", err)
	}
	r.eng.noteMissing(r.c.proj, r.effort, r.lacks, nil)
	if err := r.eng.stillMissing(bg, r.c.proj, r.effort, r.commit, nil); noCommand(err) == nil {
		t.Errorf("the program is not there: %v", err)
	}
	r.install(t)
	if err := r.eng.stillMissing(bg, r.c.proj, r.effort, r.commit, nil); err != nil {
		t.Error(err)
	}
	if _, there := r.eng.missingOf(r.effort); there {
		t.Error("it is there now and AF still waits for it")
	}
}

func TestLookForMissing(t *testing.T) {
	r := newToolRun(t)
	r.eng.noteMissing(r.c.proj, r.effort, r.lacks, nil)
	if err := r.eng.lookForMissing(bg, r.c, r.commit, nil); noCommand(err) == nil {
		t.Errorf("the program is not there: %v", err)
	}
}

func TestWhoseFault(t *testing.T) {
	r := newToolRun(t)
	other := errors.New("other")
	var rep verify.VerifyReport
	if err := r.eng.whoseFault(bg, r.c, &rep, other, nil, r.commit, nil); err != other {
		t.Errorf("another error was changed: %v", err)
	}
	if err := r.eng.whoseFault(bg, r.c, &rep, r.lacks, nil, r.commit, nil); noCommand(err) == nil || len(rep.Checks) != 0 {
		t.Errorf("it is missing without the work too, so the work is not at fault: %v, %+v", err, rep)
	}
	r.install(t)
	if err := r.eng.whoseFault(bg, r.c, &rep, r.lacks, nil, r.commit, nil); err != nil {
		t.Fatal(err)
	}
	if len(rep.Checks) != 1 || rep.Pass || !strings.Contains(rep.Checks[0].Details[0], "so this work broke it") {
		t.Errorf("got %+v", rep)
	}
}

func TestWaitForCommand(t *testing.T) {
	e := &Engine{deps: Deps{Clock: noon}}
	if e.waitForCommand(model.Stage{Finished: noon().Add(-commandLookEvery / 2).UnixMilli()}) {
		t.Error("it is too early to look again")
	}
	if !e.waitForCommand(model.Stage{Finished: noon().Add(-commandLookEvery - time.Second).UnixMilli()}) {
		t.Error("it is time to look again")
	}
}

func TestCommandWaitAndCommandIsThere(t *testing.T) {
	r := newToolRun(t)
	r.eng.noteMissing(r.c.proj, r.effort, r.lacks, nil)
	again, err := r.eng.commandWait(bg, r.c, model.Stage{Finished: r.eng.deps.Clock().UnixMilli()})
	if err != nil || again {
		t.Errorf("again %v (%v)", again, err)
	}
	r.c.task = r.task("T1")
	if !strings.HasPrefix(r.c.task.WaitingReason, cannotStart) {
		t.Fatalf("the task says %q", r.c.task.WaitingReason)
	}
	if err := r.eng.commandIsThere(bg, r.c, model.Stage{Outcome: OutcomePass}); err != nil {
		t.Fatal(err)
	}
	if got := r.task("T1").WaitingReason; got != "" {
		t.Errorf("the task still says %q", got)
	}
}
