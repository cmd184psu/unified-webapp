package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerProjects(mux muxer) {
	mux.HandleFunc("GET /api/projects", a.listProjects)
	mux.HandleFunc("POST /api/projects", a.createProject)
	mux.HandleFunc("POST /api/projects/git-init", a.gitInit)
	mux.HandleFunc("POST /api/projects/_all_", a.dropAllProjects)
	mux.HandleFunc("GET /api/projects/{slug}", a.getProject)
	mux.HandleFunc("PATCH /api/projects/{slug}", a.patchProject)
	mux.HandleFunc("DELETE /api/projects/{slug}", a.deleteProject)
	mux.HandleFunc("GET /api/projects/{slug}/limits", a.getLimits)
	mux.HandleFunc("PUT /api/projects/{slug}/limits", a.putLimits)
	mux.HandleFunc("GET /api/projects/{slug}/definition-of-done", a.getDefinitionOfDone)
	mux.HandleFunc("POST /api/projects/{slug}/rulings", a.addRuling)
}

// flexStrings converts a JSON object of numbers and strings to the text the
// store parses, so a setting can be sent as 9 or "9" and a limit as "45m". A
// value of any other type is a 400 naming prefix+key.
func flexStrings(w http.ResponseWriter, in map[string]json.RawMessage, prefix string) (map[string]string, bool) {
	out := make(map[string]string, len(in))
	for k, raw := range in {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			out[k] = s
			continue
		}
		var n json.Number
		if err := json.Unmarshal(raw, &n); err != nil {
			badRequest(w, prefix+k, prefix+k+" must be a number or a string")
			return nil, false
		}
		out[k] = n.String()
	}
	return out, true
}

// WorkItem is the stage a running task is in right now (PJ5).
type WorkItem struct {
	Task         string `json:"task"`
	Attempt      int    `json:"attempt"`
	Stage        int64  `json:"stage"`
	Role         string `json:"role"`
	Backend      string `json:"backend"`
	Seat         string `json:"seat"`
	Model        string `json:"model"`
	ProgressNote string `json:"progress_note"`
	State        string `json:"state"`
	Started      int64  `json:"started"`
}

// PluginView is a pinned runner plugin (OA3).
type PluginView struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ProjectView is a project with what the overview shows: run state, active
// effort, task progress and the stages in flight.
type ProjectView struct {
	Slug         string   `json:"slug"`
	RepoPath     string   `json:"repo_path"`
	ModelScope   string   `json:"model_scope"`
	FeedbackCmds []string `json:"feedback_cmds"`
	// DefinitionOfDone is the project's override, null when it is derived.
	DefinitionOfDone []string          `json:"definition_of_done"`
	Limits           map[string]string `json:"limits"`
	Cleanup          bool              `json:"cleanup_enabled"`
	Plugins          []PluginView      `json:"plugins"`
	// Toolchains are the host toolchains the sandbox mounts (AF-6).
	Toolchains []string `json:"toolchains"`
	// FeedbackEnv is set for every feedback command.
	FeedbackEnv         map[string]string `json:"feedback_env"`
	RequiredFeedbackEnv []string          `json:"required_feedback_env,omitempty"`
	// WorkerEnv is set for every worker model stage (AF-14).
	WorkerEnv map[string]string `json:"worker_env"`
	// VerifyInCopy runs feedback commands on a copy of the worktree.
	VerifyInCopy bool `json:"verify_in_copy"`
	// Sandbox is host or docker (AF-12).
	Sandbox string `json:"sandbox"`
	// DockerImage, DockerNetwork, DockerMounts and DockerSELinux describe the
	// container a docker project's stages run in.
	DockerImage   string   `json:"docker_image"`
	DockerNetwork string   `json:"docker_network"`
	DockerMounts  []string `json:"docker_mounts"`
	DockerSELinux bool     `json:"docker_selinux"`
	// BaseBranch is the branch a new effort starts from (AF-15); empty uses HEAD.
	BaseBranch    string `json:"base_branch"`
	ReleaseBranch string `json:"release_branch"`
	// PublishRemote is the git remote the release branch is synced from and published to; empty keeps delivery local.
	PublishRemote string `json:"publish_remote"`
	// KeepMergedBranches stops the retirement of an effort's branches once the release branch contains them.
	KeepMergedBranches bool `json:"keep_merged_branches"`
	// Unsandboxed runs the project's feedback commands directly on the host, without the host sandbox.
	Unsandboxed bool `json:"unsandboxed"`
	// AllowSameFamilyReview lets the worker's own model family, or the worker's own model, review (test projects only; the UI warns).
	AllowSameFamilyReview bool `json:"allow_same_family_review"`
	// MaxRunningEfforts caps concurrently running efforts (AF-15).
	MaxRunningEfforts int `json:"max_running_efforts"`
	// Research is what the project's research tasks may use (N11).
	Research model.ResearchSetup `json:"research"`
	// LocalFiles are files that are not in git and that every working copy gets a link to.
	LocalFiles []string `json:"local_files"`
	// ReviewDrySpell is the active effort's dry-spell warning, empty when there is none (FR7/D10).
	ReviewDrySpell string               `json:"review_dry_spell,omitempty"`
	Created        int64                `json:"created"`
	Updated        int64                `json:"updated"`
	RunState       string               `json:"run_state"`
	Remembered     string               `json:"remembered_run_state"`
	StopReason     string               `json:"stop_reason"`
	Effort         *ProjectActiveEffort `json:"effort"`
	Progress       map[string]int       `json:"progress"`
	Current        []WorkItem           `json:"current"`
}

