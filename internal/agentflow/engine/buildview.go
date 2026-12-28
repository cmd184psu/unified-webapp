package engine

import (
	"context"
	"errors"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The build screen: how far a build is, how long it still takes, and what every file is waiting for. All of
// it is counted by code from the stages (U11), in one request that reads each table once (U3).

// Phase is where an effort stands on its way from documents to merged code.
type Phase string

const (
	PhaseDocuments Phase = "documents" // no requirements yet
	PhaseReading   Phase = "reading"   // a model reads the requirements
	PhaseQuestions Phase = "questions" // the owner has questions to answer
	PhasePlanning  Phase = "planning"
	PhaseReview    Phase = "review" // the plan is reviewed
	PhaseQueued    Phase = "queued" // planned or agreed, and not started
	PhaseBuilding  Phase = "building"
	PhasePaused    Phase = "paused"
	PhaseStopped   Phase = "stopped" // it cannot go on by itself
	PhaseDone      Phase = "done"
)

// What a file is waiting for or going through.
const (
	FileWaiting  = "waiting"
	FileWriting  = "writing"
	FileChecking = "checking"
	FileAccount  = "account" // every account that could do it is used up
	FileHeld     = "held"    // the owner has to settle something
	FileDone     = "done"
)

// BuildFile is one task of the build: a file, its test, and whoever works on it now.
type BuildFile struct {
	Task  string `json:"task"`
	Name  string `json:"name"`
	Title string `json:"title"`
	Part  string `json:"part,omitempty"`
	State string `json:"state"`
	// Reason says why it waits or is held.
	Reason  string `json:"reason,omitempty"`
	Stage   int64  `json:"stage,omitempty"`
	Role    string `json:"role,omitempty"`
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
	Seat    bool   `json:"seat,omitempty"` // it runs in a terminal that can be watched
	Peer    string `json:"peer,omitempty"` // the paired node that terminal is on, empty for this one
	Tries   int    `json:"tries,omitempty"`
	// LastOutput is when its stage last produced anything (Unix ms).
	LastOutput int64 `json:"last_output,omitempty"`

	after []string
	begun int64 // when its first try began (Unix ms)
}

// StepWorker is who does the step that belongs to no file: the plan, its review, a check of the finished program.
type StepWorker struct {
	Stage   int64  `json:"stage"`
	Role    string `json:"role"`
	Backend string `json:"backend"`
	Model   string `json:"model,omitempty"`
	Seat    bool   `json:"seat,omitempty"` // it runs in a terminal that can be watched
}

// BuildView is everything the build screen shows about one effort.
type BuildView struct {
	Project string      `json:"project"`
	Effort  int64       `json:"effort"`
	Title   string      `json:"title"`
	Phase   Phase       `json:"phase"`
	Percent int         `json:"percent"`
	Files   []BuildFile `json:"files"`
	Needs   []Need      `json:"needs"`
	// MinutesLeft is an estimate from past runs, 0 when there is nothing to go by.
	MinutesLeft int `json:"minutes_left"`
	// LastProgress is the newest thing any worker produced (Unix ms).
	LastProgress int64 `json:"last_progress,omitempty"`
	// Waiting says why nothing goes on although nothing needs the owner.
	Waiting string `json:"waiting,omitempty"`
	// Step says what is still done to a program whose files are all finished.
	Step string `json:"step,omitempty"`
	// Worker does the step that runs now, nil while none does or while it works on a file.
	Worker   *StepWorker `json:"worker,omitempty"`
	Started  int64       `json:"started,omitempty"`
	Finished int64       `json:"finished,omitempty"`
	// Node is the node that does the build when this one has lent it out, and Silent says that it does not answer.
	Node   string `json:"node,omitempty"`
	Silent bool   `json:"silent,omitempty"`
	// Nodes are the other nodes it could go to.
	Nodes []string `json:"nodes,omitempty"`
}

// BeforeBuild says whether the requirements are still being read or planned.
func (v BuildView) BeforeBuild() bool { return beforeBuild(v.Phase) }

// Card is the build in short, for the Projects page.
func (v BuildView) Card() WorkCard {
	return WorkCard{Project: v.Project, Effort: v.Effort, Title: v.Title, Phase: v.Phase, Percent: v.Percent, MinutesLeft: v.MinutesLeft,
		LastProgress: v.LastProgress, Waiting: v.Waiting, Step: v.Step, Busy: busyFiles(v.Files), Needs: v.Needs, Node: v.Node}
}

// BuildView reads where an effort stands.
func (e *Engine) BuildView(ctx context.Context, project string, effort int64) (BuildView, error) {
	ef, err := e.deps.Store.GetEffort(ctx, effort)
	if err != nil {
		return BuildView{}, err
	}
	needs, err := e.OwnerNeeds(ctx)
	if err != nil {
		return BuildView{}, err
	}
	return e.buildViewOf(ctx, project, ef, needsOf(needs, effort))
}

func (e *Engine) buildViewOf(ctx context.Context, project string, ef model.Effort, needs []Need) (BuildView, error) {
	v := BuildView{Project: project, Effort: ef.ID, Title: ef.Title, Files: []BuildFile{}, Needs: needs}
	files, err := e.buildFiles(ctx, project, ef.ID)
	if err != nil {
		return v, err
	}
	v.Files = append(v.Files, files...)
	markHeld(v.Files, needs)
	v.Percent = percentDone(v.Files)
	if v.Started, v.Finished, err = e.buildTimes(ctx, ef); err != nil {
		return v, err
	}
	if v.Phase, err = e.phaseOf(ctx, ef, len(files) > 0); err != nil {
		return v, err
	}
	if beforeBuild(v.Phase) || v.Phase == PhaseQueued && len(files) == 0 {
		err = e.planTimes(ctx, ef.ID, &v)
		return v, err
	}
	v.LastProgress = newestOutput(v.Files)
	if v.Phase == PhaseBuilding {
		err = e.buildProgress(ctx, ef.ID, &v)
	}
	return v, err
}

func beforeBuild(p Phase) bool {
	switch p {
	case PhaseDocuments, PhaseReading, PhaseQuestions, PhasePlanning, PhaseReview:
		return true
	}
	return false
}

// buildFiles is the state of every task of the effort's queue, in queue order. An effort without one has none.
func (e *Engine) buildFiles(ctx context.Context, project string, effort int64) ([]BuildFile, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if errors.Is(err, store.ErrNotFound) || err == nil && len(tasks) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	statuses, err := e.TaskStatuses(ctx, project, effort)
	if err != nil {
		return nil, err
	}
	attempts, err := e.deps.Store.EffortAttempts(ctx, effort)
	if err != nil {
		return nil, err
	}
	stages, err := e.deps.Store.EffortAttemptStages(ctx, effort)
	if err != nil {
		return nil, err
	}
	seats, err := e.terminalBackends(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]BuildFile, 0, len(tasks))
	for _, t := range tasks {
		f := fileOf(t, statuses[t.Key])
		tries := attempts[t.ID]
		f.Tries = len(tries)
		if n := len(tries); n > 0 && tries[n-1].Outcome == "" {
			f.begun = tries[0].Started
			e.addWorker(&f, stages[tries[n-1].ID], seats)
		}
		out = append(out, f)
	}
	return out, nil
}

