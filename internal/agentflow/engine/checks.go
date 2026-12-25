package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// modelCheckTimeout bounds one model's check.
const modelCheckTimeout = 2 * time.Minute

const checkPrompt = "Reply with exactly: ok\n"

// checkUsedUpClass is the class of a check the provider refused because the account is used up.
const checkUsedUpClass = "used_up"

// CheckView is the progress of a backend's model check.
type CheckView struct {
	State   string             `json:"state"` // idle or running
	Current string             `json:"current,omitempty"`
	Results []store.ModelCheck `json:"results"`
}

type checkState struct {
	mu      sync.Mutex
	running map[string]string // backend -> the model being checked
}

// CheckModels starts a check of every model of a backend, one after the
// other, in the background (H27). Each gets a one-word prompt through the same
// runner and config a stage uses, so a model that was withdrawn, a key that no
// longer works and an exhausted quota all show before a stage depends on them.
func (e *Engine) CheckModels(ctx context.Context, actor, backend string) error {
	return e.checkModels(ctx, actor, backend, true)
}

func (e *Engine) checkModels(ctx context.Context, actor, backend string, probeRejected bool) error {
	bg, finish, err := e.checkJobs.begin(ctx)
	if err != nil {
		return err
	}
	started := false
	defer func() {
		if !started {
			finish()
		}
	}()
	b, err := e.deps.Store.GetBackend(ctx, backend)
	if err != nil {
		return err
	}
	if e.deps.Runner == nil {
		return errors.New("no runner is configured")
	}
	if !e.claimCheck(backend, "") {
		return fmt.Errorf("%w: backend %s is already being checked", store.ErrConflict, backend)
	}
	started = true
	go func() {
		defer finish()
		defer e.Wake() // work may wait for a model that answers now
		defer e.releaseCheck(backend)
		var failed []string
		for _, m := range b.Models {
			if bg.Err() != nil {
				return
			}
			e.checks.mu.Lock()
			e.checks.running[backend] = m.Model
			e.checks.mu.Unlock()
			c := e.checkOne(bg, b, m.Model, probeRejected)
			if bg.Err() != nil {
				return
			}
			if err := e.deps.Store.SaveModelCheck(bg, c); err != nil {
				return
			}
			if !c.OK {
				failed = append(failed, m.Model+" ("+c.Class+")")
			}
		}
		_ = e.deps.Store.WithTx(bg, func(tx *sql.Tx) error {
			_, err := store.AppendEvent(tx, actor, "backend.checked", "backend", backend, map[string]any{"models": len(b.Models), "failed": failed})
			return err
		})
	}()
	return nil
}

// CheckStatus reports whether a backend's check is running and the last
// result of each of its models.
func (e *Engine) CheckStatus(ctx context.Context, backend string) (CheckView, error) {
	if _, err := e.deps.Store.GetBackend(ctx, backend); err != nil {
		return CheckView{}, err
	}
	all, err := e.deps.Store.ModelChecks(ctx)
	if err != nil {
		return CheckView{}, err
	}
	v := CheckView{State: "idle", Results: []store.ModelCheck{}}
	for _, c := range all {
		if c.Backend == backend {
			v.Results = append(v.Results, c)
		}
	}
	e.checks.mu.Lock()
	if cur, busy := e.checks.running[backend]; busy {
		v.State, v.Current = "running", cur
	}
	e.checks.mu.Unlock()
	sort.Slice(v.Results, func(i, j int) bool { return v.Results[i].Model < v.Results[j].Model })
	return v, nil
}

