package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func (a *API) registerSettings(mux muxer) {
	mux.HandleFunc("GET /api/settings", a.getSettings)
	mux.HandleFunc("GET /api/settings/all", a.getSettingsList)
	mux.HandleFunc("GET /api/computer", a.getComputer)
	mux.HandleFunc("PUT /api/computer", a.putComputer)
	mux.HandleFunc("PUT /api/settings", a.putSettings)
	mux.HandleFunc("GET /api/opencode/version", a.getOpencodeVersion)
}

// limitMap renders settings the way the store takes them back: integers as
// decimal text and durations as Go duration strings.
func limitMap(s store.Settings) map[string]string {
	dur := func(d time.Duration) string { return d.String() }
	return map[string]string{
		"max_attempts":          strconv.Itoa(s.MaxAttempts),
		"stuck_threshold":       strconv.Itoa(s.StuckThreshold),
		"max_infra_retries":     strconv.Itoa(s.MaxInfraRetries),
		"plan_max_rounds":       strconv.Itoa(s.PlanMaxRounds),
		"review_repair_limit":   strconv.Itoa(s.ReviewRepairLimit),
		"min_running_efforts":   strconv.Itoa(s.MinRunningEfforts),
		"stall_minutes":         strconv.Itoa(s.StallMinutes),
		"acceptance_rounds":     strconv.Itoa(s.AcceptanceRounds),
		"review_panel":          strconv.Itoa(s.ReviewPanel),
		"risky_review_panel":    strconv.Itoa(s.RiskyReviewPanel),
		"worker_timeout":        dur(s.WorkerTimeout),
		"review_timeout":        dur(s.ReviewTimeout),
		"plan_timeout":          dur(s.PlanTimeout),
		"verify_timeout":        dur(s.VerifyTimeout),
		"merger_timeout":        dur(s.MergerTimeout),
		"rulings_file":          s.RulingsFile,
		"rulings_file_area_map": s.RulingsFileAreaMap,
	}
}

// settingsView is the global settings: the overridable limits plus the
// opencode path, verify slots, the backend cooldown and the directory picker's
// roots.
func settingsView(s store.Settings) map[string]any {
	return map[string]any{
		"max_attempts":          s.MaxAttempts,
		"stuck_threshold":       s.StuckThreshold,
		"max_infra_retries":     s.MaxInfraRetries,
		"plan_max_rounds":       s.PlanMaxRounds,
		"review_repair_limit":   s.ReviewRepairLimit,
		"stage_home_keep_days":  s.StageHomeKeepDays,
		"log_keep_days":         s.LogKeepDays,
		"debug_keep_days":       s.DebugKeepDays,
		"min_free_space_gb":     s.MinFreeSpaceGB,
		"copies_folder":         s.CopiesFolder,
		"min_running_efforts":   s.MinRunningEfforts,
		"job_per_account_limit": s.JobPerAccountLimit,
		"job_node_limit":        s.JobNodeLimit,
		"job_build_limit":       s.JobBuildLimit,
		"stall_minutes":         s.StallMinutes,
		"acceptance_rounds":     s.AcceptanceRounds,
		"review_panel":          s.ReviewPanel,
		"risky_review_panel":    s.RiskyReviewPanel,
		"seat_in_use_rest":      s.SeatInUseRest.String(),
		"api_read_timeout_ms":   s.APIReadTimeoutMS,
		"api_slow_log_ms":       s.APISlowLogMS,
		"worker_timeout":        s.WorkerTimeout.String(),
		"review_timeout":        s.ReviewTimeout.String(),
		"plan_timeout":          s.PlanTimeout.String(),
		"verify_timeout":        s.VerifyTimeout.String(),
		"merger_timeout":        s.MergerTimeout.String(),
		"opencode_path":         s.OpencodePath,
		"botchat_url":           s.BotchatURL,
		"botchat_key_file":      s.BotchatKeyFile,
		"botchat_mode":          s.BotchatMode,
		"verify_slots":          s.VerifySlots,
		"context_floor_tokens":  s.ContextFloor,
		"backend_cooldown":      s.BackendCooldown.String(),
		"browse_roots":          s.BrowseRoots,
		"new_project_branch":    s.NewProjectBranch,
		"build_view":            s.BuildView,
		"opening_lines":         s.OpeningLines,
		"house_rules":           houseRulesText(s),
		"seat_mux":              s.SeatMux,
		"seat_profiles":         s.SeatProfiles,
		"notify_macos":          onOff(s.NotifyMacOS),
		"notify_command":        s.NotifyCommand,
		"notify_url":            s.NotifyURL,
		"lint_mode":             s.LintMode,
		"auto_retry":            onOff(s.AutoRetry),
		"auto_replan":           onOff(s.AutoReplan),
		"auto_risk":             onOff(s.AutoRisk),
		"risky_paths":           strings.Join(s.RiskyPaths, ", "),
		"risky_words":           strings.Join(s.RiskyWords, ", "),
		// The coordinator role (AF-19): its schedule, caps and runbook.
		"coordinator_check_minutes":   s.CoordinatorCheckMinutes,
		"coordinator_runs_per_day":    s.CoordinatorRunsPerDay,
		"coordinator_timeout":         s.CoordinatorTimeout.String(),
		"coordinator_runbook":         s.CoordinatorRunbook,
		"coordinator_actions_per_run": s.CoordinatorActionsPerRun,

		"stage_home_pressure_enabled": onOff(s.StageHomePressureEnabled),
		// Temporary (owner, 2026-12-21): keep each work review's issues in critic-findings.jsonl.
		"save_critic_findings":  onOff(s.SaveCriticFindings),
		"cleanup_after_merge":   onOff(s.CleanupAfterMerge),
		"debug_mode":            onOff(s.DebugMode),
		"rulings_file":          s.RulingsFile,
		"rulings_file_area_map": s.RulingsFileAreaMap,
	}
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := a.deps.Store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsView(s))
}

