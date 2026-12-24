package api

import (
	"net/http"
	"slices"
	"sort"
	"time"
)

// The configuration file (export and import) carries what makes a lineup:
// backends with their models, tiers and tool flags, who does each job, and the
// settings that are about models and limits. It carries no project, effort,
// task or statistic, and no API key (keys are write-only everywhere). What a
// project chose for itself belongs to that project and is left out too.
const (
	configFormat  = "agentflow-config"
	configVersion = 1
)

func (a *API) registerConfig(mux muxer) {
	mux.HandleFunc("GET /api/config/export", a.exportConfig)
	mux.HandleFunc("POST /api/config/import", a.importConfig)
}

type configRef struct {
	Backend string `json:"backend"`
	Model   string `json:"model"`
}

type configBackend struct {
	Name            string `json:"name"`
	Host            string `json:"host"`
	APIType         string `json:"api_type"`
	Account         string `json:"account,omitempty"`
	Hosted          bool   `json:"hosted"`
	Paid            bool   `json:"paid"`
	Metered         bool   `json:"metered,omitempty"`
	DailyTokenCap   int64  `json:"daily_token_cap,omitempty"`
	MonthlyTokenCap int64  `json:"monthly_token_cap,omitempty"`
	Slots           int    `json:"slots"`
	MemoryBudgetMB  int    `json:"memory_budget_mb,omitempty"`
	WindowCapTokens int    `json:"window_cap_tokens,omitempty"`
	DutyPercent     int    `json:"duty_percent,omitempty"`
	Retired         bool   `json:"retired,omitempty"`
	// HasKey is information only: a key is never exported or imported.
	HasKey bool               `json:"has_key,omitempty"`
	Models []BackendModelView `json:"models"`
}

// ConfigDoc is the configuration file.
type ConfigDoc struct {
	Format     string          `json:"format"`
	Version    int             `json:"version"`
	ExportedAt string          `json:"exported_at,omitempty"`
	Settings   map[string]any  `json:"settings,omitempty"`
	Backends   []configBackend `json:"backends"`
	// Roles is what each job was given to: models, or the seat pool, first choice first.
	Roles map[string][]string `json:"roles,omitempty"`
	// Candidates is for a job that still has a list of single backends.
	Candidates map[string][]configRef `json:"candidates"`
}

// portableSettings are the settings an import applies: limits and timeouts,
// which describe how models are used. Where opencode lives, the directory
// picker's roots and the verify slots belong to the machine and stay as they
// are on the machine that imports.
var portableSettings = []string{"max_attempts", "stuck_threshold", "max_infra_retries", "plan_max_rounds", "stall_minutes", "acceptance_rounds", "review_panel", "risky_review_panel",
	"worker_timeout", "review_timeout", "plan_timeout", "verify_timeout", "merger_timeout", "backend_cooldown", "context_floor_tokens",
	"coordinator_check_minutes", "coordinator_runs_per_day", "coordinator_timeout", "coordinator_actions_per_run",
	"job_per_account_limit", "job_node_limit", "job_build_limit"}

// configRoles are the jobs a file can give out.
var configRoles = []string{"planner", "plan_reviewer", "worker", "reviewer", "merger", "coordinator"}

// exportConfig answers GET /api/config/export with the configuration as a download.
func (a *API) exportConfig(w http.ResponseWriter, r *http.Request) {
	snap, err := a.deps.Store.Snapshot(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	doc := ConfigDoc{Format: configFormat, Version: configVersion, ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Settings: map[string]any{}, Backends: []configBackend{}, Roles: snap.Settings.RoleSources, Candidates: map[string][]configRef{}}
	all := settingsView(snap.Settings)
	for _, k := range portableSettings {
		doc.Settings[k] = all[k]
	}
	for _, b := range snap.Backends {
		cb := configBackend{Name: b.Name, Host: b.Host, APIType: b.APIType, Account: b.Account, Hosted: b.Hosted, Paid: b.Paid, Slots: b.Slots,
			Metered: b.Metered, DailyTokenCap: b.DailyTokenCap, MonthlyTokenCap: b.MonthlyTokenCap,
			MemoryBudgetMB: b.MemoryBudgetMB, WindowCapTokens: b.WindowCapTokens, DutyPercent: b.DutyPercent, Retired: b.Retired, HasKey: b.HasKey, Models: []BackendModelView{}}
		for _, m := range b.Models {
			cb.Models = append(cb.Models, BackendModelView{Model: m.Model, Paid: m.Paid, MaxConcurrent: m.MaxConcurrent,
				ContextTokens: m.ContextTokens, WindowTokens: m.WindowTokens, WindowSource: m.WindowSource, Tier: m.Tier, Tools: m.Tools})
		}
		doc.Backends = append(doc.Backends, cb)
	}
	cands := slices.Clone(snap.Candidates)
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Position < cands[j].Position })
	for _, c := range cands {
		if c.Scope == "global" && len(doc.Roles[c.Role]) == 0 {
			doc.Candidates[c.Role] = append(doc.Candidates[c.Role], configRef{c.Backend, c.Model})
		}
	}
	w.Header().Set("Content-Disposition", `attachment; filename="agentflow-config-`+time.Now().Format("2006-01-02")+`.json"`)
	writeJSON(w, http.StatusOK, doc)
}
