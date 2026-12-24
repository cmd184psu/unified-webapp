package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// peerBackendSyncItem is one backend in a peer sync request: the full
// BackendView plus a write-only API key.
type peerBackendSyncItem struct {
	BackendView
	APIKey string `json:"api_key,omitempty"`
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
		writeJSON(w, http.StatusOK, a.planFromEntries(valid, skipped))
		return
	}

	a.ensureFamilies(ctx, actor, req, &skipped)
	writeJSON(w, http.StatusOK, a.applyBackends(ctx, actor, valid, skipped))
}

func (a *API) classifyBackends(ctx context.Context, req peerBackendSyncRequest) ([]peerBackendSyncEntry, []peerBackendSyncSkipped) {
	valid := []peerBackendSyncEntry{}
	skipped := []peerBackendSyncSkipped{}
	for _, item := range req.Backends {
		entry, skip, ok := a.classifyBackend(ctx, item)
		if !ok {
			skipped = append(skipped, skip)
			continue
		}
		valid = append(valid, entry)
	}
	return valid, skipped
}

func (a *API) classifyBackend(ctx context.Context, item peerBackendSyncItem) (peerBackendSyncEntry, peerBackendSyncSkipped, bool) {
	b := a.peerBackendFromItem(item)
	existing, err := a.deps.Store.GetBackend(ctx, item.Name)
	hasExisting := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return peerBackendSyncEntry{}, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()}, false
	}
	if err := needModels(b); err != nil {
		return peerBackendSyncEntry{}, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()}, false
	}
	prev := []store.BackendModel{}
	if hasExisting {
		prev = append(prev, existing.Models...)
	}
	if err := a.checkTools(ctx, &b, prev); err != nil {
		return peerBackendSyncEntry{}, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()}, false
	}
	entry := peerBackendSyncEntry{item: item, backend: b, existing: existing, hasExisting: hasExisting}
	if hasExisting {
		entry.fields = a.peerBackendFieldsChanged(item, existing)
	} else {
		entry.fields = []string{}
	}
	return entry, peerBackendSyncSkipped{}, true
}

func (a *API) planFromEntries(valid []peerBackendSyncEntry, skipped []peerBackendSyncSkipped) peerBackendSyncPlan {
	plan := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: skipped,
	}
	if plan.Skipped == nil {
		plan.Skipped = []peerBackendSyncSkipped{}
	}
	for _, entry := range valid {
		if !entry.hasExisting {
			plan.Create = append(plan.Create, entry.item.Name)
		} else if len(entry.fields) == 0 {
			plan.Same = append(plan.Same, entry.item.Name)
		} else {
			plan.Update = append(plan.Update, peerBackendSyncUpdate{
				Name:          entry.item.Name,
				FieldsChanged: entry.fields,
			})
		}
	}
	return plan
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
	plan := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: append([]peerBackendSyncSkipped{}, skipped...),
	}
	if plan.Skipped == nil {
		plan.Skipped = []peerBackendSyncSkipped{}
	}
	for _, entry := range valid {
		result := a.applyOneBackend(ctx, actor, entry)
		switch result.kind {
		case applyResultCreate:
			plan.Create = append(plan.Create, result.name)
		case applyResultUpdate:
			plan.Update = append(plan.Update, result.update)
		case applyResultSame:
			plan.Same = append(plan.Same, result.name)
		case applyResultSkipped:
			plan.Skipped = append(plan.Skipped, result.skipped)
		}
	}
	return plan
}