func fileOf(t model.Task, status model.Status) BuildFile {
	f := BuildFile{Task: t.Key, Name: nameOf(t), Title: t.Title, Part: t.Phase, State: FileWaiting, Reason: t.WaitingReason, after: t.DependsOn}
	if t.Cluster != "" && !strings.HasPrefix(t.Cluster, model.LoneCheck) { // a file that is checked alone has no group
		f.Part = t.Cluster
	}
	switch status {
	case model.StatusPassed, model.StatusOverridden:
		f.State, f.Reason = FileDone, ""
	case model.StatusRunning:
		f.State = FileWriting
	default:
		if strings.Contains(t.WaitingReason, "is used up") {
			f.State = FileAccount
		}
	}
	return f
}

// nameOf is the name a task goes by on the page: the file it writes. The setup task of a group goes by the
// tests it writes, and the closing task, which writes nothing, by what it does.
func nameOf(t model.Task) string {
	switch {
	case t.ClosesCluster():
		if strings.HasPrefix(t.Cluster, model.LoneCheck) && len(t.FilesTouched) > 0 {
			return t.FilesTouched[0] + ": tests and review"
		}
		return t.Cluster + ": tests and review"
	case len(t.FilesTouched) == 0:
		return t.Key
	}
	if tests := testFilesOf(t.TaskDef); t.Part == model.PartSetup && len(tests) > 0 {
		return tests[0]
	}
	return t.FilesTouched[0]
}

