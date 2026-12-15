package api

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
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
	_, ok := a.peerBackendAuth(w, r)
	if !ok {
		return
	}
	var req peerBackendSyncRequest
	if !decodeBody(w, r, &req, false) {
		return
	}
	ctx := r.Context()
	actor := actorOf(r)

	plan := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: []peerBackendSyncSkipped{},
	}

	// Validate and classify each incoming backend.
	var valid []peerBackendSyncEntry
	for _, item := range req.Backends {
		b := a.peerBackendFromItem(item)
		existing, err := a.deps.Store.GetBackend(ctx, item.Name)
		hasExisting := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			plan.Skipped = append(plan.Skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}

		// needModels
		if err := needModels(b); err != nil {
			plan.Skipped = append(plan.Skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}
		// checkTools
		prev := []store.BackendModel(nil)
		if hasExisting {
			prev = append([]store.BackendModel(nil), existing.Models...)
		}
		if err := a.checkTools(ctx, &b, prev); err != nil {
			plan.Skipped = append(plan.Skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}
		// validateBackend (basic, mirroring store.validateBackend)
		if err := validatePeerBackend(b); err != nil {
			plan.Skipped = append(plan.Skipped, peerBackendSyncSkipped{Name: item.Name, Reason: err.Error()})
			continue
		}

		entry := peerBackendSyncEntry{item: item, backend: b, existing: existing, hasExisting: hasExisting}
		if !hasExisting {
			// create
		} else {
			entry.fields = a.peerBackendFieldsChanged(item, existing)
			if len(entry.fields) == 0 {
				// same
			}
		}
		valid = append(valid, entry)
	}

	// Build dry-run plan classification.
	dryPlan := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: append([]peerBackendSyncSkipped(nil), plan.Skipped...),
	}
	for _, e := range valid {
		if !e.hasExisting {
			dryPlan.Create = append(dryPlan.Create, e.item.Name)
		} else if len(e.fields) == 0 {
			dryPlan.Same = append(dryPlan.Same, e.item.Name)
		} else {
			dryPlan.Update = append(dryPlan.Update, peerBackendSyncUpdate{Name: e.item.Name, FieldsChanged: e.fields})
		}
	}

	if req.DryRun {
		writeJSON(w, http.StatusOK, dryPlan)
		return
	}

	// Apply: add missing families first (ignore ErrConflict).
	families := map[string]bool{}
	for _, f := range req.Families {
		if strings.TrimSpace(f) != "" {
			families[strings.TrimSpace(f)] = true
		}
	}
	for _, item := range req.Backends {
		for _, m := range item.Models {
			if strings.TrimSpace(m.Family) != "" {
				families[strings.TrimSpace(m.Family)] = true
			}
		}
	}
	for f := range families {
		if err := a.deps.Store.AddFamily(ctx, actor, f); err != nil && !errors.Is(err, store.ErrConflict) {
			// ignore other errors
		}
	}

	applyPlan := peerBackendSyncPlan{
		Create:  []string{},
		Update:  []peerBackendSyncUpdate{},
		Same:    []string{},
		Skipped: append([]peerBackendSyncSkipped(nil), plan.Skipped...),
	}

	for _, e := range valid {
		b := e.backend
		if e.hasExisting {
			// preserve slots, retired, unconfined_verification
			b.Slots = e.existing.Slots
			b.Retired = e.existing.Retired
			b.UnconfinedVerification = e.existing.UnconfinedVerification
			// preserve learned window/tool/too_big
			byModel := map[string]store.BackendModel{}
			for _, m := range e.existing.Models {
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

		isCreate := !e.hasExisting
		isSame := e.hasExisting && len(e.fields) == 0

		if isSame {
			// no definition change; still store key if present
			if e.item.APIKey != "" {
				if err := a.deps.Store.SetBackendKey(ctx, actor, e.item.Name, e.item.APIKey); err != nil {
					applyPlan.Skipped = append(applyPlan.Skipped, peerBackendSyncSkipped{Name: e.item.Name, Reason: err.Error()})
					continue
				}
			}
			applyPlan.Same = append(applyPlan.Same, e.item.Name)
			continue
		}

		var applyErr error
		if isCreate {
			applyErr = a.deps.Engine.AddBackend(ctx, actor, b)
		} else {
			applyErr = a.deps.Engine.UpdateBackend(ctx, actor, b)
		}
		if applyErr != nil {
			applyPlan.Skipped = append(applyPlan.Skipped, peerBackendSyncSkipped{Name: e.item.Name, Reason: applyErr.Error()})
			continue
		}
		if e.item.APIKey != "" {
			if err := a.deps.Store.SetBackendKey(ctx, actor, e.item.Name, e.item.APIKey); err != nil {
				applyPlan.Skipped = append(applyPlan.Skipped, peerBackendSyncSkipped{Name: e.item.Name, Reason: err.Error()})
				continue
			}
		}
		a.emit("backend.update", map[string]any{"backend": e.item.Name})
		if isCreate {
			applyPlan.Create = append(applyPlan.Create, e.item.Name)
		} else {
			applyPlan.Update = append(applyPlan.Update, peerBackendSyncUpdate{Name: e.item.Name, FieldsChanged: e.fields})
		}
	}

	writeJSON(w, http.StatusOK, applyPlan)
}

func (a *API) peerBackendAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !a.peersEnabled() || a.deps.Store == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return "", false
	}
	peer, ok := a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return "", false
	}
	if p, err := a.deps.Store.GetPeer(r.Context(), peer); err == nil && !p.Enabled {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "peer is disabled"})
		return "", false
	}
	return peer, true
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
		DutyPercent: func(d int) int {
			if d == 0 {
				d = 100
			}
			if d >= 100 {
				return 0
			}
			return d
		}(item.DutyPercent),
		Retired:                item.Retired,
		UnconfinedVerification: item.UnconfinedVerification,
		Models:                 models,
	}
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

var peerBackendNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,21}$`)

func validatePeerBackend(b store.Backend) error {
	if !peerBackendNameRE.MatchString(b.Name) {
		return store.Invalid("name", "must match "+peerBackendNameRE.String())
	}
	if b.Name == "verify" || b.Name == "merge" {
		return store.Invalid("name", "is reserved")
	}
	apiTypes := map[string]bool{"ollama": true, "openai_compatible": true, "anthropic": true, "opencode": true, "kilo": true, "grok": true, "codex": true, "claude": true, "muse": true, "agy": true, "botchat_seat": true, "freebuff_seat": true}
	if !apiTypes[b.APIType] {
		return store.Invalid("api_type", "must be ollama, openai_compatible, anthropic, opencode, kilo, grok, codex, claude, muse, agy, botchat_seat or freebuff_seat")
	}
	hostless := map[string]bool{"opencode": true, "kilo": true, "grok": true, "codex": true, "claude": true, "muse": true, "agy": true, "botchat_seat": true, "freebuff_seat": true}
	if !hostless[b.APIType] {
		u, err := url.Parse(b.Host)
		if err != nil {
			return store.Invalid("host", "not a valid URL")
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return store.Invalid("host", "must be an http or https URL with a host")
		}
		if u.User != nil {
			return store.Invalid("host", "must not embed credentials")
		}
	}
	if b.CLIPath != strings.TrimSpace(b.CLIPath) || strings.ContainsAny(b.CLIPath, "\x00\r\n") {
		return store.Invalid("cli_path", "must be a single line without leading or trailing whitespace")
	}
	if b.MemoryBudgetMB < 0 || b.WindowCapTokens < 0 {
		return store.Invalid("memory_budget_mb", "memory budget and window cap must be 0 (not set) or more")
	}
	if b.DutyPercent != 0 && (b.DutyPercent < 10 || b.DutyPercent > 100) {
		return store.Invalid("duty_percent", "must be 100 (no cap) or between 10 and 99")
	}
	if b.DailyTokenCap < 0 || b.MonthlyTokenCap < 0 {
		return store.Invalid("daily_token_cap", "daily and monthly token caps must be 0 (no cap) or more")
	}
	if b.Slots < 1 {
		return store.Invalid("slots", "must be at least 1")
	}
	seen := map[string]bool{}
	for _, m := range b.Models {
		if m.Model == "" || m.Model != strings.TrimSpace(m.Model) {
			return store.Invalid("models", "model name required, without leading or trailing whitespace")
		}
		if m.MaxConcurrent < 0 {
			return store.Invalid("models", "model "+m.Model+": max_concurrent must be 0 (no limit) or more")
		}
		if m.Tools != "" && m.Tools != "yes" && m.Tools != "no" {
			return store.Invalid("models", "model "+m.Model+": tools must be yes, no or empty")
		}
		if m.Tier < 0 || m.Tier > 3 {
			return store.Invalid("models", "model "+m.Model+": tier must be 0 (not rated), 1, 2 or 3")
		}
		if m.ContextTokens < 0 {
			return store.Invalid("models", "model "+m.Model+": context_tokens must be 0 (unknown) or more")
		}
		if m.WindowTokens < 0 {
			return store.Invalid("models", "model "+m.Model+": window_tokens must be 0 (unknown) or more")
		}
		switch m.WindowSource {
		case "", "set", "observed", "host":
		default:
			return store.Invalid("models", "model "+m.Model+": window_source must be set, observed, host or empty")
		}
		if seen[m.Model] {
			return store.Invalid("models", "duplicate model "+m.Model)
		}
		seen[m.Model] = true
	}
	return nil
}
