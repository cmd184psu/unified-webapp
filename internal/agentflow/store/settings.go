package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
)

// Settings is the typed view of the settings table (CF1). The same shape,
// after project overrides are applied, is a project's effective limits (CF2).
type Settings struct {
	MaxAttempts     int
	StuckThreshold  int
	MaxInfraRetries int
	PlanMaxRounds   int
	// ReviewRepairLimit is how many review repairs a task may fail on while its
	// verify passes before the next repair verdict is recorded as follow-up
	// findings and the task goes on; 0 never waives a review.
	ReviewRepairLimit int
	// StageHomeKeepDays is how many days a finished stage's home directory is
	// kept before pruning; 0 deletes it as soon as the stage is done (AF-15b).
	StageHomeKeepDays int
	// LogKeepDays is how many days clean-log and archive files are kept before
	// pruning; 0 keeps everything.
	LogKeepDays int
	// StageHomePressureEnabled enables the engine-owned bounded disk-pressure pass.
	StageHomePressureEnabled bool
	// DebugMode is the owner's debug switch (2026-12-22), off by default: while on, nothing is cleaned up
	// (stage homes, worktrees, branches, baselines, old logs, an abandoned or finished effort's records) and
	// the queue seats record a full trace of what was typed and shown. Normal operation keeps nothing.
	DebugMode bool
	// DebugKeepDays is how many days debug mode keeps material before it is cleaned as usual.
	DebugKeepDays int
	// SaveCriticFindings is a TEMPORARY option (owner, 2026-12-21): while on, every finished work review
	// appends its issues to critic-findings.jsonl in the data directory, so the recurring minor
	// findings can be studied. A finished effort's rows are deleted, so nothing else keeps them.
	// Default off; remove it once the study is done.
	SaveCriticFindings bool
	// MinFreeSpaceGB is the free-disk threshold below which agentflow stops
	// starting new stages (AF-15b); 20 by default.
	MinFreeSpaceGB int
	// MinRunningEfforts is how many efforts auto-start keeps running across
	// projects (AF-15); 0 turns auto-start off.
	MinRunningEfforts int
	// JobPerAccountLimit is how many queued jobs may run at once on backends
	// that share one account label; 4 by default.
	JobPerAccountLimit int
	// JobNodeLimit is how many queued jobs may run at once on this node; 4 by default.
	JobNodeLimit int
	// JobBuildLimit is how many verify (build) jobs may run at once on this node; 2 by default.
	JobBuildLimit int
	// StallMinutes is how long a stage may say nothing, and how long a running
	// effort may sit with nothing in flight, before it counts as stalled (H30).
	StallMinutes int
	// AcceptanceRounds is how many times the merged result of a finished effort
	// is checked against the FRD and the gaps turned into follow-up tasks; 0
	// turns the check off (H31).
	AcceptanceRounds int
	// ReviewPanel is how many different reviewer models must each pass a
	// task before it merges; 1 is a single reviewer.
	ReviewPanel int
	// RiskyReviewPanel is how many distinct reviewer families must each pass a
	// risky task before it merges; 2 by default. A risky task never merges on
	// a single family's pass.
	RiskyReviewPanel int
	WorkerTimeout    time.Duration
	ReviewTimeout    time.Duration
	PlanTimeout      time.Duration
	VerifyTimeout    time.Duration
	// MergerTimeout bounds one merger stage that resolves a conflicted merge (AF-18).
	MergerTimeout time.Duration
	// CoordinatorCheckMinutes is how often the coordinator self-check runs; 0 = off (AF-19).
	CoordinatorCheckMinutes int
	// CoordinatorRunsPerDay caps how many coordinator runs may start per day (AF-19).
	CoordinatorRunsPerDay int
	// CoordinatorTimeout bounds one coordinator stage (AF-19).
	CoordinatorTimeout time.Duration
	// CoordinatorRunbook is the file the coordinator stage's prompt tells it to follow
	// (AF-19); empty, the default, means the prompt alone.
	CoordinatorRunbook string
	// CoordinatorActionsPerRun caps how many of a run's declared actions the engine applies
	// (AF-19); 20 by default.
	CoordinatorActionsPerRun int
	// PeersEnabled enables agentflow-to-agentflow pairing (AF-24).
	PeersEnabled bool
	// NodeName is this node's name in peer status; empty derives from hostname.
	NodeName string
	// PeerPollSeconds is the peer status poll interval (AF-24).
	PeerPollSeconds int
	// NodeRank decides which node leads: the highest that answers. ClusterWaits is how long they wait for
	// each other.
	NodeRank int
	// CopiesFolder is where this node keeps its copies of other nodes' projects. It may start with ~/.
	CopiesFolder string
	ClusterWaits cluster.Waits
	// DelegationTimeoutMinutes is how long an owner waits for a peer before re-queuing locally.
	DelegationTimeoutMinutes int
	OpencodePath             string
	// BotchatURL is the BotChat service address and BotchatKeyFile the file holding the
	// API key every agent shares; both empty means the relay is off.
	BotchatURL     string
	BotchatKeyFile string
	// ReviewCallsign is the BotChat callsign the review API posts verdicts as
	// (AF-14); default agentflow-review.
	ReviewCallsign string
	// BotchatMode is "mirror" (post what happens) or "dispatch" (also hand each stage to an
	// agent through BotChat).
	BotchatMode string
	VerifySlots int
	// ContextFloor is the context window assumed for a model whose served
	// window is not known (H15).
	ContextFloor int
	// BackendCooldown is how long an unreachable backend is skipped (MB7).
	BackendCooldown time.Duration
	// SeatInUseRest is how long a seat's backend/model rests after being in
	// use before the next pick may use it (R3); 10 minutes by default.
	SeatInUseRest time.Duration
	// SeatMux is the multiplexer interactive seats run in ("tmux").
	SeatMux string
	// SeatProfiles is a JSON object of interactive seat profiles by name, overriding the
	// built-in ones; empty uses the built-ins.
	SeatProfiles string
	// NotifyMacOS shows a macOS notification when something new needs attention.
	NotifyMacOS bool
	// NotifyCommand is run with the notice text as its one argument; NotifyURL is POSTed
	// {"text": ...}. Empty means off.
	NotifyCommand string
	NotifyURL     string
	// RoleSources is what each role is given to: models by name, and SeatPool. See rolesources.go.
	RoleSources map[string][]string
	// HomeAccounts is the account that belongs to each home.
	HomeAccounts map[string]string
	// ProvidersOff are the providers that do no work for this computer.
	ProvidersOff map[string]bool
	// FastHomes are the homes whose seats work on the fast form of their model.
	FastHomes []string
	// RemovedNodes says when the owner took a node out of the cluster, in Unix ms by its name.
	RemovedNodes map[string]int64
	// HouseRules are the owner's rules for all code AF makes (T14); empty means the built-in ones.
	HouseRules string
	// OpeningLines start a seat's job; the owner edits them on the Seats page (H17).
	OpeningLines []string
	// NewProjectBranch takes the finished work of a project that is added on the page.
	NewProjectBranch string
	// BuildView is the view in which the build screen opens (U12).
	BuildView string
	// BrowseRoots are the directories the server-side directory picker may
	// list; an empty stored value means the server user's home directory.
	BrowseRoots []string
	LintMode    string // off, warn or enforce (global-only)
	// AutoRetry allows infrastructure failures to retry on the next candidate model (AF-17).
	AutoRetry bool
	// AutoReplan turns a quoted FRD contradiction into a single attention item (AF-17).
	AutoReplan bool
	// AutoRisk flags a task automatically when it touches risky code (AF-26):
	// a migration, the auth package, the config loader or the deploy code, or a
	// title or prompt that names a risky subject. On by default.
	AutoRisk bool
	// RiskyPaths and RiskyWords are the auto-risk rules (AF-26). A
	// files_touched entry that matches a path, or a title/prompt mentioning a
	// word, flags the task. Both are comma lists; an empty list turns that
	// half of the rule off.
	RiskyPaths []string
	RiskyWords []string
	// RulingsFile is the project-relative path to the project's RULINGS.md (the oracle),
	// e.g. docs/rulings/RULINGS.md. Empty means the oracle is off for this project. It must
	// be a relative path (not absolute, no ".." components) so it cannot point outside the
	// project repo.
	RulingsFile string
	// RulingsFileAreaMap is a JSON object mapping path prefixes (each suffixed with "*")
	// to area tags, e.g. {"src/rules/corruption*": "corruption"}. It turns a task's
	// files_touched paths into the area tags the rulings table uses. Empty means no
	// path->area matches (process rulings still apply).
	RulingsFileAreaMap string
	// APIReadTimeoutMS is the deadline for a read (GET) API handler; one that
	// runs past it answers 503 (AF-27b). 0 turns the deadline off.
	APIReadTimeoutMS int
	// APISlowLogMS is how long a request may take before it is logged once as a
	// slow request (AF-27b); 0 turns the log off.
	APISlowLogMS int
	// CleanupAfterMerge removes an effort's artifacts and rows once it merges
	// (D15); off keeps everything exactly as it is.
	CleanupAfterMerge bool
	// CleanerMode is how cleanup runs when it is on: "script" (write the plan,
	// delete nothing) or "live" (execute the plan) (D13).
	CleanerMode string
	// tuned holds the whole-number settings of tunables.go; read one with Tuned.
	tuned map[string]int
}

