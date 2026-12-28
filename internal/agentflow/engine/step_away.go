package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A free seat of another node also writes and reviews tasks of the builds here (M39). The task's folder goes there as
// a commit with the prompt. The answer comes back, with a commit when files were written, which is laid into the
// task's folder. Everything else about the task stays here.

// AwayStep is the writing or the review of one task by a seat of another node.
type AwayStep struct {
	ID      string `json:"id"` // the same when this node asks again after a restart
	Project string `json:"project"`
	Commit  string `json:"commit"` // holds the task's folder; no branch has it
	Seat    string `json:"seat"`   // the seat's backend, which has the same name on every node
	Model   string `json:"model"`
	Family  string `json:"family,omitempty"`
	Role    string `json:"role"`
	Answer  string `json:"answer,omitempty"`
	Prompt  string `json:"prompt"`
	Effort  int64  `json:"effort"`
	Task    string `json:"task"`
	Name    string `json:"name"`          // what is written, for the pages
	For     string `json:"for,omitempty"` // the node that asks, by its own name
}

// AwayWork is what a seat of another node made of a step.
type AwayWork struct {
	Final  string `json:"final"`
	Commit string `json:"commit,omitempty"` // holds the folder afterwards; empty when nothing changed
	Notes  string `json:"notes,omitempty"`  // of a worker that was cut off; its files are in Commit
}

// missingFiles begins what a seat of another node is told about the project's files that are not in git. The two that
// follow end it, for a writer and for a reviewer.
const (
	missingFiles = "These files of the project are not on the computer you work on: "

	writeWithoutFiles = ". A test that needs them fails here or is skipped, and that is expected. Leave such a test as it is, do not search for the files or make up new ones, " +
		"and name in your report the tests that you could not run. They run afterwards on the computer that has the files.\n"
	judgeWithoutFiles = ". The checks have run on the computer that has them, and the report above holds the results. Do not search for the files, and do not count their absence as a fault.\n"
)

// awayPrompt is a step's prompt for a seat of another node.
func awayPrompt(prompt, folder, role string, p store.Project) string {
	prompt = strings.ReplaceAll(prompt, folder, folderMark)
	if len(p.LocalFiles) == 0 {
		return prompt
	}
	advice := writeWithoutFiles
	if readsOnly(role) {
		advice = judgeWithoutFiles
	}
	return prompt + "\n\n" + missingFiles + strings.Join(p.LocalFiles, ", ") + advice
}

// folderMark stands for the task's folder in a prompt that travels: the folder has another name on every node.
const folderMark = "{{task folder}}"

// addSeatsElsewhere puts the free seats of other nodes in the view.
func (e *Engine) addSeatsElsewhere(ctx context.Context, v *view) error {
	if e.deps.SeatsElsewhere == nil || e.deps.StepAway == nil || e.deps.Git == nil {
		return nil
	}
	v.elsewhere = e.deps.SeatsElsewhere(ctx)
	if len(v.elsewhere) == 0 {
		return nil
	}
	for seat := range v.elsewhere {
		v.free[seat] = 1
	}
	open, err := e.deps.Store.OpenStages(ctx)
	for _, st := range open {
		if v.elsewhere[st.Backend] != "" {
			v.free[st.Backend]--
		}
	}
	return err
}

// shutHere leaves only the seats of other nodes free.
func (v *view) shutHere() {
	v.shut = true
	for backend := range v.free {
		if v.elsewhere[backend] == "" {
			v.free[backend] = 0
		}
	}
}

// writers are the candidates to write a task.
func (v *view) writers(p store.Project, t model.Task) []store.Candidate {
	return v.withSeatsElsewhere("worker", p, t)
}

// reviewers are the candidates to review a task.
func (v *view) reviewers(p store.Project, t model.Task) []store.Candidate {
	return v.withSeatsElsewhere("reviewer", p, t)
}

