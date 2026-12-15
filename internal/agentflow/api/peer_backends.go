package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerPeerBackends(mux muxer) {
	mux.HandleFunc("POST /api/peer/backends/sync", a.peerBackendsSync)
}

// peerBackendSyncItem is one backend in a peer sync request: the full
// BackendView plus a write-only API key.
type peerBackendSyncItem struct {
	BackendView
	APIKey string `json:"api_key"`
}

// peerBackendSyncRequest is the body of POST /api/peer/backends/sync.
type peerBackendSyncRequest struct {
	Backends []peerBackendSyncItem `json:"backends"`
	Families []string              `json:"families"`
	DryRun   bool                  `json:"dry_run"`
}

// peerBackendSyncUpdate is one entry in the plan's update list.
type peerBackendSyncUpdate struct {
	Name          string   `json:"name"`
	FieldsChanged []string `json:"fields_changed"`
}

// peerBackendSyncSkipped is one entry in the plan's skipped list.
type peerBackendSyncSkipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// peerBackendSyncPlan is the response of POST /api/peer/backends/sync.
type peerBackendSyncPlan struct {
	Create  []string                 `json:"create"`
	Update  []peerBackendSyncUpdate  `json:"update"`
	Same    []string                 `json:"same"`
	Skipped []peerBackendSyncSkipped `json:"skipped"`
}

type peerBackendSyncEntry struct {
	item        peerBackendSyncItem
	backend     store.Backend
	existing    store.Backend
	hasExisting bool
	fields      []string
}

func (a *API) peerBackendsSync(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatAuth(w, r)
	if !ok {
		return
	}
	if a.deps.Store != nil {
		if p, err := a.deps.Store.GetPeer(r.Context(), peer); err == nil && !p.Enabled {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "peer is disabled"})
			return
		}
	}
	var req peerBackendSyncRequest
	if !decodeBody(w, r, &req, false) {
		return
	}
	ctx := r.Context()
	actor := actorOf(r)

	valid, skipped := a.classifyBackends(ctx, req)

	if req.DryRun {
		writeJSON(w, http.StatusOK, a.planFromClassification(valid, skipped))
		return
	}

	a.addFamilies(ctx, actor, req.Families, req.Backends, &skipped)
	writeJSON(w, http.StatusOK, a.applyBackends(ctx, actor, valid, skipped))
}

func (a *API) classifyBackends(ctx context.Context, req peerBackendSyncRequest) (valid []peerBackendSyncEntry, skipped []peerBackendSyncSkipped) {
	for _, item := range req.Backends {
		b := a.peerBackendFromItem(item)
		existing, err := a.deps.Store.GetBackend(ctx, item.Name)
		hasExisting := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			skipped = append(skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}
		if err := needModels(b); err != nil {
			skipped = append(skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}
		prev := []store.BackendModel(nil)
		if hasExisting {
			prev = append([]store.BackendModel(nil), existing.Models...)
		}
		if err := a.checkTools(ctx, &b, prev); err != nil {
			skipped = append(skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}
		entry := peerBackendSyncEntry{item: item, backend: b, existing: existing, hasExisting: hasExisting}
		if hasExisting {
			entry.fields = a.peerBackendFieldsChanged(item, existing)
		}
		valid = append(valid, entry)
	}
	return
}

func (a *API) planFromClassification(valid []peerBackendSyncEntry, skipped []peerBackendSyncSkipped) peerBackendSyncPlan {
	p := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: skipped,
	}
	for _, e := range valid {
		if !e.hasExisting {
			p.Create = append(p.Create, e.item.Name)
		} else if len(e.fields) == 0 {
			p.Same = append(p.Same, e.item.Name)
		} else {
			p.Update = append(p.Update, peerBackendSyncUpdate{Name: e.item.Name, FieldsChanged: e.fields})
		}
	}
	return p
}

type applyResultKind int

const (
	applyResultCreate applyResultKind = iota
	applyResultUpdate
	applyResultSame
	applyResultSkipped
)

type applyResult struct {
	kind    applyResultKind
	name    string
	update  peerBackendSyncUpdate
	skipped peerBackendSyncSkipped
}

func (a *API) applyBackends(ctx context.Context, actor string, valid []peerBackendSyncEntry, skipped []peerBackendSyncSkipped) peerBackendSyncPlan {
	p := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: append([]peerBackendSyncSkipped(nil), skipped...),
	}
	for _, e := range valid {
		r := a.applyOneBackend(ctx, actor, e)
		switch r.kind {
		case applyResultCreate:
			p.Create = append(p.Create, r.name)
		case applyResultUpdate:
			p.Update = append(p.Update, r.update)
		case applyResultSame:
			p.Same = append(p.Same, r.name)
		case applyResultSkipped:
			p.Skipped = append(p.Skipped, r.skipped)
		}
	}
	return p
}

func (a *API) applyOneBackend(ctx context.Context, actor string, e peerBackendSyncEntry) applyResult {
	b := e.backend
	if e.hasExisting {
		a.peerBackendPreserve(&b, e.existing)
	}
	if e.hasExisting && len(e.fields) == 0 {
		if e.item.APIKey != "" {
			if err := a.deps.Store.SetBackendKey(ctx, actor, e.item.Name, e.item.APIKey); err != nil {
				return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{Name: e.item.Name, Reason: err.Error()}}
			}
		}
		return applyResult{kind: applyResultSame, name: e.item.Name}
	}
	var applyErr error
	if !e.hasExisting {
		applyErr = a.deps.Engine.AddBackend(ctx, actor, b)
	} else {
		applyErr = a.deps.Engine.UpdateBackend(ctx, actor, b)
	}
	if applyErr != nil {
		return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{Name: e.item.Name, Reason: applyErr.Error()}}
	}
	if e.item.APIKey != "" {
		if err := a.deps.Store.SetBackendKey(ctx, actor, e.item.Name, e.item.APIKey); err != nil {
			return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{Name: e.item.Name, Reason: err.Error()}}
		}
	}
	a.emit("backend.update", map[string]any{"backend": e.item.Name})
	if !e.hasExisting {
		return applyResult{kind: applyResultCreate, name: e.item.Name}
	}
	return applyResult{kind: applyResultUpdate, update: peerBackendSyncUpdate{Name: e.item.Name, FieldsChanged: e.fields}}
}