// Resolver modes.
const stageHomePressureKey, lintModeKey = "stage_home_pressure_enabled", "lint_mode"

// debugModeKey is the debug switch (default off); it is not stored until set.
const debugModeKey = "debug_mode"

// saveCriticFindingsKey is the temporary save-critic-findings option (default off).
const saveCriticFindingsKey = "save_critic_findings"

// logKeepDaysKey is a setting with a built-in default: it is not stored until set.
const logKeepDaysKey = "log_keep_days"

// debugKeepDaysKey bounds how long debug mode keeps what would otherwise be deleted.
const (
	debugKeepDaysKey     = "debug_keep_days"
	defaultDebugKeepDays = "10"
)

// DebugHolds says whether debug mode still keeps material that was finished at the given time (in milliseconds).
func (s Settings) DebugHolds(finished int64, now time.Time) bool {
	return s.DebugMode && now.Sub(time.UnixMilli(finished)) < time.Duration(s.DebugKeepDays)*24*time.Hour
}

// reviewRepairLimitKey is a setting with a built-in default: it is not stored until set.
const reviewRepairLimitKey = "review_repair_limit"

// Job concurrency limits have built-in defaults too.
const jobPerAccountLimitKey, jobNodeLimitKey, jobBuildLimitKey = "job_per_account_limit", "job_node_limit", "job_build_limit"

const (
	LintOff     = "off"
	LintWarn    = "warn"
	LintEnforce = "enforce"
)

// DefaultRiskyPaths and DefaultRiskyWords are the AF-26 auto-risk rules: the
// migrations (by name and by the migrations/ directory), the auth package, the
// config loader and the deploy code, and the subjects a title or prompt can
// name. A setting key that is absent falls back to these; an empty value is an
// empty list.
var (
	DefaultRiskyPaths = []string{
		"internal/agentflow/store/migrate.go",
		"migrations/",
		"internal/platform/auth/",
		"internal/platform/config/",
		"deploy/",
	}
	// A bare "key" is not among them: almost every program has keys of maps and keys to press.
	DefaultRiskyWords = []string{"migration", "promote", "auth", "credential", "credentials", "password", "API key", "API keys", "secret key", "private key"}
)

// limitKeys are the settings a project may override.
var limitKeys = []string{
	"max_attempts", "stuck_threshold", "max_infra_retries", "plan_max_rounds", "stall_minutes", "acceptance_rounds", "review_panel", "risky_review_panel",
	"worker_timeout", "review_timeout", "plan_timeout", "verify_timeout", "merger_timeout",
	"cleanup_after_merge", "cleaner_mode", "review_repair_limit",
	"rulings_file", "rulings_file_area_map",
}