// withSeatsElsewhere are a role's own candidates for a task, and when the role uses the seat pool also the free seats
// of other nodes, right after the pool's seats here (M39). Work that needs this computer stays here.
func (v *view) withSeatsElsewhere(role string, p store.Project, t model.Task) []store.Candidate {
	own, sources := v.candidates(role, p.Slug), v.snap.ProjectSources(role, p.Slug)
	if needsThisComputer(p, t) || !slices.Contains(sources, store.SeatPool) {
		return own
	}
	var away []store.Candidate
	for _, b := range v.snap.Backends {
		if v.elsewhere[b.Name] != "" && len(b.Models) > 0 {
			away = append(away, store.Candidate{Role: role, Backend: b.Name, Model: b.Models[0].Model})
		}
	}
	return slices.Insert(own, v.endOfPool(sources, own), away...)
}

// endOfPool is the place in a list of candidates where the source behind the seat pool begins.
func (v *view) endOfPool(sources []string, list []store.Candidate) int {
	behind := map[store.CandidateRef]bool{}
	for _, source := range sources[slices.Index(sources, store.SeatPool)+1:] {
		for _, ref := range v.snap.Serving(source) {
			behind[ref] = true
		}
	}
	for i, c := range list {
		if behind[store.CandidateRef{Backend: c.Backend, Model: c.Model}] {
			return i
		}
	}
	return len(list)
}

// needsThisComputer says that a task reads folders outside the repository, which other nodes do not have: research does,
// and a task that names one of the project's folders. Files of the project that are not in git are needed by checks,
// and those run here.
func needsThisComputer(p store.Project, t model.Task) bool {
	if t.IsResearch() {
		return true
	}
	for _, folder := range p.Research.Read {
		if strings.Contains(t.Prompt, folder) {
			return true
		}
	}
	return false
}

// SeatsToLend are the seats here that could write a task for another node now: none while this computer takes no work.
func (e *Engine) SeatsToLend(ctx context.Context) ([]string, error) {
	v, err := e.ownView(ctx)
	if err != nil || v.hold || e.deps.Git == nil || e.Busy(ctx) != "" {
		return nil, err
	}
	var out []string
	for _, c := range v.snap.Serving(store.SeatPool) {
		if skipReason(v, store.Project{}, store.Candidate{Role: "worker", Backend: c.Backend, Model: c.Model}, true) == "" {
			out = append(out, c.Backend)
		}
	}
	return out, nil
}

// isElsewhere says that a seat works at another node, which does its calls.
func (e *Engine) isElsewhere(ctx context.Context, seat string) bool {
	if e.deps.StepAway == nil || e.deps.Git == nil {
		return false
	}
	away, err := e.deps.Store.SeatsAway(ctx)
	return err == nil && away[seat] == store.SeatAway
}

// workAway has a seat of another node do a call, and lays its work into the call's folder.
func (e *Engine) workAway(ctx context.Context, req runner.Request) (runner.Result, error) {
	proj, err := e.deps.Store.GetProject(ctx, req.Job.Project)
	if err != nil {
		return runner.Result{}, err
	}
	prompt, err := os.ReadFile(req.PromptPath)
	if err != nil {
		return runner.Result{}, fmt.Errorf("read the stage prompt: %w", err)
	}
	commit, err := e.deps.Git.CommitAside(ctx, proj.RepoPath, req.Workdir)
	if err != nil {
		return runner.Result{}, err
	}
	home := context.WithoutCancel(ctx)
	defer e.deps.Git.DropAside(home, proj.RepoPath, commit)
	step := AwayStep{
		ID: awayID(req, prompt), Project: proj.Slug, Commit: commit, Seat: req.Backend.Name, Model: req.Model, Family: req.Family,
		Role: req.Role, Answer: req.Answer, Prompt: awayPrompt(string(prompt), req.Workdir, req.Role, proj),
		Effort: req.Job.Effort, Task: req.Job.Task, Name: e.stepName(ctx, req.Job),
	}
	note := filepath.Join(req.StageDir, awayFile)
	if err := os.WriteFile(note, []byte(step.ID), 0o600); err != nil {
		return runner.Result{}, err
	}
	work, err := e.deps.StepAway(ctx, step, func() { heard(req) })
	if _, gone := os.Stat(note); isDetached(err) && gone != nil {
		return runner.Result{}, ctx.Err() // the step was called off, not only left alone
	}
	if err = errors.Join(err, e.takeWork(home, proj, req, work)); err != nil {
		return runner.Result{}, err
	}
	return runner.Result{Final: strings.ReplaceAll(work.Final, folderMark, req.Workdir)}, nil
}