func (a *API) applyOneBackend(ctx context.Context, actor string, entry peerBackendSyncEntry) applyResult {
	b := entry.backend
	if entry.hasExisting {
		a.preservePeerBackend(&b, entry.existing)
	}
	if entry.hasExisting && len(entry.fields) == 0 {
		if entry.item.APIKey != "" {
			if err := a.deps.Store.SetBackendKey(ctx, actor, entry.item.Name, entry.item.APIKey); err != nil {
				return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{
					Name: entry.item.Name, Reason: err.Error(),
				}}
			}
		}
		return applyResult{kind: applyResultSame, name: entry.item.Name}
	}

	var applyErr error
	if !entry.hasExisting {
		applyErr = a.deps.Engine.AddBackend(ctx, actor, b)
	} else {
		applyErr = a.deps.Engine.UpdateBackend(ctx, actor, b)
	}
	if applyErr != nil {
		return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{
			Name: entry.item.Name, Reason: applyErr.Error(),
		}}
	}
	if entry.item.APIKey != "" {
		if err := a.deps.Store.SetBackendKey(ctx, actor, entry.item.Name, entry.item.APIKey); err != nil {
			return applyResult{kind: applyResultSkipped, skipped: peerBackendSyncSkipped{
				Name: entry.item.Name, Reason: err.Error(),
			}}
		}
	}
	a.emit("backend.update", map[string]any{"backend": entry.item.Name})
	if !entry.hasExisting {
		return applyResult{kind: applyResultCreate, name: entry.item.Name}
	}
	return applyResult{kind: applyResultUpdate, update: peerBackendSyncUpdate{
		Name: entry.item.Name, FieldsChanged: entry.fields,
	}}
}

func (a *API) ensureFamilies(ctx context.Context, actor string, req peerBackendSyncRequest, skipped *[]peerBackendSyncSkipped) {
	if a.deps.Store == nil {
		return
	}
	seen := map[string]bool{}
	for _, family := range req.Families {
		if trimmed := strings.TrimSpace(family); trimmed != "" {
			seen[trimmed] = true
		}
	}
	for _, item := range req.Backends {
		for _, model := range item.Models {
			if trimmed := strings.TrimSpace(model.Family); trimmed != "" {
				seen[trimmed] = true
			}
		}
	}
	for family := range seen {
		if err := a.deps.Store.AddFamily(ctx, actor, family); err != nil && !errors.Is(err, store.ErrConflict) {
			*skipped = append(*skipped, peerBackendSyncSkipped{Name: family, Reason: err.Error()})
		}
	}
}

func (a *API) preservePeerBackend(b *store.Backend, existing store.Backend) {
	b.Slots = existing.Slots
	b.Retired = existing.Retired
	b.UnconfinedVerification = existing.UnconfinedVerification
	learned := map[string]store.BackendModel{}
	for _, model := range existing.Models {
		learned[model.Model] = model
	}
	for i := range b.Models {
		if model, ok := learned[b.Models[i].Model]; ok {
			b.Models[i].WindowTokens = model.WindowTokens
			b.Models[i].WindowSource = model.WindowSource
			b.Models[i].Tools = model.Tools
			b.Models[i].TooBig = model.TooBig
		}
	}
}