// putSettings applies the keys it is given (numbers or strings) in one
// transaction; the store validates them and names the field that is wrong.
func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if !decodeBody(w, r, &body, false) {
		return
	}
	if !listAsText(w, body, "browse_roots", "must be a list of absolute paths") || !listAsText(w, body, "opening_lines", "must be a list of lines") {
		return
	}
	patch, ok := flexStrings(w, body, "")
	if !ok {
		return
	}
	if name, ok := patch["node_name"]; ok && name != a.nodeName() && a.clusterOn(r.Context()) {
		badRequest(w, "node_name", "the other nodes know this one by its name: remove it there first")
		return
	}
	before, _ := a.deps.Store.GetSettings(r.Context())
	if err := a.deps.Store.UpdateSettings(r.Context(), actorOf(r), patch); err != nil {
		writeErr(w, err)
		return
	}
	// The page sends every key on each save; only a changed one needs a refresh.
	after, _ := a.deps.Store.GetSettings(r.Context())
	changed := map[string]string{}
	if before.VerifySlots != after.VerifySlots {
		changed["verify_slots"] = ""
	}
	if before.OpencodePath != after.OpencodePath {
		changed["opencode_path"] = ""
	}
	if before.Tuned(store.TuneGrokSeats) != after.Tuned(store.TuneGrokSeats) {
		changed[store.TuneGrokSeats] = ""
	}
	a.applySettings(r.Context(), changed)
	a.emit("settings.update", nil)
	a.getSettings(w, r)
}

// listAsText turns a setting that is a list into the JSON text the store keeps.
func listAsText(w http.ResponseWriter, body map[string]json.RawMessage, key, shape string) bool {
	raw, ok := body[key]
	if !ok {
		return true
	}
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil {
		badRequest(w, key, key+" "+shape)
		return false
	}
	text, _ := json.Marshal(items)
	body[key], _ = json.Marshal(string(text))
	return true
}

// applySettings makes a saved patch take effect now. Limits, cooldown and
// browse roots are read from the store at use time; the verify lane width and
// the opencode probe are state held elsewhere, so they are refreshed here.
func (a *API) applySettings(ctx context.Context, patch map[string]string) {
	if _, ok := patch["verify_slots"]; ok && a.deps.Engine != nil {
		_ = a.deps.Engine.SyncLanes(ctx)
	}
	if _, ok := patch["opencode_path"]; ok {
		a.probe(ctx)
	}
	if _, ok := patch[store.TuneGrokSeats]; ok && a.managedSeatManager() != nil {
		if err := a.ProvisionGrokHomes(ctx, "local"); err != nil {
			log.Printf("agentflow: the number of Grok seats could not be changed: %v", err)
		}
	}
}

// getOpencodeVersion reports the cached opencode probe; ?refresh=1 asks the
// runner again (OC1).
func (a *API) getOpencodeVersion(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		writeJSON(w, http.StatusOK, a.probe(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, a.openCode())
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// houseRulesText is the owner's text, or the built-in one while there is none.
func houseRulesText(s store.Settings) string {
	if s.HouseRules != "" {
		return s.HouseRules
	}
	text, _ := prompts.Load("standards") // built into the program: it cannot be missing
	return strings.TrimSpace(text)
}