func isLimitKey(k string) bool {
	if _, ok := tunable(k); ok {
		return true
	}
	for _, l := range limitKeys {
		if l == k {
			return true
		}
	}
	return false
}

// querier is satisfied by *sql.Tx and *sql.DB.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readKV(ctx context.Context, q querier, query string, args ...any) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

// parseSettings validates a full key/value map (the global rows, possibly
// overlaid with a project's overrides) and returns the typed value. Every
// key is checked, including the cross-field rule stuck_threshold <= max_attempts.
// max_attempts therefore has a floor of 2: stuck_threshold is at least 2, so
// a single attempt could never satisfy the rule.
func parseSettings(m map[string]string) (Settings, error) {
	var s Settings
	var err error
	if s.MaxAttempts, err = validateInt("max_attempts", m["max_attempts"], 2, 50); err != nil {
		return s, err
	}
	if s.StuckThreshold, err = validateInt("stuck_threshold", m["stuck_threshold"], 2, 50); err != nil {
		return s, err
	}
	if s.StuckThreshold > s.MaxAttempts {
		return s, Invalid("stuck_threshold", fmt.Sprintf("must not exceed max_attempts (%d)", s.MaxAttempts))
	}
	if s.MaxInfraRetries, err = validateInt("max_infra_retries", m["max_infra_retries"], 0, 50); err != nil {
		return s, err
	}
	if s.PlanMaxRounds, err = validateInt("plan_max_rounds", m["plan_max_rounds"], 1, 50); err != nil {
		return s, err
	}
	rrl := m["review_repair_limit"]
	if strings.TrimSpace(rrl) == "" {
		rrl = "3" // not stored: the default
	}
	if s.ReviewRepairLimit, err = validateInt("review_repair_limit", rrl, 0, 20); err != nil {
		return s, err
	}
	if s.StageHomeKeepDays, err = validateInt("stage_home_keep_days", m["stage_home_keep_days"], 0, 365); err != nil {
		return s, err
	}
	lk := m[logKeepDaysKey]
	if strings.TrimSpace(lk) == "" {
		lk = "30" // not stored: the default
	}
	if s.LogKeepDays, err = validateInt(logKeepDaysKey, lk, 0, 365); err != nil {
		return s, err
	}
	dk := m[debugKeepDaysKey]
	if strings.TrimSpace(dk) == "" {
		dk = defaultDebugKeepDays // not stored: the default
	}
	if s.DebugKeepDays, err = validateInt(debugKeepDaysKey, dk, 1, 365); err != nil {
		return s, err
	}
	switch strings.ToLower(strings.TrimSpace(m[stageHomePressureKey])) {
	case "", "on", "true", "1", "yes":
		s.StageHomePressureEnabled = true
	case "off", "false", "0", "no":
		s.StageHomePressureEnabled = false
	default:
		return s, Invalid(stageHomePressureKey, "must be on or off")
	}
	switch strings.ToLower(strings.TrimSpace(m[debugModeKey])) {
	case "", "off", "false", "0", "no":
		s.DebugMode = false
	case "on", "true", "1", "yes":
		s.DebugMode = true
	default:
		return s, Invalid(debugModeKey, "must be on or off")
	}
	switch strings.ToLower(strings.TrimSpace(m[saveCriticFindingsKey])) {
	case "", "off", "false", "0", "no":
		s.SaveCriticFindings = false
	case "on", "true", "1", "yes":
		s.SaveCriticFindings = true
	default:
		return s, Invalid(saveCriticFindingsKey, "must be on or off")
	}
	if s.MinFreeSpaceGB, err = validateInt("min_free_space_gb", m["min_free_space_gb"], 1, 10000); err != nil {
		return s, err
	}
	if s.MinRunningEfforts, err = validateInt("min_running_efforts", m["min_running_efforts"], 0, 64); err != nil {
		return s, err
	}
	jpa := m[jobPerAccountLimitKey]
	if strings.TrimSpace(jpa) == "" {
		jpa = "4"
	}
	if s.JobPerAccountLimit, err = validateInt(jobPerAccountLimitKey, jpa, 1, 1000); err != nil {
		return s, err
	}
	jnode := m[jobNodeLimitKey]
	if strings.TrimSpace(jnode) == "" {
		jnode = "4"
	}
	if s.JobNodeLimit, err = validateInt(jobNodeLimitKey, jnode, 1, 1000); err != nil {
		return s, err
	}
	jbuild := m[jobBuildLimitKey]
	if strings.TrimSpace(jbuild) == "" {
		jbuild = "2"
	}
	if s.JobBuildLimit, err = validateInt(jobBuildLimitKey, jbuild, 1, 1000); err != nil {
		return s, err
	}
	if s.StallMinutes, err = validateInt("stall_minutes", m["stall_minutes"], 0, 100); err != nil {
		return s, err
	}
	if s.AcceptanceRounds, err = validateInt("acceptance_rounds", m["acceptance_rounds"], 0, 5); err != nil {
		return s, err
	}
	if s.ReviewPanel, err = validateInt("review_panel", m["review_panel"], 1, 3); err != nil {
		return s, err
	}
	if s.RiskyReviewPanel, err = validateInt("risky_review_panel", m["risky_review_panel"], 1, 3); err != nil {
		if strings.TrimSpace(m["risky_review_panel"]) == "" {
			s.RiskyReviewPanel = 2
		} else {
			return s, err
		}
	}
	if s.APIReadTimeoutMS, err = validateInt("api_read_timeout_ms", m["api_read_timeout_ms"], 0, 60000); err != nil {
		if strings.TrimSpace(m["api_read_timeout_ms"]) == "" {
			s.APIReadTimeoutMS = 5000
		} else {
			return s, err
		}
	}
	if s.APISlowLogMS, err = validateInt("api_slow_log_ms", m["api_slow_log_ms"], 0, 60000); err != nil {
		if strings.TrimSpace(m["api_slow_log_ms"]) == "" {
			s.APISlowLogMS = 2000
		} else {
			return s, err
		}
	}
	if s.WorkerTimeout, err = validateTimeout("worker_timeout", m["worker_timeout"]); err != nil {
		return s, err
	}
	if s.ReviewTimeout, err = validateTimeout("review_timeout", m["review_timeout"]); err != nil {
		return s, err
	}
	if s.PlanTimeout, err = validateTimeout("plan_timeout", m["plan_timeout"]); err != nil {
		return s, err
	}
	if s.VerifyTimeout, err = validateTimeout("verify_timeout", m["verify_timeout"]); err != nil {
		return s, err
	}
	if s.MergerTimeout, err = validateTimeout("merger_timeout", m["merger_timeout"]); err != nil {
		if strings.TrimSpace(m["merger_timeout"]) == "" {
			s.MergerTimeout = 30 * time.Minute
		} else {
			return s, err
		}
	}
	if s.CoordinatorCheckMinutes, err = validateInt("coordinator_check_minutes", m["coordinator_check_minutes"], 0, 1440); err != nil {
		if strings.TrimSpace(m["coordinator_check_minutes"]) == "" {
			s.CoordinatorCheckMinutes = 60
		} else {
			return s, err
		}
	}
	if s.CoordinatorRunsPerDay, err = validateInt("coordinator_runs_per_day", m["coordinator_runs_per_day"], 0, 1000); err != nil {
		if strings.TrimSpace(m["coordinator_runs_per_day"]) == "" {
			s.CoordinatorRunsPerDay = 24
		} else {
			return s, err
		}
	}
	if s.CoordinatorTimeout, err = validateTimeout("coordinator_timeout", m["coordinator_timeout"]); err != nil {
		if strings.TrimSpace(m["coordinator_timeout"]) == "" {
			s.CoordinatorTimeout = 30 * time.Minute
		} else {
			return s, err
		}
	}
	s.CoordinatorRunbook = strings.TrimSpace(m["coordinator_runbook"])
	if s.CoordinatorRunbook != "" && !filepath.IsAbs(s.CoordinatorRunbook) && !strings.HasPrefix(s.CoordinatorRunbook, "~/") {
		return s, Invalid("coordinator_runbook", "must be an absolute path or start with ~/")
	}
	if s.CoordinatorActionsPerRun, err = validateInt("coordinator_actions_per_run", m["coordinator_actions_per_run"], 0, 200); err != nil {
		if strings.TrimSpace(m["coordinator_actions_per_run"]) == "" {
			s.CoordinatorActionsPerRun = 20
		} else {
			return s, err
		}
	}
	s.OpencodePath = strings.TrimSpace(m["opencode_path"])
	if s.OpencodePath == "" {
		return s, Invalid("opencode_path", "required")
	}
	if s.BotchatURL, err = validateBotchatURL(m["botchat_url"]); err != nil {
		return s, err
	}
	s.BotchatKeyFile = strings.TrimSpace(m["botchat_key_file"])
	if s.BotchatKeyFile != "" && !filepath.IsAbs(s.BotchatKeyFile) && !strings.HasPrefix(s.BotchatKeyFile, "~/") {
		return s, Invalid("botchat_key_file", "must be an absolute path or start with ~/")
	}
	s.ReviewCallsign = strings.TrimSpace(m["review_callsign"])
	if s.ReviewCallsign == "" {
		s.ReviewCallsign = "agentflow-review"
	}
	s.BotchatMode = strings.TrimSpace(m["botchat_mode"])
	if s.BotchatMode == "" {
		s.BotchatMode = "mirror"
	}
	if s.BotchatMode != "mirror" && s.BotchatMode != "dispatch" {
		return s, Invalid("botchat_mode", "must be mirror or dispatch")
	}
	s.LintMode = strings.TrimSpace(m[lintModeKey])
	if s.LintMode == "" {
		s.LintMode = LintEnforce
	}
	if s.LintMode != LintOff && s.LintMode != LintWarn && s.LintMode != LintEnforce {
		return s, Invalid(lintModeKey, "must be off, warn or enforce")
	}
	for key, dst := range map[string]*bool{
		"auto_retry":  &s.AutoRetry,
		"auto_replan": &s.AutoReplan,
	} {
		switch strings.ToLower(strings.TrimSpace(m[key])) {
		case "", "off", "false", "0", "no":
			*dst = false
		case "on", "true", "1", "yes":
			*dst = true
		default:
			return s, Invalid(key, "must be on or off")
		}
	}
	if strings.TrimSpace(m["auto_retry"]) == "" {
		s.AutoRetry = true
	}
	if s.VerifySlots, err = validateInt("verify_slots", m["verify_slots"], 1, 64); err != nil {
		return s, err
	}
	if s.ContextFloor, err = validateInt("context_floor_tokens", m["context_floor_tokens"], 2048, 4194304); err != nil {
		return s, err
	}
	if s.BackendCooldown, err = validateTimeout("backend_cooldown", m["backend_cooldown"]); err != nil {
		return s, err
	}
	if s.SeatInUseRest, err = validateTimeout("seat_in_use_rest", m["seat_in_use_rest"]); err != nil {
		if strings.TrimSpace(m["seat_in_use_rest"]) == "" {
			s.SeatInUseRest = 10 * time.Minute
		} else {
			return s, err
		}
	}
	if s.BrowseRoots, err = parseBrowseRoots(m["browse_roots"]); err != nil {
		return s, err
	}
	if s.NewProjectBranch, err = parseWorkBranch(m[newProjectBranchKey]); err != nil {
		return s, err
	}
	if s.BuildView, err = parseBuildView(m[buildViewKey]); err != nil {
		return s, err
	}
	if s.RoleSources, err = parseRoleSources(m[roleSourcesKey]); err != nil {
		return s, err
	}
	if s.HomeAccounts, err = parseHomeAccounts(m[homeAccountsKey]); err != nil {
		return s, err
	}
	if s.ProvidersOff, err = parseProvidersOff(m[providersOffKey]); err != nil {
		return s, err
	}
	if s.FastHomes, err = parseFastHomes(m[fastHomesKey]); err != nil {
		return s, err
	}
	if s.RemovedNodes, err = parseRemovedNodes(m[RemovedNodesKey]); err != nil {
		return s, err
	}
	s.HouseRules = strings.TrimSpace(m[houseRulesKey])
	if s.OpeningLines, err = parseOpeningLines(m[openingLinesKey]); err != nil {
		return s, err
	}
	s.SeatMux = strings.TrimSpace(m["seat_mux"])
	if s.SeatMux == "" {
		s.SeatMux = "tmux"
	}
	// "termsvc:<socket>" is the terminal service; runner/mux.New builds it from the same text.
	if sock, ok := strings.CutPrefix(s.SeatMux, "termsvc:"); s.SeatMux != "tmux" && !(ok && filepath.IsAbs(sock)) {
		return s, Invalid("seat_mux", "must be tmux or termsvc:<absolute path of the termd socket>")
	}
	s.SeatProfiles = strings.TrimSpace(m["seat_profiles"])
	if s.SeatProfiles != "" {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s.SeatProfiles), &probe); err != nil {
			return s, Invalid("seat_profiles", "must be a JSON object of profiles by name")
		}
		for name, raw := range probe {
			var p struct {
				QuietLines []string `json:"quiet_lines"`
			}
			if json.Unmarshal(raw, &p) != nil {
				return s, Invalid("seat_profiles", fmt.Sprintf("profile %q must be a JSON object", name))
			}
			for _, q := range p.QuietLines {
				if _, err := regexp.Compile(q); err != nil {
					return s, Invalid("seat_profiles", fmt.Sprintf("profile %q: quiet_lines %q is not a regular expression: %v", name, q, err))
				}
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(m["notify_macos"])) {
	case "", "on", "true", "1", "yes":
		s.NotifyMacOS = true
	case "off", "false", "0", "no":
	default:
		return s, Invalid("notify_macos", "must be on or off")
	}
	s.NotifyCommand = strings.TrimSpace(m["notify_command"])
	if s.NotifyURL, err = validateNotifyURL(m["notify_url"]); err != nil {
		return s, err
	}
	// "off" means no rulings (the oracle is disabled); a blank value is the
	// same as off for the global setting, and inherits the global value for a
	// project override.
	rf := strings.TrimSpace(m["rulings_file"])
	if strings.EqualFold(rf, "off") {
		s.RulingsFile = ""
	} else {
		s.RulingsFile = rf
		if s.RulingsFile != "" {
			if filepath.IsAbs(s.RulingsFile) {
				return s, Invalid("rulings_file", "must be a path relative to the project repo")
			}
			clean := filepath.Clean(s.RulingsFile)
			if strings.HasPrefix(clean, "..") || strings.Contains(clean, string(filepath.Separator)+".."+string(filepath.Separator)) ||
				clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				return s, Invalid("rulings_file", "must not traverse outside the project repo")
			}
		}
	}
	ram := strings.TrimSpace(m["rulings_file_area_map"])
	if strings.EqualFold(ram, "off") {
		s.RulingsFileAreaMap = ""
	} else {
		s.RulingsFileAreaMap = ram
		if s.RulingsFileAreaMap != "" {
			var probe map[string]string
			if err := json.Unmarshal([]byte(s.RulingsFileAreaMap), &probe); err != nil {
				return s, Invalid("rulings_file_area_map", "must be a JSON object of path-prefix -> area tag")
			}
			for k, v := range probe {
				if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
					return s, Invalid("rulings_file_area_map", "every entry needs a non-empty prefix and area tag")
				}
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(m["peers_enabled"])) {
	case "", "off", "false", "0", "no":
		s.PeersEnabled = false
	case "on", "true", "1", "yes":
		s.PeersEnabled = true
	default:
		return s, Invalid("peers_enabled", "must be on or off")
	}
	s.NodeName = strings.TrimSpace(m["node_name"])
	if err := readClusterSettings(m, &s); err != nil {
		return s, err
	}
	if s.PeerPollSeconds, err = validateInt("peer_poll_seconds", m["peer_poll_seconds"], 0, 3600); err != nil {
		if strings.TrimSpace(m["peer_poll_seconds"]) == "" {
			s.PeerPollSeconds = 60
		} else {
			return s, err
		}
	}
	if strings.TrimSpace(m["peer_poll_seconds"]) == "" {
		s.PeerPollSeconds = 60
	}
	// AF-26 auto-risk: on unless the owner turns it off, with the default paths
	// and words for a database that predates the keys.
	switch strings.ToLower(strings.TrimSpace(m["auto_risk"])) {
	case "", "on", "true", "1", "yes":
		s.AutoRisk = true
	case "off", "false", "0", "no":
		s.AutoRisk = false
	default:
		return s, Invalid("auto_risk", "must be on or off")
	}
	s.RiskyPaths = settingList(m, "risky_paths", DefaultRiskyPaths)
	s.RiskyWords = settingList(m, "risky_words", DefaultRiskyWords)
	if strings.TrimSpace(m["delegation_timeout_minutes"]) == "" {
		s.DelegationTimeoutMinutes = 30
	} else if v, err := validateInt("delegation_timeout_minutes", m["delegation_timeout_minutes"], 1, 10000); err != nil {
		return s, err
	} else {
		s.DelegationTimeoutMinutes = v
	}
	// AF self-cleanup (D13, D15): cleanup_after_merge (on/off, default on) and
	// cleaner_mode (live; the script mode is gone).
	switch strings.ToLower(strings.TrimSpace(m["cleanup_after_merge"])) {
	case "", "on", "true", "1", "yes":
		s.CleanupAfterMerge = true
	case "off", "false", "0", "no":
		s.CleanupAfterMerge = false
	default:
		return s, Invalid("cleanup_after_merge", "must be on or off")
	}
	s.CleanerMode = strings.ToLower(strings.TrimSpace(m["cleaner_mode"]))
	if s.CleanerMode == "" {
		s.CleanerMode = "live"
	}
	if s.CleanerMode != "live" {
		return s, Invalid("cleaner_mode", "must be live (the script mode is gone)")
	}
	s.tuned, err = parseTunables(m)
	return s, err
}

