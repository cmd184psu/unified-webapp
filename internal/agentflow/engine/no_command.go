package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// A check whose command cannot start (UNIFIED-284). When it cannot start on the code from before the work either, the
// setup of the project is at fault: AF says so once, looks again from time to time, and goes on by itself. It costs no
// task a try and no seat a rest. When it does start there, the work broke it, and the writer gets it back.

// commandLookEvery is how long AF waits before it looks for a missing command again; tests shorten it.
var commandLookEvery = 2 * time.Minute

// cannotStart begins the words on a task that waits for a command.
const cannotStart = "The check cannot start: "

// missingCommand is what an effort's checks wait for.
type missingCommand struct {
	cmds  []verify.Argv // what to run to see whether it is there
	text  string
	since time.Time
}

func noCommand(err error) *verify.NoCommandError {
	var missing *verify.NoCommandError
	if errors.As(err, &missing) {
		return missing
	}
	return nil
}

func missingText(m *verify.NoCommandError) string {
	return fmt.Sprintf("%s`%s` says %q. It cannot start on the code from before the work either, so it is the setup of the project and not the work. AF looks again every %s and goes on by itself.",
		cannotStart, m.Argv, clip(strings.TrimSpace(m.Output), 300), inWords(commandLookEvery))
}

func inWords(d time.Duration) string {
	if d < 2*time.Minute {
		return d.String()
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes()))
}

// noteMissing remembers what the checks of an effort wait for. In a copy that is written to, the first command makes
// what the others need.
func (e *Engine) noteMissing(proj store.Project, effort int64, m *verify.NoCommandError, all []verify.Argv) {
	cmds := []verify.Argv{m.Argv}
	if proj.VerifyInCopy && len(all) > 0 && all[0].String() != m.Argv.String() {
		cmds = []verify.Argv{all[0], m.Argv}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	since := e.deps.Clock()
	if before, there := e.missing[effort]; there {
		since = before.since
	}
	if e.missing == nil {
		e.missing = map[int64]missingCommand{}
	}
	e.missing[effort] = missingCommand{cmds: cmds, text: missingText(m), since: since}
}

func (e *Engine) missingOf(effort int64) (missingCommand, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, there := e.missing[effort]
	return m, there
}

func (e *Engine) forgetMissing(effort int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.missing, effort)
}

// stillMissing runs only the command that was missing, before all the others are run for nothing. The caller has the
// effort's baseline turn.
func (e *Engine) stillMissing(ctx context.Context, proj store.Project, effort int64, commit string, toolchains []string) error {
	m, there := e.missingOf(effort)
	if !there {
		return nil
	}
	if _, err := e.measureBefore(ctx, proj, effort, commit, m.cmds, toolchains); noCommand(err) != nil {
		return err
	}
	e.forgetMissing(effort)
	return nil
}

// lookForMissing is stillMissing for the check of a task.
func (e *Engine) lookForMissing(ctx context.Context, c *chain, commit string, toolchains []string) error {
	if _, there := e.missingOf(c.eff.ID); !there {
		return nil
	}
	turn := e.baselineTurn(c.eff.ID)
	turn.Lock()
	defer turn.Unlock()
	return e.stillMissing(ctx, c.proj, c.eff.ID, commit, toolchains)
}

// whoseFault puts a check that could not start into the report when the work broke it. Otherwise it returns the error.
func (e *Engine) whoseFault(ctx context.Context, c *chain, rep *verify.VerifyReport, failed error, cmds []verify.Argv, commit string, toolchains []string) error {
	missing := noCommand(failed)
	if missing == nil {
		return failed
	}
	e.noteMissing(c.proj, c.eff.ID, missing, cmds)
	if err := e.lookForMissing(ctx, c, commit, toolchains); err != nil {
		return err
	}
	rep.Checks = append(rep.Checks, verify.Check{Name: verify.CheckFeedbackPrefix + missing.Argv.String(),
		Details: []string{missing.Error() + "\nOn the code from before this work it does start, so this work broke it."}})
	rep.Finalize()
	return nil
}

// waitForCommand says whether it is time to run a stage again whose check could not start.
func (e *Engine) waitForCommand(last model.Stage) bool {
	wait := time.UnixMilli(last.Finished).Add(commandLookEvery).Sub(e.deps.Clock())
	if wait > 0 {
		e.advanceAfter(last.ID, wait)
	}
	return wait <= 0
}

// commandWait takes the next step of a task whose check could not start.
func (e *Engine) commandWait(ctx context.Context, c *chain, last model.Stage) (bool, error) {
	if m, there := e.missingOf(c.eff.ID); there && c.task.WaitingReason != m.text {
		if err := e.deps.Store.SetWaitingReason(ctx, c.task.ID, m.text); err != nil {
			return false, err
		}
	}
	if !e.waitForCommand(last) {
		return false, nil
	}
	return true, e.resubmit(ctx, c, last)
}

// commandIsThere takes the words off a task whose check runs again.
func (e *Engine) commandIsThere(ctx context.Context, c *chain, last model.Stage) error {
	if last.Outcome == OutcomeInfraNoCommand || !strings.HasPrefix(c.task.WaitingReason, cannotStart) {
		return nil
	}
	c.task.WaitingReason = ""
	return e.deps.Store.SetWaitingReason(ctx, c.task.ID, "")
}
