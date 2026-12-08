package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerEfforts(mux muxer) {
	mux.HandleFunc("GET /api/projects/{slug}/efforts", a.listEfforts)
	mux.HandleFunc("POST /api/projects/{slug}/efforts", a.createEffort)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}", a.getEffort)
	mux.HandleFunc("PATCH /api/projects/{slug}/efforts/{id}", a.patchEffort)
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/park", a.parkEffort)
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/unpark", a.unparkEffort)
	mux.HandleFunc("GET /api/backlog", a.listBacklog)
}

// DocInfo says which revisions of a document exist: the latest, and the
// approved one (0 for none).
type DocInfo struct {
	Latest   int `json:"latest"`
	Approved int `json:"approved"`
}

// QueueInfo summarises an effort's queue.
type QueueInfo struct {
	Revision int    `json:"revision"`
	Hash     string `json:"hash"`
	Status   string `json:"status"`
}

// BudgetView is an effort's usage against its token and time budgets (AT12).
// State is ok, no_new_tasks (from 90%: in-flight work continues, nothing new
// starts) or exhausted (from 100%: the run is stopped).
type BudgetView struct {
	engine.Budget
	Fraction float64 `json:"fraction"`
	State    string  `json:"state"`
}

// EffortView is an effort with the state of its documents and queue. Budget
// is set only for an effort that has a budget.
type EffortView struct {
	model.Effort
	FRD     DocInfo             `json:"frd"`
	Plan    DocInfo             `json:"plan"`
	Queue   *QueueInfo          `json:"queue"`
	Budget  *BudgetView         `json:"budget"`
	Release *engine.ReleaseView `json:"release,omitempty"`
	// Cleanup summary (bytes freed, leftovers with reasons, removed paths,
	// mode) written by an effort's cleanup pass (FR7/AC7). Nil when the
	// effort has not been cleaned yet.
	CleanSummary   *engine.CleanSummary `json:"clean_summary,omitempty"`
	Cleanup        *engine.CleanSummary `json:"cleanup,omitempty"`
	Clean          *engine.CleanSummary `json:"clean,omitempty"`
	CleanupSummary *engine.CleanSummary `json:"cleanup_summary,omitempty"`
	Summary        *engine.CleanSummary `json:"summary,omitempty"`
	Cleaned        *engine.CleanSummary `json:"cleaned,omitempty"`
	CleanedSummary *engine.CleanSummary `json:"cleaned_summary,omitempty"`
	// Flattened cleanup figures (FR7).
	BytesFreed      int64                      `json:"bytes_freed"`
	Leftovers       []engine.CleanPlanLeftover `json:"leftovers"`
	CleanBytesFreed int64                      `json:"clean_bytes_freed"`
	CleanLeftovers  []engine.CleanPlanLeftover `json:"clean_leftovers"`
	// Disk use of this effort's artifacts on disk, in bytes (FR7).
	DiskUse      int64 `json:"disk_use"`
	DiskUsage    int64 `json:"disk_usage"`
	DiskUseBytes int64 `json:"disk_use_bytes"`
	// Total disk use across all efforts, in bytes (FR7).
	TotalDiskUse   int64 `json:"total_disk_use"`
	TotalDiskUsage int64 `json:"total_disk_usage"`
	TotalDiskBytes int64 `json:"total_disk_bytes"`
}

func (a *API) docInfo(ctx context.Context, effort int64, kind string) (DocInfo, error) {
	var info DocInfo
	d, err := a.deps.Store.GetDoc(ctx, effort, kind, 0)
	switch {
	case err == nil:
		info.Latest = d.Revision
	case !errors.Is(err, store.ErrNotFound):
		return info, err
	}
	ap, err := a.deps.Store.ApprovedRevision(ctx, effort, kind)
	switch {
	case err == nil:
		info.Approved = ap.Revision
	case !errors.Is(err, store.ErrNotFound):
		return info, err
	}
	return info, nil
}