// settingList reads a comma-list setting: a key that is not stored uses def, and
// a key stored empty is an empty list.
func settingList(m map[string]string, key string, def []string) []string {
	raw, ok := m[key]
	if !ok {
		return append([]string(nil), def...)
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// validateNotifyURL accepts an empty value (off) or an http(s) address.
func validateNotifyURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", Invalid("notify_url", "must be an http or https address")
	}
	return v, nil
}

// validateBotchatURL accepts an empty value (off) or an http(s) address with a host, no login
// and no query.
func validateBotchatURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return "", Invalid("botchat_url", "must be an http or https address like https://botchat.example.net")
	}
	return strings.TrimRight(v, "/"), nil
}

// parseBrowseRoots reads the stored browse_roots value: a JSON list of
// absolute paths, or empty for the whole filesystem ("/"): the picker is
// unrestricted until the owner narrows it.
func parseBrowseRoots(v string) ([]string, error) {
	var roots []string
	if v != "" {
		if err := json.Unmarshal([]byte(v), &roots); err != nil {
			return nil, Invalid("browse_roots", "must be a list of absolute paths")
		}
	}
	if len(roots) == 0 {
		return []string{"/"}, nil
	}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if !filepath.IsAbs(r) {
			return nil, Invalid("browse_roots", fmt.Sprintf("%q is not an absolute path", r))
		}
		out = append(out, filepath.Clean(r))
	}
	return out, nil
}

