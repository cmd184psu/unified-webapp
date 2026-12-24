package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ImportReport says what an import did (apply) or would do (dry run).
type ImportReport struct {
	Applied    bool     `json:"applied"`
	Created    []string `json:"created_backends"`
	Updated    []string `json:"updated_backends"`
	Candidates []string `json:"candidate_roles"`
	Settings   []string `json:"settings"`
	Warnings   []string `json:"warnings"`
}

type importBody struct {
	Config ConfigDoc `json:"config"`
	Apply  bool      `json:"apply"`
}

// configImport is one import: what the file says, checked against what is here, and what comes of it.
type configImport struct {
	doc      ConfigDoc
	existing map[string]store.Backend
	// after is the configuration as it will be, to check the jobs against.
	after    store.Snapshot
	backends []store.Backend
	lists    map[string][]store.CandidateRef
	roles    map[string][]string
	settings map[string]string
	report   ImportReport
}

// importConfig answers POST /api/config/import. Without apply it only checks
// the file and reports; with apply it creates or updates the backends (each
// through the same checks as editing one by hand, so a model without tool
// support is refused), gives every job the file has to what the file says, and
// sets the portable settings. Projects are never touched, and a backend's key
// is kept as it is.
func (a *API) importConfig(w http.ResponseWriter, r *http.Request) {
	var body importBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	snap, err := a.deps.Store.Snapshot(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	im := newConfigImport(body, snap)
	if err := im.plan(); err != nil {
		writeErr(w, err)
		return
	}
	if body.Apply {
		if err := a.applyImport(r.Context(), actorOf(r), im); err != nil {
			writeErr(w, err)
			return
		}
		a.emit("backend.update", map[string]any{"backend": ""})
		a.emit("candidates.update", map[string]any{"role": ""})
		a.emit("settings.update", map[string]any{})
	}
	writeJSON(w, http.StatusOK, im.report)
}

func newConfigImport(body importBody, snap store.Snapshot) *configImport {
	im := &configImport{doc: body.Config, after: snap, existing: map[string]store.Backend{},
		lists: map[string][]store.CandidateRef{}, roles: map[string][]string{}, settings: map[string]string{},
		report: ImportReport{Applied: body.Apply, Created: []string{}, Updated: []string{}, Candidates: []string{}, Settings: []string{}, Warnings: []string{}}}
	for _, b := range snap.Backends {
		im.existing[b.Name] = b
	}
	return im
}

func refuseConfig(format string, args ...any) error {
	return store.Invalid("config", fmt.Sprintf(format, args...))
}

func (im *configImport) warn(format string, args ...any) {
	im.report.Warnings = append(im.report.Warnings, fmt.Sprintf(format, args...))
}

// plan checks the whole file before anything is changed.
func (im *configImport) plan() error {
	if im.doc.Format != configFormat || im.doc.Version != configVersion {
		return refuseConfig("not an agentflow configuration file (format %q, version %d)", im.doc.Format, im.doc.Version)
	}
	for _, cb := range im.doc.Backends {
		if err := im.planBackend(cb); err != nil {
			return err
		}
	}
	im.after.Backends = im.backendsAfter()
	for role, refs := range im.doc.Candidates {
		if err := im.planList(role, refs); err != nil {
			return err
		}
	}
	for role, sources := range im.doc.Roles {
		if err := im.planRole(role, sources); err != nil {
			return err
		}
	}
	sort.Strings(im.report.Candidates)
	im.planSettings()
	return nil
}

func (im *configImport) planBackend(cb configBackend) error {
	if cb.Retired {
		im.warn("skipped retired backend %s", cb.Name)
		return nil
	}
	b := cb.backend()
	if err := needModels(b); err != nil {
		return refuseConfig("backend %s: %v", cb.Name, err)
	}
	prev, isOld := im.existing[b.Name]
	if isOld {
		im.report.Updated = append(im.report.Updated, b.Name)
	} else {
		im.report.Created = append(im.report.Created, b.Name)
	}
	if cb.HasKey && !prev.HasKey {
		im.warn("backend %s had an API key where it was exported; none is imported, enter it on the Backends tab", b.Name)
	}
	im.backends = append(im.backends, b)
	return nil
}

// backend is what the file says about a backend, as the store keeps it.
func (cb configBackend) backend() store.Backend {
	b := store.Backend{Name: cb.Name, Host: cb.Host, APIType: cb.APIType, Account: cb.Account, Hosted: cb.Hosted, Paid: cb.Paid,
		Metered: cb.Metered, DailyTokenCap: cb.DailyTokenCap, MonthlyTokenCap: cb.MonthlyTokenCap, Slots: cb.Slots,
		MemoryBudgetMB: cb.MemoryBudgetMB, WindowCapTokens: cb.WindowCapTokens, DutyPercent: cb.DutyPercent}
	for _, m := range cb.Models {
		bm := store.BackendModel{Model: m.Model, Paid: m.Paid, MaxConcurrent: m.MaxConcurrent, ContextTokens: m.ContextTokens, WindowTokens: m.WindowTokens, Tier: m.Tier}
		if bm.WindowTokens > 0 {
			bm.WindowSource = "set"
		}
		b.Models = append(b.Models, bm)
	}
	return b
}

// backendsAfter are the backends there will be. One that the file has replaces the one here, with its models.
func (im *configImport) backendsAfter() []store.Backend {
	inFile := map[string]bool{}
	for _, b := range im.backends {
		inFile[b.Name] = true
	}
	out := slices.Clone(im.backends)
	for _, b := range im.after.Backends {
		if !inFile[b.Name] {
			out = append(out, b)
		}
	}
	return out
}

func (im *configImport) willHave(ref configRef) bool {
	for _, b := range im.after.Backends {
		if b.Name != ref.Backend {
			continue
		}
		for _, m := range b.Models {
			if m.Model == ref.Model {
				return true
			}
		}
	}
	return false
}

// planList takes over a job's list of single backends.
func (im *configImport) planList(role string, refs []configRef) error {
	if !slices.Contains(configRoles, role) {
		return refuseConfig("unknown role %q in candidates", role)
	}
	if len(refs) == 0 || len(im.doc.Roles[role]) > 0 {
		return nil
	}
	for _, c := range refs {
		if !im.willHave(c) {
			return refuseConfig("candidates for %s name %s/%s, which no backend in the file or here has", role, c.Backend, c.Model)
		}
		im.lists[role] = append(im.lists[role], store.CandidateRef{Backend: c.Backend, Model: c.Model})
	}
	im.report.Candidates = append(im.report.Candidates, role)
	return nil
}

// planRole gives a job to the models the file names. One that nothing here serves is left out with a note.
func (im *configImport) planRole(role string, sources []string) error {
	if !slices.Contains(configRoles, role) {
		return refuseConfig("unknown role %q in roles", role)
	}
	for _, source := range sources {
		if len(im.after.Serving(source)) == 0 {
			im.warn("%s: nothing here can do the work of %s, so it is left out", role, source)
			continue
		}
		im.roles[role] = append(im.roles[role], source)
	}
	if len(im.roles[role]) > 0 {
		im.report.Candidates = append(im.report.Candidates, role)
	}
	return nil
}

func (im *configImport) planSettings() {
	for _, k := range portableSettings {
		switch v := im.doc.Settings[k].(type) {
		case string:
			im.settings[k] = v
		case float64:
			im.settings[k] = strconv.Itoa(int(v))
		default:
			continue
		}
		im.report.Settings = append(im.report.Settings, k)
	}
	sort.Strings(im.report.Settings)
}

func (a *API) applyImport(ctx context.Context, actor string, im *configImport) error {
	for _, b := range im.backends {
		if err := a.importBackend(ctx, actor, im, b); err != nil {
			return err
		}
	}
	for role, refs := range im.lists {
		if err := a.deps.Store.SetRoleCandidates(ctx, actor, "global", "", role, refs); err != nil {
			return refuseConfig("candidates for %s: %v", role, err)
		}
	}
	for role, sources := range im.roles {
		if err := a.deps.Store.SetRoleSources(ctx, actor, role, sources); err != nil {
			return refuseConfig("%s: %v", role, err)
		}
	}
	if len(im.settings) == 0 {
		return nil
	}
	return a.deps.Store.UpdateSettings(ctx, actor, im.settings)
}

func (a *API) importBackend(ctx context.Context, actor string, im *configImport, b store.Backend) error {
	prev, isOld := im.existing[b.Name]
	b.Retired = prev.Retired
	if err := a.checkTools(ctx, &b, prev.Models); err != nil {
		return err
	}
	save := a.deps.Engine.AddBackend
	if isOld {
		save = a.deps.Engine.UpdateBackend
	}
	if err := save(ctx, actor, b); err != nil {
		return refuseConfig("backend %s: %v", b.Name, err)
	}
	return nil
}