// takeWork puts what a seat of another node wrote into the task's folder, and keeps the notes of one that was cut off.
func (e *Engine) takeWork(ctx context.Context, proj store.Project, req runner.Request, work AwayWork) error {
	if work.Commit != "" {
		defer e.deps.Git.DropAside(ctx, proj.RepoPath, work.Commit)
		if err := e.deps.Git.LayDown(ctx, proj.RepoPath, req.Workdir, work.Commit); err != nil {
			return fmt.Errorf("lay the work of %s into the task's folder: %w", req.Backend.Name, err)
		}
	}
	return runner.KeepCutOffNotes(req.StageDir, strings.ReplaceAll(work.Notes, folderMark, req.Workdir))
}

// awayFile notes in a stage's folder which step another node does for it. Without it nobody waits for the step.
const awayFile = "away.txt"

// stopAway calls off what another node does for a stage.
func (e *Engine) stopAway(ctx context.Context, st model.Stage) {
	note := filepath.Join(e.StageDir(st.ID), awayFile)
	id, err := os.ReadFile(note)
	if err != nil {
		return
	}
	if err := os.Remove(note); err != nil {
		log.Printf("agentflow: stage %d: %v", st.ID, err)
	}
	if e.deps.StopStep != nil {
		e.deps.StopStep(ctx, st.Backend, string(id))
	}
}

// awayID names a step by its stage and its prompt, so that a node that asks twice gets one piece of work.
func awayID(req runner.Request, prompt []byte) string {
	sum := sha256.Sum256(prompt)
	return fmt.Sprintf("%d-%s", req.Job.Stage, hex.EncodeToString(sum[:8]))
}

func heard(req runner.Request) {
	if req.OnEvent != nil {
		req.OnEvent(runner.Event{Type: "working on another node"})
	}
}

// stepName is the first file that the task of a job names, or else its key.
func (e *Engine) stepName(ctx context.Context, job runner.Job) string {
	if st, err := e.deps.Store.GetStage(ctx, job.Stage); err == nil {
		if file := e.stageFile(ctx, st); file != "" {
			return file
		}
	}
	return job.Task
}

// errSeatNotFree says that the seat asked for has work of its own.
var errSeatNotFree = &runner.Error{Class: runner.ErrSeatBusy, Msg: "the seat is not free"}

// WorkForAnother does a step for another node with a seat of this one. The commit it returns has no branch;
// DropWork lets it go.
func (e *Engine) WorkForAnother(ctx context.Context, step AwayStep) (AwayWork, error) {
	proj, err := e.deps.Store.GetProject(ctx, step.Project)
	if err != nil {
		return AwayWork{}, err
	}
	name := "step-" + step.ID
	number, err := e.lendSeat(ctx, step, name)
	if err != nil {
		return AwayWork{}, err
	}
	defer e.closeCallNumber(name)
	defer e.lent.give(step.Seat)
	tree, err := e.deps.Git.ReadingCopy(ctx, proj.RepoPath, proj.Slug, name, step.Commit)
	if err != nil {
		return AwayWork{}, err
	}
	defer e.dropReadingCopy(context.WithoutCancel(ctx), proj, name)
	req, err := e.lentRequest(ctx, proj, step, tree.Path, number)
	if err != nil {
		return AwayWork{}, err
	}
	var seen atomic.Int64
	res, err := e.runWatched(ctx, req, 0, &seen)
	if err != nil && ctx.Err() != nil {
		_ = e.deps.Seats.Cancel(context.WithoutCancel(ctx), req.Backend.APIType, number, req.StageDir)
	}
	if err != nil {
		return e.cutOffWork(context.WithoutCancel(ctx), proj, req), err
	}
	work := AwayWork{Final: strings.ReplaceAll(res.Final, tree.Path, folderMark)}
	if !readsOnly(step.Role) {
		work.Commit, err = e.deps.Git.CommitAside(ctx, proj.RepoPath, tree.Path)
	}
	return work, err
}