func (a *API) effortView(ctx context.Context, ef model.Effort) (EffortView, error) {
	v := EffortView{Effort: ef}
	var err error
	if v.Release, err = a.deps.Engine.ReleaseStatus(ctx, ef.ID); err != nil {
		return v, err
	}
	if v.FRD, err = a.docInfo(ctx, ef.ID, model.DocFRD); err != nil {
		return v, err
	}
	if v.Plan, err = a.docInfo(ctx, ef.ID, model.DocPlan); err != nil {
		return v, err
	}
	if ef.BudgetTokens > 0 || ef.BudgetSeconds > 0 {
		b, err := a.deps.Engine.EffortBudget(ctx, ef)
		if err != nil {
			return v, err
		}
		bv := BudgetView{Budget: b, Fraction: b.Fraction(), State: "ok"}
		switch {
		case b.Exhausted():
			bv.State = "exhausted"
		case b.NoNewTasks():
			bv.State = "no_new_tasks"
		}
		v.Budget = &bv
	}
	switch q, err := a.deps.Store.GetQueue(ctx, ef.ID); {
	case err == nil:
		v.Queue = &QueueInfo{Revision: q.Revision, Hash: q.Hash, Status: q.Status}
	case !errors.Is(err, store.ErrNotFound):
		return v, err
	}
	// Disk use of this effort's artifacts is always shown (FR7).
	du := a.effortDiskUse(ctx, ef)
	v.DiskUse = du
	v.DiskUsage = du
	v.DiskUseBytes = du
	// Total disk use across all efforts is always shown (FR7).
	td := a.totalDiskUse(ctx)
	v.TotalDiskUse = td
	v.TotalDiskUsage = td
	v.TotalDiskBytes = td
	// Cleanup summary persisted by cleanEffort (FR7/AC7). Nil when the effort
	// has not been cleaned yet, so the page shows an empty summary for it.
	if cs, err := a.deps.Engine.CleanSummary(ctx, ef.ID); err == nil {
		cpy := cs
		v.CleanSummary = &cpy
		v.Cleanup = &cpy
		v.Clean = &cpy
		v.CleanupSummary = &cpy
		v.Summary = &cpy
		v.Cleaned = &cpy
		v.CleanedSummary = &cpy
		v.BytesFreed = cs.BytesFreed
		v.Leftovers = cs.Leftovers
		v.CleanBytesFreed = cs.BytesFreed
		v.CleanLeftovers = cs.Leftovers
	}
	return v, nil
}

// loadEffort resolves {slug} and {id} to an effort of that project, writing
// the 400 or 404 itself when it cannot.
func (a *API) loadEffort(w http.ResponseWriter, r *http.Request) (model.Effort, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return model.Effort{}, false
	}
	ef, err := a.deps.Store.GetEffort(r.Context(), id)
	if err == nil && ef.Project != r.PathValue("slug") {
		err = store.ErrNotFound
	}
	if err != nil {
		writeErr(w, err)
		return model.Effort{}, false
	}
	return ef, true
}

// respondEffort writes the effort's current view.
func (a *API) respondEffort(w http.ResponseWriter, r *http.Request, id int64, code int) {
	ef, err := a.deps.Store.GetEffort(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.effortView(r.Context(), ef)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, code, v)
}

