package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A job is one a-la-carte piece of work handed to a seat (or any worker backend) outside every
// effort: the caller names the prompt, optionally the backend, model or family, and AF picks a
// free one, runs it in a detached checkout of the project, and records the result. Nothing a job
// writes ever reaches a branch; the caller reviews the checkout and decides what to keep.

// JobSpec is a request for one job.
type JobSpec struct {
	// Kind is what the job does: model (the default) runs a prompt on a seat or backend; verify runs the
	// project's own checks on Base with no model at all.
	Kind string `json:"kind,omitempty"`
	// Queue puts the job on the queue instead of starting it: queued jobs run one at a time, oldest
	// first, and a failed one does not stop the rest.
	Queue   bool   `json:"queue,omitempty"`
	Project string `json:"project"`
	Prompt  string `json:"prompt"`
	// Base is the branch, tag or commit the checkout starts from; empty means the project's release branch or HEAD.
	Base string `json:"base,omitempty"`
	// Backend and Model, both set, name exactly the backend and model to use, whether or not the
	// project lists them as workers. Either alone narrows the project's worker list. Family
	// narrows it to one model family (for example deepseek).
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
	Family  string `json:"family,omitempty"`
	// Role is the stage role the job plays, worker by default (it may write); reviewer is read only.
	Role string `json:"role,omitempty"`
	// TimeoutSeconds bounds the whole job, waiting for a free seat included; zero means two hours.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// JobStatus is what a job reports.
type JobStatus struct {
	ID    string `json:"id"`
	State string `json:"state"` // running, done, failed
	Kind  string `json:"kind,omitempty"`
	// Type is derived from Kind: "build" for a verify job, "model" for a model job.
	Type string `json:"type,omitempty"`
	// Spec is the request of a queued job, kept until it starts.
	Spec *JobSpec `json:"spec,omitempty"`
	// Passed is set by a verify job: whether every check passed.
	Passed   *bool  `json:"passed,omitempty"`
	Project  string `json:"project"`
	Backend  string `json:"backend,omitempty"`
	Model    string `json:"model,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	// Base is the commit the job's checkout started from. Commit is the last commit of the job's work (the
	// agent's own, or one made of what it left uncommitted); it is kept under refs/agentflow-jobs/<id>
	// after the checkout is removed. Report holds the files the agent leaves in the checkout root.
	Base     string     `json:"base,omitempty"`
	Commit   string     `json:"commit,omitempty"`
	Report   *JobReport `json:"report,omitempty"`
	Summary  string     `json:"summary,omitempty"`
	Files    []string   `json:"files_changed,omitempty"`
	Reply    string     `json:"reply,omitempty"`
	Error    string     `json:"error,omitempty"`
	Started  int64      `json:"started"`
	Finished int64      `json:"finished,omitempty"`
}

// JobReport is what a job's agent wrote for the coordinator: DONE.txt (what changed), BLOCKED.txt (why it
// stopped) and RESULT.json, each cut at jobReportLimit bytes.
type JobReport struct {
	Done    string `json:"done,omitempty"`
	Blocked string `json:"blocked,omitempty"`
	Result  string `json:"result,omitempty"`
}

// jobLease is the seat and account a running job holds. seat is empty for a
// verify job, which uses no model seat.
type jobLease struct {
	seat    string
	account string
}

// jobBook tracks the jobs running in this process, so a job left "running" on disk by an earlier
// process is reported as interrupted instead of running for ever.
type jobBook struct {
	// mu protects the bookkeeping maps below: live, leases, builds, stage,
	// fromQueue, cancel, apiType and cancelled.
	mu   sync.Mutex
	live map[string]chan struct{}
	// leases maps a running job to the seat and account it occupies.
	leases map[string]jobLease
	// builds holds the verify (build) jobs that hold a node build slot.
	builds map[string]bool
	// stage maps a running job to its synthetic stage id.
	stage map[string]int64
	// fromQueue marks the jobs that came off the queue; pickMu serialises picking the next one.
	fromQueue map[string]bool
	pickMu    sync.Mutex
	// cancel stops a running job; apiType is the api type of the backend it is calling now;
	// cancelled marks a job the owner stopped.
	cancel    map[string]context.CancelFunc
	apiType   map[string]string
	cancelled map[string]bool
	serial    atomic.Int64
}

// jobStageBase starts the range of synthetic stage ids jobs use. A seat keys its session on a
// stage id and the orphan sweep ends sessions whose stage is not open, so a job needs an id that
// no real stage will ever have (stage ids count up from 1) and that the sweep counts as open.
const jobStageBase = int64(1) << 50

// openJobStages lists the stage ids of the jobs running now.
func (e *Engine) openJobStages() []int64 {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	var out []int64
	for _, s := range e.jobs.stage {
		out = append(out, s)
	}
	return out
}

// jobRetryEvery is how long a job waits before trying the seats again when all are busy.
var jobRetryEvery = 20 * time.Second

func (e *Engine) jobDir(id string) string { return filepath.Join(e.deps.DataDir, "jobs", id) }

func (e *Engine) saveJob(st JobStatus) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	// A job finishing after its request ended still has to be recorded.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return e.deps.Store.SaveJob(ctx, store.JobRow{ID: st.ID, State: st.State, Started: st.Started, Finished: st.Finished, Body: b})
}

// GetJob reads a job's status.
func (e *Engine) GetJob(ctx context.Context, id string) (JobStatus, error) {
	row, err := e.deps.Store.GetJobRow(ctx, id)
	if err != nil {
		return JobStatus{}, fmt.Errorf("job %q: %w", id, err)
	}
	var st JobStatus
	if err := json.Unmarshal(row.Body, &st); err != nil {
		return JobStatus{}, err
	}
	if st.State == "running" {
		e.jobs.mu.Lock()
		_, live := e.jobs.live[id]
		e.jobs.mu.Unlock()
		if !live {
			st.State, st.Error = "failed", "interrupted: agentflow restarted while the job was running"
		}
	}
	st.Type = jobType(st.Kind)
	return st, nil
}

// ListJobs returns every job, newest first.
func (e *Engine) ListJobs(ctx context.Context) []JobStatus {
	rows, _ := e.deps.Store.ListJobRows(ctx, 100)
	var out []JobStatus
	for _, r := range rows {
		if st, err := e.GetJob(ctx, r.ID); err == nil {
			out = append(out, st)
		}
	}
	return out
}

// WaitJob returns when the job is no longer running, or after wait, whichever is first.
func (e *Engine) WaitJob(ctx context.Context, id string, wait time.Duration) (JobStatus, error) {
	deadline := time.Now().Add(wait)
	for {
		st, err := e.GetJob(ctx, id)
		if err != nil || (st.State != "queued" && st.State != "running") || !time.Now().Before(deadline) {
			return st, err
		}
		e.jobs.mu.Lock()
		done := e.jobs.live[id]
		e.jobs.mu.Unlock()
		pause := time.NewTimer(min(200*time.Millisecond, time.Until(deadline)))
		var finished <-chan struct{}
		if done != nil {
			finished = done
		}
		select {
		case <-finished:
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return st, nil
		}
		pause.Stop()
	}
}

// jobTarget lists the (backend, model) pairs a spec may use, in order. It fails at once when the
// spec names something that does not exist.
func (e *Engine) jobTarget(ctx context.Context, p store.Project, sp JobSpec, role string) ([]store.Candidate, error) {
	v, err := e.newView(ctx)
	if err != nil {
		return nil, err
	}
	if sp.Backend != "" && sp.Model != "" {
		b := v.candidateBackend(sp.Backend)
		if b == nil || b.Retired {
			return nil, fmt.Errorf("backend %q is not available", sp.Backend)
		}
		for _, m := range b.Models {
			if m.Model == sp.Model {
				return []store.Candidate{{Role: role, Backend: sp.Backend, Model: sp.Model}}, nil
			}
		}
		return nil, fmt.Errorf("backend %q has no model %q", sp.Backend, sp.Model)
	}
	var out []store.Candidate
	for _, c := range v.candidates(role, p.Slug) {
		if sp.Backend != "" && c.Backend != sp.Backend || sp.Model != "" && c.Model != sp.Model {
			continue
		}
		if sp.Family != "" && (v.families == nil || !strings.EqualFold(v.families.Of(c.Backend, c.Model), sp.Family)) {
			continue
		}
		if skipReason(v, p, c, false) != "" {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no %s candidate matches backend=%q model=%q family=%q", role, sp.Backend, sp.Model, sp.Family)
	}
	return out, nil
}

// StartJob checks the project out, then runs the prompt in the background on the first matching
// seat that is free. It returns as soon as the job is recorded.
func (e *Engine) StartJob(ctx context.Context, sp JobSpec) (JobStatus, error) {
	if sp.Kind != "" && sp.Kind != "model" && sp.Kind != "verify" {
		return JobStatus{}, store.Invalid("kind", "a job is model or verify")
	}
	verifyOnly := sp.Kind == "verify"
	role := sp.Role
	if role == "" {
		role = "worker"
	}
	if role != "worker" && role != "reviewer" {
		return JobStatus{}, store.Invalid("role", "a job plays worker or reviewer")
	}
	if !verifyOnly && strings.TrimSpace(sp.Prompt) == "" {
		return JobStatus{}, store.Invalid("prompt", "a job needs a prompt")
	}
	var p store.Project
	if sp.Project == "" {
		if verifyOnly {
			return JobStatus{}, store.Invalid("project", "a verify job needs a project")
		}
		if strings.TrimSpace(sp.Base) != "" {
			return JobStatus{}, store.Invalid("base", "a base needs a project")
		}
	} else {
		if e.deps.Git == nil {
			return JobStatus{}, errors.New("job: the git service is not configured")
		}
		var err error
		p, err = e.deps.Store.GetProject(ctx, sp.Project)
		if err != nil {
			return JobStatus{}, err
		}
	}
	if !verifyOnly {
		if _, err := e.jobTarget(ctx, p, sp, role); err != nil {
			return JobStatus{}, err
		}
	}
	now := e.deps.Clock()
	id := "j" + strconv.FormatInt(now.UnixMilli(), 36) + strconv.FormatInt(e.jobs.serial.Add(1), 36)
	if sp.Queue {
		// A queued job waits its turn: nothing is checked out until it starts, so it starts from
		// the tip of the moment it runs.
		sp.Queue = false
		st := JobStatus{ID: id, Kind: sp.Kind, Type: jobType(sp.Kind), State: "queued", Project: p.Slug, Spec: &sp, Started: now.UnixMilli()}
		if err := e.saveJob(st); err != nil {
			return st, err
		}
		go e.jobTick(context.WithoutCancel(ctx))
		return st, nil
	}
	if verifyOnly {
		set, err := e.deps.Store.GetSettings(ctx)
		if err != nil {
			return JobStatus{}, err
		}
		if !e.acquireBuildSlot(id, set.JobBuildLimit) {
			// A direct verify start when the build gate is full waits queued, like a queued job.
			sp.Queue = false
			st := JobStatus{ID: id, Kind: sp.Kind, Type: jobType(sp.Kind), State: "queued", Project: p.Slug, Spec: &sp, Started: now.UnixMilli()}
			if err := e.saveJob(st); err != nil {
				return st, err
			}
			go e.jobTick(context.WithoutCancel(ctx))
			return st, nil
		}
		st, err := e.beginJob(ctx, id, p, sp, nil)
		if err != nil {
			e.releaseBuildSlot(id)
		}
		return st, err
	}
	return e.beginJob(ctx, id, p, sp, nil)
}

// beginJob checks the project out and runs the job in the background. preferred,
// when set, is the candidate seat the queue reserved for this job.
func (e *Engine) beginJob(ctx context.Context, id string, p store.Project, sp JobSpec, preferred *store.Candidate) (JobStatus, error) {
	verifyOnly := sp.Kind == "verify"
	role := sp.Role
	if role == "" {
		role = "worker"
	}
	var cands []store.Candidate
	if !verifyOnly {
		var err error
		if cands, err = e.jobTarget(ctx, p, sp, role); err != nil {
			return JobStatus{}, err
		}
		if preferred != nil {
			for i := range cands {
				if cands[i].Backend == preferred.Backend && cands[i].Model == preferred.Model {
					pc := cands[i]
					copy(cands[1:i+1], cands[:i])
					cands[0] = pc
					break
				}
			}
		}
	}
	now := e.deps.Clock()
	var wtPath, wtCommit string
	if p.Slug == "" {
		// A job with no project runs in a new empty scratch folder, untouched by any repository.
		wtPath = filepath.Join(e.jobDir(id), "scratch")
		if err := os.MkdirAll(wtPath, 0o700); err != nil {
			return JobStatus{}, fmt.Errorf("job scratch folder: %w", err)
		}
	} else {
		base := strings.TrimSpace(sp.Base)
		if base == "" {
			if base = p.ReleaseBranch; base == "" {
				base = "HEAD"
			}
		}
		// The checkout is part of the job, so the job's timeout bounds it too: a
		// stuck fetch or checkout can never hold a job or the queue for ever.
		prepCtx, cancelPrep := context.WithTimeout(ctx, jobTimeout(sp))
		defer cancelPrep()
		// A project's clone lags the repository it was cloned from, so start from the freshly fetched tip.
		_ = e.deps.Git.Fetch(prepCtx, p.RepoPath)
		rev := base
		if tip, terr := e.deps.Git.BranchTip(prepCtx, p.RepoPath, base); terr == nil && base != "HEAD" {
			rev = tip
		}
		wt, err := e.deps.Git.AddReviewWorktree(prepCtx, p.RepoPath, p.Slug, "job-"+id, rev)
		if err != nil {
			return JobStatus{}, fmt.Errorf("job checkout: %w", err)
		}
		wtPath, wtCommit = wt.Path, wt.Commit
	}
	st := JobStatus{ID: id, Kind: sp.Kind, Type: jobType(sp.Kind), State: "running", Project: p.Slug, Worktree: wtPath, Base: wtCommit, Started: now.UnixMilli()}
	promptPath := filepath.Join(e.jobDir(id), "prompt.md")
	if err := os.MkdirAll(e.jobDir(id), 0o700); err != nil {
		return st, err
	}
	if err := e.saveJob(st); err != nil {
		return st, err
	}
	if err := os.WriteFile(promptPath, []byte(sp.Prompt), 0o600); err != nil {
		return st, err
	}
	done := make(chan struct{})
	e.jobs.mu.Lock()
	if e.jobs.live == nil {
		e.jobs.live = map[string]chan struct{}{}
	}
	e.jobs.live[id] = done
	if e.jobs.cancel == nil {
		e.jobs.cancel, e.jobs.apiType, e.jobs.cancelled = map[string]context.CancelFunc{}, map[string]string{}, map[string]bool{}
	}
	e.jobs.mu.Unlock()
	e.openCallNumber(id)
	go func() {
		defer func() {
			e.jobs.mu.Lock()
			delete(e.jobs.live, id)
			delete(e.jobs.leases, id)
			delete(e.jobs.builds, id)
			delete(e.jobs.stage, id)
			delete(e.jobs.cancel, id)
			delete(e.jobs.apiType, id)
			delete(e.jobs.cancelled, id)
			delete(e.jobs.fromQueue, id)
			e.jobs.mu.Unlock()
			dropPrivateHomes(e.jobDir(id))
			close(done)
			// The next queued job starts as soon as this one ends.
			e.jobTick(context.WithoutCancel(ctx))
		}()
		if verifyOnly {
			e.runVerifyJob(context.WithoutCancel(ctx), p, st, sp)
			return
		}
		e.runJob(context.WithoutCancel(ctx), p, st, sp, role, cands, promptPath)
	}()
	return st, nil
}

// backendAccount is the account a backend's jobs count against: its account
// label, or its own name when unlabelled.
func backendAccount(b store.Backend) string {
	if a := strings.TrimSpace(b.Account); a != "" {
		return a
	}
	return b.Name
}

// acquireJobLease reserves seat and account for job id when the seat is free
// and the account is under its limit.
func (e *Engine) acquireJobLease(id, seat, account string, perAccount int) bool {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	if e.jobs.leases == nil {
		e.jobs.leases = map[string]jobLease{}
	}
	if seat != "" {
		for other, l := range e.jobs.leases {
			if other != id && l.seat == seat {
				return false
			}
		}
	}
	if account != "" && perAccount > 0 {
		n := 0
		for other, l := range e.jobs.leases {
			if other != id && l.account == account {
				n++
			}
		}
		if n >= perAccount {
			return false
		}
	}
	e.jobs.leases[id] = jobLease{seat: seat, account: account}
	return true
}

func (e *Engine) releaseJobLease(id string) {
	e.jobs.mu.Lock()
	delete(e.jobs.leases, id)
	e.jobs.mu.Unlock()
}

func (e *Engine) jobLeaseSeat(id string) string {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	return e.jobs.leases[id].seat
}

// jobLeases returns a copy of e.jobs.leases taken under e.jobs.mu.
func (e *Engine) jobLeases() map[string]jobLease {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	out := make(map[string]jobLease, len(e.jobs.leases))
	for id, l := range e.jobs.leases {
		out[id] = l
	}
	return out
}

// clearJobQueueState removes the queue seat state left in dir by a job.
func clearJobQueueState(dir string) error {
	path := filepath.Join(dir, "queue-seat.json")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear job queue state %s: %w", path, err)
	}
	return nil
}

func (e *Engine) jobRunningCount() int {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	return len(e.jobs.live)
}

// acquireBuildSlot reserves a node build slot for verify job id when fewer
// than limit are held; a job that already holds one gets it again.
func (e *Engine) acquireBuildSlot(id string, limit int) bool {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	if e.jobs.builds == nil {
		e.jobs.builds = map[string]bool{}
	}
	if e.jobs.builds[id] {
		return true
	}
	if limit > 0 && len(e.jobs.builds) >= limit {
		return false
	}
	e.jobs.builds[id] = true
	return true
}

func (e *Engine) releaseBuildSlot(id string) {
	e.jobs.mu.Lock()
	delete(e.jobs.builds, id)
	e.jobs.mu.Unlock()
}

// jobTick starts as many queued jobs as free seats and the per-account and node
// limits allow, oldest first. A job that cannot start yet is skipped so it
// never blocks a younger job that can. It runs after every job and on the
// engine's periodic tick, so a queue left by a restart picks up again by itself.
func (e *Engine) jobTick(ctx context.Context) {
	e.mu.Lock()
	held := e.holding
	e.mu.Unlock()
	if held {
		return
	}
	e.jobs.pickMu.Lock()
	defer e.jobs.pickMu.Unlock()
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	rows, err := e.deps.Store.ListJobRows(ctx, 500)
	if err != nil {
		return
	}
	backends, err := e.deps.Store.ListBackends(ctx)
	if err != nil {
		return
	}
	accounts := map[string]string{}
	for _, b := range backends {
		accounts[b.Name] = backendAccount(b)
	}
	for i := len(rows) - 1; i >= 0; i-- { // oldest first
		var st JobStatus
		if json.Unmarshal(rows[i].Body, &st) != nil {
			continue
		}
		if st.State != "queued" || st.Spec == nil {
			continue
		}
		now := e.deps.Clock()
		waited := now.Sub(time.UnixMilli(st.Started))
		limit := jobTimeout(*st.Spec)
		if waited >= limit {
			st.State, st.Error, st.Finished = "failed", "timed out waiting in the queue", now.UnixMilli()
			_ = e.saveJob(st)
			continue
		}
		if e.jobRunningCount() >= set.JobNodeLimit {
			break
		}
		var p store.Project
		if st.Project != "" {
			var perr error
			p, perr = e.deps.Store.GetProject(ctx, st.Project)
			if perr != nil {
				st.State, st.Error, st.Finished = "failed", perr.Error(), e.deps.Clock().UnixMilli()
				_ = e.saveJob(st)
				continue
			}
		}
		verifyOnly := st.Kind == "verify"
		if verifyOnly && !e.acquireBuildSlot(st.ID, set.JobBuildLimit) {
			// The build gate is full: skip this build job so a model job behind it can start.
			continue
		}
		var chosen *store.Candidate
		if !verifyOnly {
			role := st.Spec.Role
			if role == "" {
				role = "worker"
			}
			cands, terr := e.jobTarget(ctx, p, *st.Spec, role)
			if terr != nil {
				st.State, st.Error, st.Finished = "failed", terr.Error(), e.deps.Clock().UnixMilli()
				_ = e.saveJob(st)
				continue
			}
			for _, c := range cands {
				seat := modelKey(c.Backend, c.Model)
				account := accounts[c.Backend]
				if account == "" {
					account = c.Backend
				}
				if e.acquireJobLease(st.ID, seat, account, set.JobPerAccountLimit) {
					cc := c
					chosen = &cc
					break
				}
			}
			if chosen == nil {
				continue
			}
		}
		e.jobs.mu.Lock()
		if e.jobs.fromQueue == nil {
			e.jobs.fromQueue = map[string]bool{}
		}
		e.jobs.fromQueue[st.ID] = true
		e.jobs.mu.Unlock()
		spec := *st.Spec
		spec.TimeoutSeconds = max(1, int((limit-waited)/time.Second))
		_, err = e.beginJob(ctx, st.ID, p, spec, chosen)
		if err != nil {
			e.releaseJobLease(st.ID)
			if verifyOnly {
				e.releaseBuildSlot(st.ID)
			}
			st.State, st.Error, st.Finished = "failed", err.Error(), e.deps.Clock().UnixMilli()
			_ = e.saveJob(st)
		}
	}
}

func (e *Engine) jobIsLive(id string) bool {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	_, ok := e.jobs.live[id]
	return ok
}

// jobType reports a job's type from its kind: build for verify, model otherwise.
func jobType(kind string) string {
	if kind == "verify" {
		return "build"
	}
	return "model"
}

// jobTimeout is a job's whole-run limit: TimeoutSeconds, or two hours when unset.
func jobTimeout(sp JobSpec) time.Duration {
	if d := time.Duration(sp.TimeoutSeconds) * time.Second; d > 0 {
		return d
	}
	return 2 * time.Hour
}

func (e *Engine) runJob(ctx context.Context, p store.Project, st JobStatus, sp JobSpec, role string, cands []store.Candidate, promptPath string) {
	ctx, cancel := context.WithTimeout(ctx, jobTimeout(sp))
	defer cancel()
	e.jobs.mu.Lock()
	e.jobs.cancel[st.ID] = cancel
	e.jobs.mu.Unlock()
	finish := func(st JobStatus, err error) {
		st.Finished = e.deps.Clock().UnixMilli()
		st.State = "done"
		if err != nil {
			st.State, st.Error = "failed", err.Error()
		}
		if p.Slug == "" {
			e.retireJobScratch(&st)
		} else {
			e.retireJobCheckout(context.WithoutCancel(ctx), p, &st)
		}
		_ = e.saveJob(st)
	}
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		finish(st, err)
		return
	}
	e.jobs.mu.Lock()
	stage := e.jobs.stage[st.ID]
	e.jobs.mu.Unlock()
	dir := e.jobDir(st.ID)
	var lastInfra error
	for {
		busy := 0
		for _, c := range cands {
			v, err := e.newView(ctx)
			if err != nil {
				finish(st, err)
				return
			}
			b := v.candidateBackend(c.Backend)
			if b == nil {
				e.releaseJobLease(st.ID)
				busy++
				continue
			}
			seat := modelKey(c.Backend, c.Model)
			account := backendAccount(*b)
			if e.jobLeaseSeat(st.ID) != seat {
				e.releaseJobLease(st.ID)
			}
			if !e.acquireJobLease(st.ID, seat, account, set.JobPerAccountLimit) {
				busy++
				continue
			}
			e.jobs.mu.Lock()
			e.jobs.apiType[st.ID] = b.APIType
			wasCancelled := e.jobs.cancelled[st.ID]
			e.jobs.mu.Unlock()
			if wasCancelled {
				finish(st, errors.New("cancelled"))
				return
			}
			res, err := e.runReviewModelAs(ctx, role, stage, p, "job-"+st.ID, *b, c.Model, st.Worktree, dir, promptPath, 0)
			e.jobs.mu.Lock()
			wasCancelled = e.jobs.cancelled[st.ID]
			e.jobs.mu.Unlock()
			if wasCancelled {
				finish(st, errors.New("cancelled"))
				return
			}
			st.Backend, st.Model = c.Backend, c.Model
			if seatTaken(err) {
				e.releaseJobLease(st.ID)
				if cerr := clearJobQueueState(dir); cerr != nil {
					finish(st, cerr)
					return
				}
				busy++
				continue
			}
			if err != nil {
				outcome := classifyRun(ctx, role, err)
				if ctx.Err() != nil {
					finish(st, err)
					return
				}
				if IsInfra(outcome) {
					e.releaseJobLease(st.ID)
					if cerr := clearJobQueueState(dir); cerr != nil {
						finish(st, cerr)
						return
					}
					lastInfra = fmt.Errorf("%s/%s: %w", c.Backend, c.Model, err)
					continue
				}
				finish(st, fmt.Errorf("%s/%s: %w", c.Backend, c.Model, err))
				return
			}
			st.Reply = res.Final
			var out struct {
				Summary string   `json:"summary"`
				Files   []string `json:"files_changed"`
				Blocked string   `json:"blocked"`
			}
			if json.Unmarshal([]byte(res.Final), &out) == nil {
				st.Summary, st.Files = out.Summary, out.Files
				if out.Blocked != "" {
					finish(st, fmt.Errorf("the seat reported blocked: %s", out.Blocked))
					return
				}
			}
			finish(st, nil)
			return
		}
		if busy == 0 {
			if lastInfra != nil {
				finish(st, lastInfra)
			} else {
				finish(st, errors.New("no candidate could run the job"))
			}
			return
		}
		select {
		case <-ctx.Done():
			if lastInfra != nil {
				finish(st, lastInfra)
			} else {
				finish(st, fmt.Errorf("every matching seat stayed busy: %w", ctx.Err()))
			}
			return
		case <-time.After(jobRetryEvery):
		}
	}
}

// retireJobScratch ends a job that ran in a scratch folder: its report files are read into
// JobStatus.Report and the folder is removed. If removal fails the folder is kept (and st still
// names it), so nothing is lost. It changes st and saves nothing.
func (e *Engine) retireJobScratch(st *JobStatus) {
	if st.Worktree == "" {
		return
	}
	wt := st.Worktree
	st.Report = readJobReport(wt)
	if _, err := removeCleanPath(wt, nil); err != nil {
		log.Printf("agentflow: job %s: its scratch folder %s could not be removed: %v", st.ID, wt, err)
		return
	}
	st.Worktree = ""
}

// runVerifyJob runs the project's feedback commands on the checkout, exactly as a standalone
// review does, and records whether they passed. No model is involved.
func (e *Engine) runVerifyJob(ctx context.Context, p store.Project, st JobStatus, sp JobSpec) {
	ctx, cancel := context.WithTimeout(ctx, jobTimeout(sp))
	defer cancel()
	e.jobs.mu.Lock()
	e.jobs.cancel[st.ID] = cancel
	e.jobs.mu.Unlock()
	finish := func(err error) {
		st.Finished = e.deps.Clock().UnixMilli()
		st.State = "done"
		if err != nil {
			st.State, st.Error = "failed", err.Error()
		}
		e.retireJobCheckout(context.WithoutCancel(ctx), p, &st)
		_ = e.saveJob(st)
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, p.Slug)
	if err != nil {
		finish(err)
		return
	}
	rep, results, err := e.reviewVerify(ctx, p, st.Worktree, st.Started, set, false)
	e.jobs.mu.Lock()
	wasCancelled := e.jobs.cancelled[st.ID]
	e.jobs.mu.Unlock()
	if wasCancelled {
		finish(errors.New("cancelled"))
		return
	}
	if err != nil {
		finish(err)
		return
	}
	pass := rep.Pass
	st.Passed = &pass
	if pass {
		st.Summary = "every check passed"
	} else {
		st.Summary = reviewFindings(rep, results)
	}
	finish(nil)
}

// CancelJob stops a running job: its call is cancelled, its seat session is ended, and the job
// reports failed with "cancelled".
func (e *Engine) CancelJob(ctx context.Context, id string) error {
	e.jobs.mu.Lock()
	cancel, live := e.jobs.cancel[id]
	apiType, stage := e.jobs.apiType[id], e.jobs.stage[id]
	if live {
		e.jobs.cancelled[id] = true
	}
	e.jobs.mu.Unlock()
	if !live {
		if st, err := e.GetJob(ctx, id); err == nil && st.State == "queued" {
			st.State, st.Error, st.Finished = "failed", "cancelled", e.deps.Clock().UnixMilli()
			return e.saveJob(st)
		}
		return fmt.Errorf("job %s is not running: %w", id, store.ErrConflict)
	}
	if e.deps.Seats != nil && apiType != "" && e.deps.Seats.IsSeat(apiType) {
		_ = e.deps.Seats.Cancel(ctx, apiType, stage, e.jobDir(id))
	}
	cancel()
	return nil
}

// jobReportLimit cuts each report file kept with a finished job.
const jobReportLimit = 64 << 10