// ProjectActiveEffort includes the current release receipt on the overview.
type ProjectActiveEffort struct {
	model.Effort
	Release *engine.ReleaseView `json:"release,omitempty"`
	// NeedsAttention is true while something about the effort needs the owner; Attention says what.
	NeedsAttention bool                   `json:"needs_attention"`
	Attention      []engine.AttentionItem `json:"attention,omitempty"`
}

// projectView assembles the overview of one project.
func (a *API) projectView(ctx context.Context, p store.Project, attention []engine.AttentionItem) (ProjectView, error) {
	v := ProjectView{
		Slug: p.Slug, RepoPath: p.RepoPath, ModelScope: p.ModelScope, FeedbackCmds: p.FeedbackCmds, DefinitionOfDone: p.DefinitionOfDone, Limits: p.Limits, Cleanup: p.CleanupEnabled,
		Toolchains: p.Toolchains, FeedbackEnv: p.FeedbackEnv, RequiredFeedbackEnv: p.RequiredFeedbackEnv, WorkerEnv: p.WorkerEnv, VerifyInCopy: p.VerifyInCopy,
		Sandbox: p.Sandbox, DockerImage: p.DockerImage, DockerNetwork: p.DockerNetwork, DockerMounts: p.DockerMounts, DockerSELinux: p.DockerSELinux,
		BaseBranch: p.BaseBranch, ReleaseBranch: p.ReleaseBranch, PublishRemote: p.PublishRemote, KeepMergedBranches: p.KeepMergedBranches, Unsandboxed: p.Unsandboxed, AllowSameFamilyReview: p.AllowSameFamilyReview, MaxRunningEfforts: p.MaxRunningEfforts,
		Research: p.Research, LocalFiles: p.LocalFiles,
		Created: p.Created.UnixMilli(), Updated: p.Updated.UnixMilli(),
		RunState: a.deps.Engine.Runs().State(p.Slug), Remembered: model.RunStopped,
		StopReason: a.deps.Engine.Runs().StopReason(p.Slug),
		Progress:   map[string]int{}, Current: []WorkItem{},
	}
	if v.FeedbackCmds == nil {
		v.FeedbackCmds = []string{}
	}
	if v.LocalFiles == nil {
		v.LocalFiles = []string{}
	}
	if v.Limits == nil {
		v.Limits = map[string]string{}
	}
	if v.Toolchains == nil {
		v.Toolchains = []string{}
	}
	if v.FeedbackEnv == nil {
		v.FeedbackEnv = map[string]string{}
	}
	if v.WorkerEnv == nil {
		v.WorkerEnv = map[string]string{}
	}
	if v.Sandbox == "" {
		v.Sandbox = "host"
	}
	if v.DockerMounts == nil {
		v.DockerMounts = []string{}
	}
	if v.DockerNetwork == "" {
		v.DockerNetwork = "none"
	}
	if v.MaxRunningEfforts < 1 {
		v.MaxRunningEfforts = 1
	}
	v.Plugins = []PluginView{}
	for _, pl := range p.Plugins {
		v.Plugins = append(v.Plugins, PluginView{Name: pl.Name, Version: pl.Version})
	}
	ef, err := a.deps.Store.ActiveEffort(ctx, p.Slug)
	if errors.Is(err, store.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	release, err := a.deps.Engine.ReleaseStatus(ctx, ef.ID)
	if err != nil {
		return v, err
	}
	v.Effort, v.Remembered = &ProjectActiveEffort{Effort: ef, Release: release}, ef.RunState
	v.Effort.Attention = engine.EffortAttention(attention, ef.ID)
	v.Effort.NeedsAttention = len(v.Effort.Attention) > 0
	v.ReviewDrySpell = ef.ReviewDrySpell
	statuses, err := a.deps.Engine.TaskStatuses(ctx, p.Slug, ef.ID)
	if errors.Is(err, store.ErrNotFound) {
		return v, nil // no queue yet
	}
	if err != nil {
		return v, err
	}
	for _, s := range statuses {
		v.Progress["total"]++
		v.Progress[string(s)]++
	}
	v.Current, err = a.currentWork(ctx, ef.ID, statuses)
	return v, err
}

// currentWork lists the open stage of every running task.
func (a *API) currentWork(ctx context.Context, effort int64, statuses map[string]model.Status) ([]WorkItem, error) {
	out := []WorkItem{}
	tasks, err := a.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return nil, err
	}
	// Resolve a stage's backend to the seat callsign that owns its terminal tab,
	// so a running stage worked by a seat can link to that seat's terminal.
	seatsByBackend := map[string]string{}
	if a.deps.Store != nil {
		if seats, err := a.deps.Store.ListSeats(ctx); err == nil {
			for _, s := range seats {
				if _, ok := seatsByBackend[s.Backend]; !ok {
					seatsByBackend[s.Backend] = s.Callsign
				}
			}
		}
	}
	// The latest progress note per task, so a running stage's status line can
	// show what its worker last reported.
	progressByTask := map[string]string{}
	if a.deps.Store != nil {
		if notes, err := a.deps.Store.RecentProgressByTask(ctx, effort, 1); err == nil {
			for key, entries := range notes {
				if len(entries) > 0 {
					progressByTask[key] = entries[0]
				}
			}
		}
	}
	for _, t := range tasks {
		if statuses[t.Key] != model.StatusRunning {
			continue
		}
		atts, err := a.deps.Store.ListAttempts(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		for _, at := range atts {
			if at.Outcome != "" {
				continue
			}
			stages, err := a.deps.Store.ListAttemptStages(ctx, at.ID)
			if err != nil {
				return nil, err
			}
			for _, st := range stages {
				if st.State != model.StageDone {
					seat := seatsByBackend[st.Backend]
					if seat == "" && a.deps.Store != nil {
						if b, err := a.deps.Store.GetBackend(ctx, st.Backend); err == nil {
							switch b.APIType {
							case "freebuff_seat":
								seat = st.Backend
							}
						}
					}
					out = append(out, WorkItem{Task: t.Key, Attempt: at.N, Stage: st.ID, Role: st.Role, Backend: st.Backend, Seat: seat, Model: st.Model, State: st.State, Started: st.Started, ProgressNote: progressByTask[t.Key]})
				}
			}
		}
	}
	return out, nil
}

// attentionNow is what needs attention anywhere. A page that shows every project reads it once, because even
// finding out that nothing has changed takes a while. A project is shown without it when it cannot be read.
func (a *API) attentionNow(ctx context.Context) []engine.AttentionItem {
	items, err := a.deps.Engine.Attention(ctx)
	if err != nil {
		log.Printf("agentflow: read what needs attention: %v", err)
	}
	return items
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := a.deps.Store.ListProjects(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	attention := a.attentionNow(r.Context())
	out := make([]ProjectView, 0, len(ps))
	for _, p := range ps {
		v, err := a.projectView(r.Context(), p, attention)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request) {
	a.respondProject(w, r, r.PathValue("slug"), http.StatusOK)
}

func (a *API) respondProject(w http.ResponseWriter, r *http.Request, slug string, code int) {
	p, err := a.deps.Store.GetProject(r.Context(), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.projectView(r.Context(), p, a.attentionNow(r.Context()))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, code, v)
}

// projectBody is the writable part of a project. Absent fields keep their
// value on PATCH and take the default on POST.
type projectBody struct {
	Slug                  *string              `json:"slug"`
	RepoPath              *string              `json:"repo_path"`
	ModelScope            *string              `json:"model_scope"`
	FeedbackCmds          *[]string            `json:"feedback_cmds"`
	Limits                *map[string]string   `json:"limits"`
	Cleanup               *bool                `json:"cleanup_enabled"`
	Plugins               *[]PluginView        `json:"plugins"`
	Toolchains            *[]string            `json:"toolchains"`
	FeedbackEnv           *map[string]string   `json:"feedback_env"`
	WorkerEnv             *map[string]string   `json:"worker_env"`
	VerifyInCopy          *bool                `json:"verify_in_copy"`
	Sandbox               *string              `json:"sandbox"`
	DockerImage           *string              `json:"docker_image"`
	DockerNet             *string              `json:"docker_network"`
	DockerMounts          *[]string            `json:"docker_mounts"`
	DockerSELinux         *bool                `json:"docker_selinux"`
	BaseBranch            *string              `json:"base_branch"`
	ReleaseBranch         *string              `json:"release_branch"`
	PublishRemote         *string              `json:"publish_remote"`
	KeepMergedBranches    *bool                `json:"keep_merged_branches"`
	Unsandboxed           *bool                `json:"unsandboxed"`
	AllowSameFamilyReview *bool                `json:"allow_same_family_review"`
	MaxRunning            *int                 `json:"max_running_efforts"`
	Research              *model.ResearchSetup `json:"research"`
	LocalFiles            *[]string            `json:"local_files"`
	// DefinitionOfDone is a list, or null to go back to the derived one.
	DefinitionOfDone json.RawMessage `json:"definition_of_done"`
	// RequiredFeedbackEnv lists feedback variables that must point to readable paths.
	RequiredFeedbackEnv *[]string `json:"required_feedback_env"`
	// SetUp, on POST, has AF choose and make the branch for finished work (setUpBranch).
	SetUp bool `json:"set_up"`
}

func (b projectBody) apply(p *store.Project) error {
	if b.Slug != nil {
		p.Slug = *b.Slug
	}
	if b.RepoPath != nil {
		p.RepoPath = *b.RepoPath
	}
	if b.ModelScope != nil {
		p.ModelScope = *b.ModelScope
	}
	if b.FeedbackCmds != nil {
		p.FeedbackCmds = *b.FeedbackCmds
	}
	if b.Limits != nil {
		p.Limits = *b.Limits
	}
	if b.Cleanup != nil {
		p.CleanupEnabled = *b.Cleanup
	}
	if b.Toolchains != nil {
		p.Toolchains = *b.Toolchains
	}
	if b.FeedbackEnv != nil {
		p.FeedbackEnv = *b.FeedbackEnv
	}
	if b.RequiredFeedbackEnv != nil {
		p.RequiredFeedbackEnv = *b.RequiredFeedbackEnv
	}
	if b.WorkerEnv != nil {
		p.WorkerEnv = *b.WorkerEnv
	}
	if b.VerifyInCopy != nil {
		p.VerifyInCopy = *b.VerifyInCopy
	}
	if b.Sandbox != nil {
		p.Sandbox = *b.Sandbox
	}
	if b.DockerImage != nil {
		p.DockerImage = *b.DockerImage
	}
	if b.DockerNet != nil {
		p.DockerNetwork = *b.DockerNet
	}
	if b.DockerMounts != nil {
		p.DockerMounts = *b.DockerMounts
	}
	if b.DockerSELinux != nil {
		p.DockerSELinux = *b.DockerSELinux
	}
	if b.BaseBranch != nil {
		p.BaseBranch = strings.TrimSpace(*b.BaseBranch)
	}
	if b.ReleaseBranch != nil {
		p.ReleaseBranch = *b.ReleaseBranch
	}
	if b.PublishRemote != nil {
		p.PublishRemote = strings.TrimSpace(*b.PublishRemote)
	}
	if b.KeepMergedBranches != nil {
		p.KeepMergedBranches = *b.KeepMergedBranches
	}
	if b.Unsandboxed != nil {
		p.Unsandboxed = *b.Unsandboxed
	}
	if b.AllowSameFamilyReview != nil {
		p.AllowSameFamilyReview = *b.AllowSameFamilyReview
	}
	if b.LocalFiles != nil {
		p.LocalFiles = *b.LocalFiles
	}
	if b.Research != nil {
		p.Research = *b.Research
	}
	if b.MaxRunning != nil {
		p.MaxRunningEfforts = *b.MaxRunning
	}
	if b.Plugins != nil {
		p.Plugins = make([]runner.Plugin, 0, len(*b.Plugins))
		for _, pl := range *b.Plugins {
			p.Plugins = append(p.Plugins, runner.Plugin{Name: pl.Name, Version: pl.Version})
		}
	}
	if len(b.DefinitionOfDone) > 0 {
		var items []string
		if err := json.Unmarshal(b.DefinitionOfDone, &items); err != nil {
			return store.Invalid("definition_of_done", "must be a list of strings, or null")
		}
		p.DefinitionOfDone = items
	}
	return nil
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	var body projectBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	p := store.Project{ModelScope: "local"} // local models only until the owner opts in (PP1)
	if err := body.apply(&p); err != nil {
		writeErr(w, err)
		return
	}
	if body.SetUp {
		if err := a.setUpBranch(r.Context(), &p); err != nil {
			writeErr(w, err)
			return
		}
	}
	if err := a.deps.Store.CreateProject(r.Context(), actorOf(r), p); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("project.update", map[string]any{"project": p.Slug})
	a.respondProject(w, r, p.Slug, http.StatusCreated)
}

func (a *API) patchProject(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var body projectBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.Slug != nil && *body.Slug != slug {
		badRequest(w, "slug", "a project's slug cannot be changed")
		return
	}
	p, err := a.deps.Store.GetProject(r.Context(), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := body.apply(&p); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.deps.Store.UpdateProject(r.Context(), actorOf(r), p); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("project.update", map[string]any{"project": slug})
	a.respondProject(w, r, slug, http.StatusOK)
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	left, err := a.deps.Engine.UnregisterProject(r.Context(), actorOf(r), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.emit("project.delete", map[string]any{"project": slug})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": slug, "branches": left.Branches, "commands": left.Commands})
}

// dropAllProjects removes every project and effort after explicit confirmation
// (the UI's "Drop all projects"). A slug cannot start with an underscore, so
// _all_ never names a project.
func (a *API) dropAllProjects(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if !body.Confirm {
		badRequest(w, "confirm", "dropping every project needs explicit confirmation")
		return
	}
	d, err := a.deps.Engine.DropAllProjects(r.Context(), actorOf(r))
	for _, slug := range d.Projects {
		a.emit("project.delete", map[string]any{"project": slug})
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dropped": d.Projects, "archive": d.Archive, "branches": d.Branches, "commands": d.Commands})
}

// gitInit runs git init on a directory that is not a repository yet, after
// explicit confirmation (PJ1). It is not slug-scoped: the directory has to be
// a repository before a project can be registered on it. The same protected
// directories as for registration are refused (WC2).
func (a *API) gitInit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RepoPath string `json:"repo_path"`
		Confirm  bool   `json:"confirm"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if !body.Confirm {
		badRequest(w, "confirm", "git init needs explicit confirmation")
		return
	}
	if a.deps.Git == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "git service unavailable"})
		return
	}
	dir, err := a.deps.Store.ValidateRepoDir(strings.TrimSpace(body.RepoPath))
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.deps.Git.IsRepo(r.Context(), dir) {
		writeErr(w, fmt.Errorf("%s is already a git repository: %w", dir, store.ErrConflict))
		return
	}
	if err := a.deps.Git.Init(r.Context(), dir); err != nil {
		writeErr(w, err)
		return
	}
	err = a.deps.Store.WithTx(r.Context(), func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, actorOf(r), "project.git_init", "project", dir, nil)
		return err
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"repo_path": dir})
}

// LimitsView is a project's limit overrides next to the settings they
// override (CF2): a missing key inherits.
type LimitsView struct {
	Limits    map[string]string `json:"limits"`
	Effective map[string]string `json:"effective"`
}

func (a *API) limitsView(ctx context.Context, slug string) (LimitsView, error) {
	p, err := a.deps.Store.GetProject(ctx, slug)
	if err != nil {
		return LimitsView{}, err
	}
	eff, err := a.deps.Store.EffectiveSettings(ctx, slug)
	if err != nil {
		return LimitsView{}, err
	}
	v := LimitsView{Limits: map[string]string{}, Effective: limitMap(eff)}
	for k, val := range p.Limits {
		v.Limits[k] = val
	}
	return v, nil
}

func (a *API) getLimits(w http.ResponseWriter, r *http.Request) {
	v, err := a.limitsView(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// putLimits replaces the project's overrides; a blank value means inherit.
func (a *API) putLimits(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var body struct {
		Limits map[string]json.RawMessage `json:"limits"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	p, err := a.deps.Store.GetProject(r.Context(), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	limits, ok := flexStrings(w, body.Limits, "limits.")
	if !ok {
		return
	}
	p.Limits = limits
	if err := a.deps.Store.UpdateProject(r.Context(), actorOf(r), p); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("project.update", map[string]any{"project": slug})
	v, err := a.limitsView(r.Context(), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// rulingBody is POST /api/projects/{slug}/rulings. The fields are the ones
// Engine.AddRuling already takes; this handler does not add checks of its own.
type rulingBody struct {
	Effort       int64  `json:"effort"`
	Task         int64  `json:"task"`
	RulingID     string `json:"ruling_id"`
	ProposedText string `json:"proposed_text"`
}

// addRuling records a pending decision-inbox entry. It calls Engine.AddRuling
// and does not write the rulings file. The slug is the project AddRuling uses
// for the BotChat notice.
func (a *API) addRuling(w http.ResponseWriter, r *http.Request) {
	var body rulingBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Engine.AddRuling(r.Context(), actorOf(r), r.PathValue("slug"), body.Effort, body.Task, body.RulingID, body.ProposedText); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "pending"})
}

// getDefinitionOfDone shows the standard every task of the project is held to:
// the project's override, else what the repository's toolchain implies.
func (a *API) getDefinitionOfDone(w http.ResponseWriter, r *http.Request) {
	d, err := a.deps.Engine.DefinitionOfDone(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