// addWorker says who works on the file, from the attempt's open stage. A file between two stages keeps the
// state of the one that just ended.
func (e *Engine) addWorker(f *BuildFile, stages []model.Stage, seats map[string]bool) {
	if len(stages) == 0 || f.State == FileDone {
		return
	}
	st := stages[len(stages)-1]
	if st.Role != "worker" {
		f.State = FileChecking
	} else if f.State != FileAccount {
		f.State = FileWriting
	}
	if st.State != model.StageDone {
		f.Stage, f.Role, f.Backend, f.Model, f.Seat = st.ID, st.Role, st.Backend, st.Model, seats[st.Backend]
		f.LastOutput = e.pulse.since(st.ID, st.Started)
	}
}

// terminalBackends are the backends whose work can be watched in a terminal.
func (e *Engine) terminalBackends(ctx context.Context) (map[string]bool, error) {
	backends, err := e.deps.Store.ListBackends(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, b := range backends {
		out[b.Name] = b.APIType == "freebuff_seat"
	}
	return out, nil
}

func markHeld(files []BuildFile, needs []Need) {
	for i := range files {
		for _, n := range needs {
			if n.Task == files[i].Task && files[i].State != FileDone {
				files[i].State, files[i].Reason = FileHeld, n.Message
			}
		}
	}
}

// percentDone counts two steps for each file: written, and checked.
func percentDone(files []BuildFile) int {
	if len(files) == 0 {
		return 0
	}
	steps := 0
	for _, f := range files {
		switch f.State {
		case FileDone:
			steps += 2
		case FileChecking:
			steps++
		}
	}
	all := 2 * len(files)
	return (100*steps + all/2) / all
}

func newestOutput(files []BuildFile) int64 {
	var newest int64
	for _, f := range files {
		newest = max(newest, f.LastOutput)
	}
	return newest
}

// timeLeft estimates the minutes left from the build's own finished files, or from other builds until it has some.
func (e *Engine) timeLeft(ctx context.Context, effort int64, v *BuildView) error {
	each, err := e.deps.Store.TypicalTask(ctx, effort)
	if err != nil {
		return err
	}
	if each == 0 {
		if each, err = e.deps.Store.TypicalTask(ctx, 0); err != nil {
			return err
		}
	}
	v.MinutesLeft = minutesLeft(v.Files, each, max(busyFiles(v.Files), 1), time.Now())
	return nil
}

// busyFiles counts the files somebody works on now.
func busyFiles(files []BuildFile) int {
	n := 0
	for _, f := range files {
		if f.State == FileWriting || f.State == FileChecking {
			n++
		}
	}
	return n
}

// minutesLeft is the larger of two estimates: the files left shared out over the workers, and the longest
// chain of files that wait for each other. A file that already takes longer than the others did is expected to need as
// much again as it is over. Held files are not counted: they wait for the owner.
func minutesLeft(files []BuildFile, each time.Duration, workers int, now time.Time) int {
	open := map[string][]string{}
	for _, f := range files {
		if f.State != FileDone && f.State != FileHeld {
			open[f.Task] = f.after
		}
	}
	if len(open) == 0 || each <= 0 {
		return 0
	}
	longest := 0
	for key := range open {
		longest = max(longest, chainLength(key, open, map[string]bool{}))
	}
	rounds := max((len(open)+workers-1)/workers, longest)
	left := time.Duration(rounds)*each + longestOver(files, each, now)
	return max(int(left.Round(time.Minute)/time.Minute), 1)
}

// longestOver is how far the slowest file in work is over the usual time.
func longestOver(files []BuildFile, each time.Duration, now time.Time) time.Duration {
	var most time.Duration
	for _, f := range files {
		if f.begun > 0 && (f.State == FileWriting || f.State == FileChecking) {
			most = max(most, now.Sub(time.UnixMilli(f.begun))-each)
		}
	}
	return most
}

// chainLength counts the open files that must finish one after another up to this one. seen stops a circle.
func chainLength(key string, open map[string][]string, seen map[string]bool) int {
	after, isOpen := open[key]
	if !isOpen || seen[key] {
		return 0
	}
	seen[key] = true
	longest := 0
	for _, before := range after {
		longest = max(longest, chainLength(before, open, seen))
	}
	delete(seen, key)
	return longest + 1
}