// checkOne sends the one-word prompt to a model and classifies what comes back.
func (e *Engine) checkOne(ctx context.Context, b store.Backend, mdl string, probeRejected bool) store.ModelCheck {
	d := e.deps
	c := store.ModelCheck{Backend: b.Name, Model: mdl}
	start := d.Clock()
	finish := func(ok bool, class, msg string) store.ModelCheck {
		c.OK, c.Class, c.Message = ok, class, clip(msg, 300)
		c.Millis = d.Clock().Sub(start).Milliseconds()
		c.Checked = d.Clock().UnixMilli()
		return c
	}
	if err := ctx.Err(); err != nil {
		return finish(false, "failing", err.Error())
	}
	dir := filepath.Join(d.DataDir, "checks", b.Name, strings.NewReplacer("/", "_", ":", "_").Replace(mdl))
	// The probe's working directory is scratch: remove it before and after, one
	// file at a time (a Go module cache in it is read-only and RemoveAll fails).
	_, _ = removeCleanPath(dir, nil)
	defer func() { _, _ = removeCleanPath(dir, nil) }()
	if err := ctx.Err(); err != nil {
		return finish(false, "failing", err.Error())
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return finish(false, "failing", err.Error())
	}
	// the runner only works in a git repository root, so the scratch directory is one
	if out, err := exec.CommandContext(ctx, "git", "init", "-q", work).CombinedOutput(); err != nil {
		return finish(false, "failing", "git init: "+strings.TrimSpace(string(out)))
	}
	promptPath := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(promptPath, []byte(checkPrompt), 0o600); err != nil {
		return finish(false, "failing", err.Error())
	}
	be := runner.Backend{Name: b.Name, Host: b.Host, APIType: b.APIType, CLIPath: b.CLIPath}
	if err := ctx.Err(); err != nil {
		return finish(false, "failing", err.Error())
	}
	if d.FreezeConfig != nil {
		fb := FrozenBackend{Backend: be}
		for _, m := range b.Models {
			fb.Models = append(fb.Models, m.Model)
		}
		if _, err := d.FreezeConfig(fb, dir); err != nil {
			return finish(false, "failing", "freeze runner config: "+err.Error())
		}
	}
	req := runner.Request{Role: rolePlanReviewer, Backend: be, Model: mdl, Workdir: work, StageDir: dir, PromptPath: promptPath, Message: promptMessage}

	cctx, cancel := context.WithTimeout(ctx, modelCheckTimeout)
	defer cancel()
	res, err := e.callBackend(cctx, req, probeRejected)
	if err != nil {
		var re *runner.Error
		if errors.As(err, &re) && re.Class == runner.ErrCredentialRejected {
			return finish(false, "credential_rejected", "backend credential rejected")
		}
		class := "failing"
		switch {
		case errors.As(err, &re) && re.Class == runner.ErrRateLimit:
			class = "rate_limited"
		case errors.As(err, &re) && re.Class == runner.ErrUsageTapped:
			class = checkUsedUpClass
		case errors.As(err, &re) && re.Class == runner.ErrUnreachable:
			class = "unreachable"
		case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &re) && re.Class == runner.ErrTimeout):
			class = "timeout"
		}
		return finish(false, class, err.Error())
	}
	if strings.TrimSpace(res.Final) == "" {
		return finish(false, "empty", "the model returned no text")
	}
	return finish(true, "", "")
}

// benchesModel says whether a failed check keeps this one model out of use. Backend health owns credential cooldowns
// for every model, and a used-up account rests as a whole.
func benchesModel(c store.ModelCheck) bool {
	return !c.OK && c.Class != "credential_rejected" && c.Class != checkUsedUpClass
}

// failedChecks maps the models whose last check failed, and still counts, to that check (H27). It counts for longer
// than AF takes to ask again, so it stops counting by itself only when nothing can be asked.
func (e *Engine) failedChecks(ctx context.Context, now time.Time) (map[string]store.ModelCheck, error) {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	all, err := e.deps.Store.ModelChecks(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]store.ModelCheck{}
	for _, c := range all {
		if benchesModel(c) && now.Sub(time.UnixMilli(c.Checked)) < 2*usageCheckEvery(set) {
			out[modelKey(c.Backend, c.Model)] = c
		}
	}
	return out, nil
}

// askFailedAgain repeats the failed checks that are due. It runs on every tick.
func (e *Engine) askFailedAgain(ctx context.Context) {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil || e.deps.Runner == nil {
		return
	}
	checks, err := e.deps.Store.ModelChecks(ctx)
	if err != nil {
		return
	}
	due := e.deps.Clock().Add(-usageCheckEvery(set)).UnixMilli()
	for _, c := range checks {
		if benchesModel(c) && c.Checked <= due {
			e.askAgain(ctx, c)
		}
	}
}

// recheckFailingBackends asks every model again whose stored last result is failing, so a restart does not leave a
// backend stuck 'failing' (AF-1).
func (e *Engine) recheckFailingBackends(ctx context.Context) {
	checks, err := e.deps.Store.ModelChecks(ctx)
	if err != nil {
		return
	}
	for _, c := range checks {
		if !c.OK {
			e.askAgain(ctx, c)
		}
	}
}

// askAgain repeats a failed check, unless its model or its backend is out of use for another reason. A seat cannot be
// asked without starting a session.
func (e *Engine) askAgain(ctx context.Context, c store.ModelCheck) {
	b, err := e.deps.Store.GetBackend(ctx, c.Backend)
	if err != nil || b.Retired || e.isSeatAPI(b.APIType) || !hasModel(b, c.Model) {
		return
	}
	if e.health.credentialDeadline(b.Name, b.CredentialRevision, b.CredentialRejectedUntil) > e.deps.Clock().UnixMilli() {
		return
	}
	_ = e.checkModels(ctx, SystemActor, b.Name, false) // it asks all models of the backend, once at a time
}

func hasModel(b store.Backend, mdl string) bool {
	for _, m := range b.Models {
		if m.Model == mdl {
			return true
		}
	}
	return false
}