func (a *API) listEfforts(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if _, err := a.deps.Store.GetProject(r.Context(), slug); err != nil {
		writeErr(w, err)
		return
	}
	efs, err := a.deps.Store.ListEfforts(r.Context(), slug)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]EffortView, 0, len(efs))
	for _, ef := range efs {
		v, err := a.effortView(r.Context(), ef)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createEffort(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var body struct {
		Title         string `json:"title"`
		Deliberate    bool   `json:"deliberate"`
		BudgetTokens  *int64 `json:"budget_tokens"`
		BudgetSeconds *int64 `json:"budget_seconds"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	ef, err := a.deps.Store.CreateEffort(r.Context(), actorOf(r), slug, body.Title, body.Deliberate)
	if err != nil {
		writeErr(w, err)
		return
	}
	if body.BudgetTokens != nil || body.BudgetSeconds != nil {
		if _, err := a.deps.Store.UpdateEffort(r.Context(), actorOf(r), ef.ID,
			store.EffortPatch{BudgetTokens: body.BudgetTokens, BudgetSeconds: body.BudgetSeconds}); err != nil {
			writeErr(w, err)
			return
		}
	}
	// AF-15: start from the configured base branch's fetched tip, not from a
	// clone HEAD that may be months behind.
	_, _ = a.deps.Engine.SetFreshBase(r.Context(), ef.ID)
	a.emit("effort.update", map[string]any{"project": slug, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusCreated)
}

func (a *API) getEffort(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// patchEffort changes the settings of an active effort: the deliberate planning
// mode (RP5) and the token and time budgets (AT12). Absent fields stay as they
// are; a budget of 0 removes the limit.
func (a *API) patchEffort(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Deliberate     *bool   `json:"deliberate"`
		BudgetTokens   *int64  `json:"budget_tokens"`
		BudgetSeconds  *int64  `json:"budget_seconds"`
		Priority       *int64  `json:"priority"`
		StartCondition *string `json:"start_condition"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.StartCondition != nil {
		if _, err := engine.ParseStartCondition(*body.StartCondition); err != nil {
			badRequest(w, "start_condition", err.Error())
			return
		}
	}
	if _, err := a.deps.Store.UpdateEffort(r.Context(), actorOf(r), ef.ID,
		store.EffortPatch{Deliberate: body.Deliberate, BudgetTokens: body.BudgetTokens, BudgetSeconds: body.BudgetSeconds,
			Priority: body.Priority, StartCondition: body.StartCondition}); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// parkEffort puts a prepared effort in the backlog. The body may carry a
// priority (higher starts first) and a git start condition.
func (a *API) parkEffort(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	var body struct {
		Priority       *int64  `json:"priority"`
		StartCondition *string `json:"start_condition"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if _, err := a.deps.Engine.Park(r.Context(), actorOf(r), ef.ID, body.Priority, body.StartCondition); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// unparkEffort returns a parked effort to queue_approved without starting it.
func (a *API) unparkEffort(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	if _, err := a.deps.Engine.Unpark(r.Context(), actorOf(r), ef.ID); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}

// effortDiskUse sums the on-disk bytes attributable to one effort (FR7).
func (a *API) effortDiskUse(ctx context.Context, ef model.Effort) int64 {
	dataDir := filepath.Dir(filepath.Dir(a.deps.Engine.CleanSummaryPath(1)))
	var total int64
	stages, _ := a.deps.Store.ListEffortStages(ctx, ef.ID)
	for _, st := range stages {
		total += dirSize(a.deps.Engine.StageDir(st.ID))
		total += dirSize(filepath.Join(dataDir, "reviews", strconv.FormatInt(st.ID, 10)))
	}
	proj, _ := a.deps.Store.GetProject(ctx, ef.Project)
	wtRoot := filepath.Join(dataDir, "worktrees")
	if a.deps.Git != nil {
		wtRoot = a.deps.Git.WorktreeRoot()
	}
	total += dirSize(filepath.Join(wtRoot, proj.Slug, "effort-"+strconv.FormatInt(ef.ID, 10)))
	for _, sub := range []string{"queues", "results"} {
		total += pathSize(filepath.Join(dataDir, sub, strconv.FormatInt(ef.ID, 10)))
	}
	for _, name := range []string{"queue-" + strconv.FormatInt(ef.ID, 10), "result-" + strconv.FormatInt(ef.ID, 10)} {
		total += pathSize(filepath.Join(dataDir, name))
	}
	total += dirSize(filepath.Join(dataDir, "baselines", strconv.FormatInt(ef.ID, 10)))
	// Effort-scoped scratch (tests and ad hoc artifacts) lives under stages/<effort>.
	total += dirSize(filepath.Join(dataDir, "stages", strconv.FormatInt(ef.ID, 10)))
	tasks, _ := a.deps.Store.ListTasks(ctx, ef.ID)
	for _, t := range tasks {
		total += dirSize(filepath.Join(dataDir, "tasks", strconv.FormatInt(t.ID, 10)))
	}
	return total
}

// totalDiskUse sums disk use across every effort of every project (FR7).
func (a *API) totalDiskUse(ctx context.Context) int64 {
	var total int64
	projects, _ := a.deps.Store.ListProjects(ctx)
	for _, p := range projects {
		efs, _ := a.deps.Store.ListEfforts(ctx, p.Slug)
		for _, ef := range efs {
			total += a.effortDiskUse(ctx, ef)
		}
	}
	return total
}

// dirSize returns the total size, in bytes, of the regular files beneath p.
func dirSize(p string) int64 {
	info, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(p, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d != nil && !d.IsDir() {
			if fi, ierr := d.Info(); ierr == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// pathSize is an alias for dirSize, for a single file or directory.
func pathSize(p string) int64 { return dirSize(p) }

// BacklogItem is one ready effort in GET /api/backlog (AF-15).
func (a *API) listBacklog(w http.ResponseWriter, r *http.Request) {
	efs, err := a.deps.Store.ListReadyEfforts(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]EffortView, 0, len(efs))
	for _, ef := range efs {
		v, err := a.effortView(r.Context(), ef)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// reviewDrySpellEffort serves POST /api/efforts/{id}/review-dry-spell (FR7).
func (a *API) reviewDrySpellEffort(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	ef, err := a.deps.Store.GetEffort(ctx, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	action := strings.TrimSpace(body.Action)
	switch action {
	case "continue":
		if revs, err := a.deps.Store.ListReviews(ctx, ef.Project); err == nil {
			for _, rev := range revs {
				if rev.Dry.State != "dry" {
					continue
				}
				v := true
				_, _ = a.deps.Store.UpdateReview(ctx, rev.ID, store.ReviewPatch{ContinueReview: &v})
			}
		}
		empty := ""
		_, _ = a.deps.Store.UpdateEffort(ctx, actorOf(r), ef.ID, store.EffortPatch{ReviewDrySpell: &empty})
		if a.deps.Engine != nil {
			_ = a.deps.Engine.Advance(ctx)
		}
	case "hold":
		if revs, err := a.deps.Store.ListReviews(ctx, ef.Project); err == nil {
			for _, rev := range revs {
				if rev.Dry.State != "dry" {
					continue
				}
				v := false
				_, _ = a.deps.Store.UpdateReview(ctx, rev.ID, store.ReviewPatch{ContinueReview: &v})
			}
		}
	default:
		badRequest(w, "action", "must be continue or hold")
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.respondEffort(w, r, ef.ID, http.StatusOK)
}