func loadSettings(ctx context.Context, q querier) (Settings, error) {
	m, err := readKV(ctx, q, `SELECT key, value FROM settings`)
	if err != nil {
		return Settings{}, err
	}
	return parseSettings(m)
}

func loadEffective(ctx context.Context, q querier, slug string) (Settings, error) {
	m, err := readKV(ctx, q, `SELECT key, value FROM settings`)
	if err != nil {
		return Settings{}, err
	}
	over, err := readKV(ctx, q, `SELECT key, value FROM project_limits WHERE project = ?`, slug)
	if err != nil {
		return Settings{}, err
	}
	for k, v := range over {
		m[k] = v
	}
	return parseSettings(m)
}

// GetSettings returns the global settings.
// RawSetting reads one dedicated settings row that is not part of Settings, such as a component's own memory.
func (s *Store) RawSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetRawSetting writes one dedicated settings row.
func (s *Store) SetRawSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	return loadSettings(ctx, s.db)
}

// Setting returns one raw settings value. A missing key is empty.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// UpdateSettings applies patch (key -> value; ints as decimals, timeouts as Go
// durations such as "45m") in one transaction. The merged result must be
// valid both globally and for every project with overrides (CF1, SV1); an
// invalid patch changes nothing and returns an ErrInvalid naming the field.
func (s *Store) UpdateSettings(ctx context.Context, actor string, patch map[string]string) error {
	if len(patch) == 0 {
		return Invalid("settings", "no changes given")
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		m, err := readKV(ctx, tx, `SELECT key, value FROM settings`)
		if err != nil {
			return err
		}
		for k, v := range patch {
			if strings.HasPrefix(k, unconfinedVerificationPrefix) {
				return Invalid(k, "use the owner-authorized backend operation")
			}
			if strings.HasPrefix(k, requiredFeedbackEnvPrefix) {
				return Invalid(k, "set required_feedback_env on the project")
			}
			if strings.HasPrefix(k, projectSourcesPrefix) {
				return Invalid(k, "set the roles of the project")
			}
			_, known := m[k]
			if !known && !listedSetting(k) && !slices.Contains(unstoredKeys, k) {
				return Invalid(k, "unknown setting")
			}
			m[k] = strings.TrimSpace(v)
		}
		if _, err := parseSettings(m); err != nil {
			return err
		}
		keys := make([]string, 0, len(patch))
		for k := range patch {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, m[k]); err != nil {
				return err
			}
		}
		// A project override may now conflict with the new global value.
		slugs, err := projectSlugs(ctx, tx)
		if err != nil {
			return err
		}
		for _, slug := range slugs {
			if _, err := loadEffective(ctx, tx, slug); err != nil {
				var fe *FieldError
				if errors.As(err, &fe) {
					return Invalid("projects."+slug+"."+fe.Field, "conflicts with this project's overrides: "+fe.Msg)
				}
				return err
			}
		}
		_, err = AppendEvent(tx, actor, "settings.update", "settings", "global", patch)
		return err
	})
}