func (a *API) addFamilies(ctx context.Context, actor string, families []string, backends []peerBackendSyncItem, skipped *[]peerBackendSyncSkipped) {
	if a.deps.Store == nil {
		return
	}
	seen := map[string]bool{}
	for _, f := range families {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			seen[trimmed] = true
		}
	}
	for _, item := range backends {
		for _, m := range item.Models {
			if trimmed := strings.TrimSpace(m.Family); trimmed != "" {
				seen[trimmed] = true
			}
		}
	}
	for f := range seen {
		if err := a.deps.Store.AddFamily(ctx, actor, f); err != nil && !errors.Is(err, store.ErrConflict) {
			*skipped = append(*skipped, peerBackendSyncSkipped{Name: f, Reason: err.Error()})
		}
	}
}

func (a *API) peerBackendPreserve(b *store.Backend, existing store.Backend) {
	b.Slots = existing.Slots
	b.Retired = existing.Retired
	b.UnconfinedVerification = existing.UnconfinedVerification
	byModel := map[string]store.BackendModel{}
	for _, m := range existing.Models {
		byModel[m.Model] = m
	}
	for i := range b.Models {
		if em, ok := byModel[b.Models[i].Model]; ok {
			b.Models[i].WindowTokens = em.WindowTokens
			b.Models[i].WindowSource = em.WindowSource
			b.Models[i].Tools = em.Tools
			b.Models[i].TooBig = em.TooBig
		}
	}
}

func (a *API) peerBackendFromItem(item peerBackendSyncItem) store.Backend {
	models := make([]store.BackendModel, 0, len(item.Models))
	for _, m := range item.Models {
		models = append(models, store.BackendModel{
			Model:         m.Model,
			Family:        m.Family,
			Paid:          m.Paid,
			MaxConcurrent: m.MaxConcurrent,
			ContextTokens: m.ContextTokens,
			Tier:          m.Tier,
		})
	}
	return store.Backend{
		Name:            item.Name,
		Host:            item.Host,
		APIType:         item.APIType,
		CLIPath:         strings.TrimSpace(item.CLIPath),
		Hosted:          item.Hosted,
		Paid:            item.Paid,
		Metered:         item.Metered,
		DailyTokenCap:   item.DailyTokenCap,
		MonthlyTokenCap: item.MonthlyTokenCap,
		Slots:           item.Slots,
		MemoryBudgetMB:  item.MemoryBudgetMB,
		WindowCapTokens: item.WindowCapTokens,
		DutyPercent:     dutyValue(item.DutyPercent),
		Retired:                item.Retired,
		UnconfinedVerification: item.UnconfinedVerification,
		Models:                 models,
	}
}

func dutyValue(d int) int {
	if d == 0 {
		d = 100
	}
	if d >= 100 {
		return 0
	}
	return d
}

func (a *API) peerBackendFieldsChanged(item peerBackendSyncItem, existing store.Backend) []string {
	fields := []string{}
	if item.Host != existing.Host {
		fields = append(fields, "host")
	}
	if item.APIType != existing.APIType {
		fields = append(fields, "api_type")
	}
	if strings.TrimSpace(item.CLIPath) != existing.CLIPath {
		fields = append(fields, "cli_path")
	}
	if item.Hosted != existing.Hosted {
		fields = append(fields, "hosted")
	}
	if item.Paid != existing.Paid {
		fields = append(fields, "paid")
	}
	if item.Metered != existing.Metered {
		fields = append(fields, "metered")
	}
	if item.DailyTokenCap != existing.DailyTokenCap {
		fields = append(fields, "daily_token_cap")
	}
	if item.MonthlyTokenCap != existing.MonthlyTokenCap {
		fields = append(fields, "monthly_token_cap")
	}
	if item.MemoryBudgetMB != existing.MemoryBudgetMB {
		fields = append(fields, "memory_budget_mb")
	}
	if item.WindowCapTokens != existing.WindowCapTokens {
		fields = append(fields, "window_cap_tokens")
	}
	inDuty := item.DutyPercent
	if inDuty == 0 {
		inDuty = 100
	}
	if inDuty != dutyShown(existing.DutyPercent) {
		fields = append(fields, "duty_percent")
	}
	if peerModelsChanged(item.Models, existing.Models) {
		fields = append(fields, "models")
	}
	if fields == nil {
		fields = []string{}
	}
	return fields
}

func peerModelsChanged(in []BackendModelView, existing []store.BackendModel) bool {
	if len(in) != len(existing) {
		return true
	}
	byName := map[string]store.BackendModel{}
	for _, m := range existing {
		byName[m.Model] = m
	}
	seen := map[string]bool{}
	for _, m := range in {
		em, ok := byName[m.Model]
		if !ok {
			return true
		}
		if m.Family != em.Family || m.Paid != em.Paid || m.MaxConcurrent != em.MaxConcurrent || m.ContextTokens != em.ContextTokens || m.Tier != em.Tier {
			return true
		}
		seen[m.Model] = true
	}
	for name := range byName {
		if !seen[name] {
			return true
		}
	}
	return false
}