func (a *API) peerBackendFromItem(item peerBackendSyncItem) store.Backend {
	models := make([]store.BackendModel, 0, len(item.Models))
	for _, model := range item.Models {
		models = append(models, store.BackendModel{
			Model:         model.Model,
			Family:        model.Family,
			Paid:          model.Paid,
			MaxConcurrent: model.MaxConcurrent,
			ContextTokens: model.ContextTokens,
			Tier:          model.Tier,
		})
	}
	return store.Backend{
		Name:                   item.Name,
		Host:                   item.Host,
		APIType:                item.APIType,
		CLIPath:                strings.TrimSpace(item.CLIPath),
		Account:                strings.TrimSpace(item.Account),
		Hosted:                 item.Hosted,
		Paid:                   item.Paid,
		Metered:                item.Metered,
		DailyTokenCap:          item.DailyTokenCap,
		MonthlyTokenCap:        item.MonthlyTokenCap,
		Slots:                  item.Slots,
		MemoryBudgetMB:         item.MemoryBudgetMB,
		WindowCapTokens:        item.WindowCapTokens,
		DutyPercent:            dutyValue(item.DutyPercent),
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
	if strings.TrimSpace(item.Account) != existing.Account {
		fields = append(fields, "account")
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
	if dutyValue(item.DutyPercent) != existing.DutyPercent {
		fields = append(fields, "duty_percent")
	}
	if peerModelsChanged(item.Models, existing.Models) {
		fields = append(fields, "models")
	}
	return fields
}

// peerBackendsSyncToPeer is the Mac-side handler for
// POST /api/peers/{name}/backends/sync: it reads this node's backends and
// families, drops the ones that must not be copied, and forwards the rest to
// the peer, returning the peer's plan with the local exclusions merged in.
func (a *API) peerBackendsSyncToPeer(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	var body struct {
		Names       []string `json:"names"`
		IncludeKeys bool     `json:"include_keys"`
		DryRun      bool     `json:"dry_run"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	ctx := r.Context()

	nameSet := map[string]bool{}
	for _, name := range body.Names {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			nameSet[trimmed] = true
		}
	}

	seatCallsigns := map[string]bool{}
	if a.deps.Store != nil {
		seats, err := a.deps.Store.ListSeats(ctx)
		if err != nil {
			writeErr(w, err)
			return
		}
		for _, s := range seats {
			if trimmed := strings.TrimSpace(s.Callsign); trimmed != "" {
				seatCallsigns[trimmed] = true
			}
		}
	}

	backends, err := a.deps.Store.ListBackends(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}

	items := []peerBackendSyncItem{}
	excluded := []peerBackendSyncSkipped{}
	for _, b := range backends {
		if len(nameSet) > 0 && !nameSet[b.Name] {
			continue
		}
		reason := ""
		switch {
		case strings.Contains(strings.ToLower(b.APIType), "seat"):
			reason = "seat backend"
		case seatCallsigns[b.Name]:
			reason = "seat backend"
		case strings.HasPrefix(b.Name, "smoke-"):
			reason = "smoke backend"
		case isLocalHostAddress(b.Host):
			reason = "loopback or local-only host"
		}
		if reason != "" {
			excluded = append(excluded, peerBackendSyncSkipped{Name: b.Name, Reason: reason})
			continue
		}

		item := peerBackendSyncItem{BackendView: a.backendView(b)}
		if body.IncludeKeys {
			key, err := a.deps.Store.BackendKey(ctx, b.Name)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				writeErr(w, err)
				return
			}
			if err == nil && key != "" {
				item.APIKey = key
			}
		}
		items = append(items, item)
	}

	families, err := a.deps.Store.ListFamilies(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	familyNames := []string{}
	for _, f := range families {
		if trimmed := strings.TrimSpace(f.Name); trimmed != "" {
			familyNames = append(familyNames, trimmed)
		}
	}

	var plan peerBackendSyncPlan
	if err := client.Do(ctx, http.MethodPost, peerURL(p, "/api/peer/backends/sync"), key, p.HostHeader, map[string]any{
		"backends": items,
		"families": familyNames,
		"dry_run":  body.DryRun,
	}, &plan); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	if plan.Skipped == nil {
		plan.Skipped = []peerBackendSyncSkipped{}
	}
	plan.Skipped = append(plan.Skipped, excluded...)
	writeJSON(w, http.StatusOK, plan)
}

// isLocalHostAddress reports whether host (a URL or bare host:port as stored on
// a backend) is a loopback or otherwise local-only address.
func isLocalHostAddress(raw string) bool {
	host := hostPart(raw)
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

// loopbackHost reports whether an address means the computer it is used on.
func loopbackHost(raw string) bool {
	host := hostPart(raw)
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// hostPart is the host in a URL or a bare host:port, without brackets.
func hostPart(raw string) string {
	host := strings.TrimSpace(raw)
	if strings.Contains(host, "://") {
		if u, err := url.Parse(host); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
	} else {
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		if i := strings.LastIndex(host, "@"); i >= 0 {
			host = host[i+1:]
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	return strings.Trim(host, "[]")
}

func peerModelsChanged(in []BackendModelView, existing []store.BackendModel) bool {
	if len(in) != len(existing) {
		return true
	}
	byName := map[string]store.BackendModel{}
	for _, model := range existing {
		byName[model.Model] = model
	}
	seen := map[string]bool{}
	for _, model := range in {
		existingModel, ok := byName[model.Model]
		if !ok {
			return true
		}
		if model.Family != existingModel.Family ||
			model.Paid != existingModel.Paid ||
			model.MaxConcurrent != existingModel.MaxConcurrent ||
			model.ContextTokens != existingModel.ContextTokens ||
			model.Tier != existingModel.Tier {
			return true
		}
		seen[model.Model] = true
	}
	for name := range byName {
		if !seen[name] {
			return true
		}
	}
	return false
}