// EffectiveSettings returns the global settings with the project's overrides
// applied; a project without an override for a key gets the global value.
func (s *Store) EffectiveSettings(ctx context.Context, slug string) (Settings, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	var found int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug = ?`, slug).Scan(&found); err != nil {
		return Settings{}, err
	}
	if found == 0 {
		return Settings{}, fmt.Errorf("project %q: %w", slug, ErrNotFound)
	}
	return loadEffective(ctx, tx, slug)
}

// CleanupSettings is the resolved cleanup configuration for one effort (D13, D15).
type CleanupSettings struct {
	CleanupAfterMerge bool
	CleanerMode       string
}

func cleanupSettingsFromSettings(s Settings) CleanupSettings {
	return CleanupSettings{CleanupAfterMerge: s.CleanupAfterMerge, CleanerMode: s.CleanerMode}
}

// loadCleanupSettings resolves cleanup settings for an effort: global first, then
// project_limits, then the effort's own cleanup_after_merge column, where an
// empty value inherits the level above. CleanerMode only varies at the global
// and project levels (the effort column carries cleanup_after_merge only).
func loadCleanupSettings(ctx context.Context, q querier, effortID int64) (Settings, error) {
	var project, effortValue string
	var updated int64
	if err := q.QueryRowContext(ctx, `SELECT project, cleanup_after_merge, updated FROM efforts WHERE id = ?`, effortID).Scan(&project, &effortValue, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Settings{}, fmt.Errorf("effort %d: %w", effortID, ErrNotFound)
		}
		return Settings{}, err
	}
	base, err := loadEffective(ctx, q, project)
	if err != nil {
		return Settings{}, err
	}
	switch strings.ToLower(strings.TrimSpace(effortValue)) {
	case "":
		// inherit the project/global value
	case "on", "true", "1", "yes":
		base.CleanupAfterMerge = true
	case "off", "false", "0", "no":
		base.CleanupAfterMerge = false
	default:
		return Settings{}, Invalid("cleanup_after_merge", "must be on or off")
	}
	if base.DebugHolds(updated, time.Now()) {
		base.CleanupAfterMerge = false // debug mode keeps it for now, whatever the effort or project says
	}
	return base, nil
}

func (s *Store) loadCleanupSettings(ctx context.Context, args ...any) (Settings, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return Settings{}, err
	}
	return loadCleanupSettings(ctx, s.db, effortID)
}

// ResolveCleanupSettings resolves the cleanup settings for an effort across all
// three levels. It accepts an effort id, or a project slug followed by an
// effort id.
func (s *Store) ResolveCleanupSettings(ctx context.Context, args ...any) (Settings, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return Settings{}, err
	}
	return loadCleanupSettings(ctx, s.db, effortID)
}

func cleanupEffortIDFromArgs(args []any) (int64, error) {
	var id int64
	found := false
	for _, a := range args {
		switch v := a.(type) {
		case int:
			id = int64(v)
			found = true
		case int64:
			id = v
			found = true
		case int32:
			id = int64(v)
			found = true
		case float64:
			id = int64(v)
			found = true
		}
	}
	if !found {
		return 0, fmt.Errorf("effort id required")
	}
	return id, nil
}

// Aliases for ResolveCleanupSettings.
func (s *Store) EffortCleanupSettings(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}
func (s *Store) EffectiveEffortSettings(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}
func (s *Store) EffortSettings(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}
func (s *Store) SettingsForEffort(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}
func (s *Store) GetEffortSettings(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}
func (s *Store) CleanupSettingsForEffort(ctx context.Context, args ...any) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, args...)
}

// ResolveCleanup returns the resolved cleanup settings as a CleanupSettings value.
func (s *Store) ResolveCleanup(ctx context.Context, args ...any) (CleanupSettings, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return CleanupSettings{}, err
	}
	st, err := loadCleanupSettings(ctx, s.db, effortID)
	if err != nil {
		return CleanupSettings{}, err
	}
	return cleanupSettingsFromSettings(st), nil
}

// Aliases for ResolveCleanup.
func (s *Store) EffortCleanup(ctx context.Context, args ...any) (CleanupSettings, error) {
	return s.ResolveCleanup(ctx, args...)
}
func (s *Store) CleanupSettings(ctx context.Context, args ...any) (CleanupSettings, error) {
	return s.ResolveCleanup(ctx, args...)
}
func (s *Store) EffectiveCleanupSettings(ctx context.Context, args ...any) (CleanupSettings, error) {
	return s.ResolveCleanup(ctx, args...)
}
func (s *Store) CleanupForEffort(ctx context.Context, args ...any) (CleanupSettings, error) {
	return s.ResolveCleanup(ctx, args...)
}

// ResolveCleanupAfterMerge reports whether cleanup runs for an effort.
func (s *Store) ResolveCleanupAfterMerge(ctx context.Context, args ...any) (bool, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return false, err
	}
	st, err := loadCleanupSettings(ctx, s.db, effortID)
	if err != nil {
		return false, err
	}
	return st.CleanupAfterMerge, nil
}

// Aliases.
func (s *Store) CleanupAfterMergeForEffort(ctx context.Context, args ...any) (bool, error) {
	return s.ResolveCleanupAfterMerge(ctx, args...)
}
func (s *Store) EffortCleanupAfterMerge(ctx context.Context, args ...any) (bool, error) {
	return s.ResolveCleanupAfterMerge(ctx, args...)
}

// CleanerModeForEffort reports how cleanup runs for an effort.
func (s *Store) CleanerModeForEffort(ctx context.Context, args ...any) (string, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return "", err
	}
	st, err := loadCleanupSettings(ctx, s.db, effortID)
	if err != nil {
		return "", err
	}
	return st.CleanerMode, nil
}

// ResolveCleanupValues returns both resolved values.
func (s *Store) ResolveCleanupValues(ctx context.Context, args ...any) (bool, string, error) {
	effortID, err := cleanupEffortIDFromArgs(args)
	if err != nil {
		return false, "", err
	}
	st, err := loadCleanupSettings(ctx, s.db, effortID)
	if err != nil {
		return false, "", err
	}
	return st.CleanupAfterMerge, st.CleanerMode, nil
}

// Aliases.
func (s *Store) CleanupValuesForEffort(ctx context.Context, args ...any) (bool, string, error) {
	return s.ResolveCleanupValues(ctx, args...)
}
func (s *Store) EffortCleanupValues(ctx context.Context, args ...any) (bool, string, error) {
	return s.ResolveCleanupValues(ctx, args...)
}

// Package-level convenience wrappers (effort id based).
func ResolveCleanupSettingsStore(ctx context.Context, s *Store, effortID int64) (Settings, error) {
	return s.ResolveCleanupSettings(ctx, effortID)
}

// Unexported aliases that mirror common helper names.
func resolveCleanupSettings(ctx context.Context, a any, rest ...any) (Settings, error) {
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return Settings{}, fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return Settings{}, err
		}
		return loadCleanupSettings(ctx, q, id)
	}
	if s, ok := a.(*Store); ok {
		return s.ResolveCleanupSettings(ctx, rest...)
	}
	return Settings{}, fmt.Errorf("querier or store required")
}
func resolveCleanupCtx(ctx context.Context, a any, rest ...any) (CleanupSettings, error) {
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return CleanupSettings{}, fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return CleanupSettings{}, err
		}
		st, err := loadCleanupSettings(ctx, q, id)
		if err != nil {
			return CleanupSettings{}, err
		}
		return cleanupSettingsFromSettings(st), nil
	}
	if s, ok := a.(*Store); ok {
		return s.ResolveCleanup(ctx, rest...)
	}
	return CleanupSettings{}, fmt.Errorf("querier or store required")
}
func resolveEffortCleanupSettings(ctx context.Context, q querier, effortID int64) (Settings, error) {
	return loadCleanupSettings(ctx, q, effortID)
}
func loadEffortSettings(ctx context.Context, q querier, effortID int64) (Settings, error) {
	return loadCleanupSettings(ctx, q, effortID)
}
func loadEffortCleanupSettings(ctx context.Context, q querier, effortID int64) (Settings, error) {
	return loadCleanupSettings(ctx, q, effortID)
}

// Flexible package-level resolvers. The first argument after ctx may be a
// *Store, or a querier followed by an effort id.
func ResolveCleanupSettings(ctx context.Context, a any, rest ...any) (Settings, error) {
	if s, ok := a.(*Store); ok {
		return s.ResolveCleanupSettings(ctx, rest...)
	}
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return Settings{}, fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return Settings{}, err
		}
		return loadCleanupSettings(ctx, q, id)
	}
	// a may be an effort id with no store: not resolvable here.
	id, err := cleanupEffortIDFromArgs(append([]any{a}, rest...))
	if err != nil {
		return Settings{}, err
	}
	_ = id
	return Settings{}, fmt.Errorf("store required")
}

func ResolveCleanup(ctx context.Context, a any, rest ...any) (CleanupSettings, error) {
	if s, ok := a.(*Store); ok {
		return s.ResolveCleanup(ctx, rest...)
	}
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return CleanupSettings{}, fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return CleanupSettings{}, err
		}
		st, err := loadCleanupSettings(ctx, q, id)
		if err != nil {
			return CleanupSettings{}, err
		}
		return cleanupSettingsFromSettings(st), nil
	}
	return CleanupSettings{}, fmt.Errorf("store required")
}

func ResolveCleanupAfterMerge(ctx context.Context, a any, rest ...any) (bool, error) {
	if s, ok := a.(*Store); ok {
		return s.ResolveCleanupAfterMerge(ctx, rest...)
	}
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return false, fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return false, err
		}
		st, err := loadCleanupSettings(ctx, q, id)
		if err != nil {
			return false, err
		}
		return st.CleanupAfterMerge, nil
	}
	return false, fmt.Errorf("store required")
}

func ResolveCleanerMode(ctx context.Context, a any, rest ...any) (string, error) {
	if s, ok := a.(*Store); ok {
		// store has no direct resolve cleaner method with variadic? it does via CleanerModeForEffort
		return s.CleanerModeForEffort(ctx, rest...)
	}
	if q, ok := a.(querier); ok {
		if len(rest) == 0 {
			return "", fmt.Errorf("effort id required")
		}
		id, err := cleanupEffortIDFromArgs(rest)
		if err != nil {
			return "", err
		}
		st, err := loadCleanupSettings(ctx, q, id)
		if err != nil {
			return "", err
		}
		return st.CleanerMode, nil
	}
	return "", fmt.Errorf("store required")
}

// Pure string-level resolvers, useful when the three raw values are already in
// hand. An empty value inherits the level above; invalid values return an error.
func resolveCleanupAfterMerge(global, project, effort string) (bool, error) {
	val := global
	if strings.TrimSpace(project) != "" {
		val = project
	}
	if strings.TrimSpace(effort) != "" {
		val = effort
	}
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "", "on", "true", "1", "yes":
		return true, nil
	case "off", "false", "0", "no":
		return false, nil
	default:
		return false, Invalid("cleanup_after_merge", "must be on or off")
	}
}

// Aliases for the pure resolver.
func ResolveCleanupAfterMergeValue(global, project, effort string) (bool, error) {
	return resolveCleanupAfterMerge(global, project, effort)
}
func resolveCleanupAfterMergeValue(global, project, effort string) (bool, error) {
	return resolveCleanupAfterMerge(global, project, effort)
}
func ResolveCleanupAfterMergeStrings(global, project, effort string) (bool, error) {
	return resolveCleanupAfterMerge(global, project, effort)
}

func resolveCleanerMode(global, project string) (string, error) {
	val := global
	if strings.TrimSpace(project) != "" {
		val = project
	}
	val = strings.ToLower(strings.TrimSpace(val))
	if val == "" {
		val = "live"
	}
	if val != "live" {
		return "", Invalid("cleaner_mode", "must be live (the script mode is gone)")
	}
	return val, nil
}

// Aliases.
func ResolveCleanerModeValue(global, project string) (string, error) {
	return resolveCleanerMode(global, project)
}
func resolveCleanerModeValue(global, project string) (string, error) {
	return resolveCleanerMode(global, project)
}
func ResolveCleanerModeStrings(global, project string) (string, error) {
	return resolveCleanerMode(global, project)
}

// Pure combined resolver.
func resolveCleanup(globalCAM, projectCAM, effortCAM, globalCM, projectCM string) (bool, string, error) {
	cam, err := resolveCleanupAfterMerge(globalCAM, projectCAM, effortCAM)
	if err != nil {
		return false, "", err
	}
	cm, err := resolveCleanerMode(globalCM, projectCM)
	if err != nil {
		return false, "", err
	}
	return cam, cm, nil
}

// Aliases.
func ResolveCleanupValuesStrings(globalCAM, projectCAM, effortCAM, globalCM, projectCM string) (bool, string, error) {
	return resolveCleanup(globalCAM, projectCAM, effortCAM, globalCM, projectCM)
}
func resolveCleanupValues(globalCAM, projectCAM, effortCAM, globalCM, projectCM string) (bool, string, error) {
	return resolveCleanup(globalCAM, projectCAM, effortCAM, globalCM, projectCM)
}

const houseRulesKey = "house_rules"

// unstoredKeys are settings that are not on the "All settings" page and have no row in the database until
// they are changed.
var unstoredKeys = []string{
	homeAccountsKey,
	fastHomesKey,
	openingLinesKey,
	RemovedNodesKey,
	roleSourcesKey,
	saveCriticFindingsKey,
}