// cutOffWork is what a worker for another node leaves when it is cut off: its files and its notes. One that had not
// begun leaves nothing.
func (e *Engine) cutOffWork(ctx context.Context, proj store.Project, req runner.Request) AwayWork {
	notes := runner.CutOffNotes(req.StageDir)
	if notes == "" || readsOnly(req.Role) {
		return AwayWork{}
	}
	commit, err := e.deps.Git.CommitAside(ctx, proj.RepoPath, req.Workdir)
	if err != nil {
		log.Printf("agentflow: the files of %s for another node are lost: %v", req.Backend.Name, err)
	}
	return AwayWork{Commit: commit, Notes: strings.ReplaceAll(notes, req.Workdir, folderMark)}
}

// DropWork lets the commit of a finished step go, once the other node has it.
func (e *Engine) DropWork(ctx context.Context, project, commit string) error {
	proj, err := e.deps.Store.GetProject(ctx, project)
	if err != nil {
		return err
	}
	return e.deps.Git.DropAside(ctx, proj.RepoPath, commit)
}

// lendSeat takes a free seat for another node's step, so that no build here gets it meanwhile.
func (e *Engine) lendSeat(ctx context.Context, step AwayStep, name string) (int64, error) {
	v, err := e.ownView(ctx)
	if err != nil {
		return 0, err
	}
	b := v.candidateBackend(step.Seat)
	if b == nil || b.Retired || !e.isSeatAPI(b.APIType) || v.free[step.Seat] <= 0 || v.down[step.Seat] || v.hold {
		return 0, errSeatNotFree
	}
	if !e.lent.take(step.Seat, SeatJob{Project: step.Project, Effort: step.Effort, Task: step.Task, Name: step.Name, Role: step.Role, For: step.For, LastOutput: e.deps.Clock().UnixMilli()}) {
		return 0, errSeatNotFree
	}
	return e.openCallNumber(name), nil
}

// limitReader bounds how long a command of a role that only reads may take.
func limitReader(req *runner.Request, set store.Settings) {
	if readsOnly(req.Role) {
		req.CommandLimit, req.CommandHint = time.Duration(set.Tuned(store.TuneReaderRun))*time.Minute, checksRanAlready
	}
}

// lentRequest is the call that does another node's step in a folder of this one.
func (e *Engine) lentRequest(ctx context.Context, proj store.Project, step AwayStep, folder string, number int64) (runner.Request, error) {
	b, err := e.deps.Store.GetBackend(ctx, step.Seat)
	if err != nil {
		return runner.Request{}, err
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, proj.Slug)
	if err != nil {
		return runner.Request{}, err
	}
	dir := e.StageDir(number)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return runner.Request{}, err
	}
	prompt := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(prompt, []byte(strings.ReplaceAll(step.Prompt, folderMark, folder)), 0o600); err != nil {
		return runner.Request{}, err
	}
	be := runner.Backend{Name: b.Name, Host: b.Host, APIType: b.APIType, CLIPath: b.CLIPath, Slots: b.Slots}
	req := runner.Request{
		Role: step.Role, Answer: step.Answer, Backend: be, Model: step.Model, Family: step.Family, Workdir: folder, StageDir: dir,
		PromptPath: prompt, Message: promptMessage, Budget: roleTimeout(set, step.Role),
		Job:     runner.Job{Project: step.Project, Effort: step.Effort, Stage: number, Task: step.Task},
		OnEvent: func(runner.Event) { e.lent.beat(step.Seat, e.deps.Clock().UnixMilli()) },
	}
	limitReader(&req, set)
	return req, nil
}
