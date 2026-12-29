package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// The nodes of a cluster share what the owner set up: a setting changed on one node counts on all of them (M2,
// M10). Only what a computer is stays its own: see ownSettings.

// RemovedNodesKey is the setting that keeps the names of the nodes taken out of the cluster.
const RemovedNodesKey = "removed_nodes"

func parseRemovedNodes(v string) (map[string]int64, error) {
	out := map[string]int64{}
	if v == "" {
		return out, nil
	}
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil, Invalid(RemovedNodesKey, "must be a JSON object of dates by node")
	}
	return out, nil
}

// sharedSettings are the same on every node.
var sharedSettings = []string{
	"max_attempts", "stuck_threshold", "max_infra_retries", "auto_retry", "review_panel", "review_repair_limit",
	"risky_review_panel", "auto_risk", "risky_paths", "risky_words", houseRulesKey, lintModeKey, "rulings_file",
	"rulings_file_area_map", "plan_max_rounds", "acceptance_rounds", "auto_replan", "worker_timeout", "review_timeout",
	"plan_timeout", "verify_timeout", "merger_timeout", "stall_minutes", "backend_cooldown", "seat_in_use_rest",
	"context_floor_tokens", newProjectBranchKey, "cleanup_after_merge", buildViewKey, "notify_url", "botchat_url",
	"botchat_mode", jobPerAccountLimitKey, homeAccountsKey, fastHomesKey, openingLinesKey, roleSourcesKey, RemovedNodesKey, saveCriticFindingsKey,
	"peer_poll_seconds", "node_silence", "home_grace", "home_release", "delegation_timeout_minutes",
	TuneFollowUps, TuneJudgments, TuneUsageCheck, TuneGroupFiles, TuneLinesAround, TuneLinesShown, TuneOtherClaims, TuneNoteCorrections,
	TuneCheckAgain, TuneReaderRun, TuneSeatTask, TuneGrokSeats,
	"coordinator_check_minutes", "coordinator_runs_per_day", "coordinator_timeout", "coordinator_actions_per_run",
	"peers_enabled", "opencode_path", "verify_slots", "min_running_efforts", TuneProcessors, TuneMemoryFree, TuneDiskBusy, TuneStepBack, TuneTakeChecks,
	copiesFolderKey, "min_free_space_gb", "stage_home_keep_days", logKeepDaysKey, stageHomePressureKey, debugModeKey, debugKeepDaysKey,
	"browse_roots", "api_read_timeout_ms", "api_slow_log_ms", jobNodeLimitKey, jobBuildLimitKey, "notify_macos",
	"notify_command", "botchat_key_file", "coordinator_runbook", "seat_feed_native",
	"account_group", "cleaner_mode", "coord_compare", "coord_live", "coord_rollback", "review_callsign",
}

// ownSettings are what a computer is: its name, its rank, its seats and the place where its terminals are. Everything else is
// shared (owner, 28 December 2026: "sync covers ALL settings").
var ownSettings = []string{"node_name", "node_rank", "seat_mux", "seat_profiles"}

// OwnSetting says whether a setting is about this computer only.
func OwnSetting(key string) bool { return slices.Contains(ownSettings, key) }

// RawSettings are the settings as they are stored. One that was never changed may be missing.
func (s *Store) RawSettings(ctx context.Context) (map[string]string, error) {
	return readKV(ctx, s.db, `SELECT key, value FROM settings`)
}

// SharedSettings are the settings that every node has alike, those never changed with their defaults.
func (s *Store) SharedSettings(ctx context.Context) (map[string]string, error) {
	stored, err := s.RawSettings(ctx)
	if err != nil {
		return nil, err
	}
	defaults := map[string]string{}
	for _, info := range SettingsList() {
		defaults[info.Key] = info.Default
	}
	out := map[string]string{}
	for _, key := range sharedSettings {
		value, ok := stored[key]
		if !ok {
			value = defaults[key]
		}
		out[key] = value
	}
	return out, s.shareRoles(ctx, out)
}

// shareRoles puts in every role that this node has given out. Its lists of backends and seats would mean nothing on
// another one.
func (s *Store) shareRoles(ctx context.Context, settings map[string]string) error {
	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
	if err := s.shareProjectRoles(snap, settings); err != nil {
		return err
	}
	given := snap.GivenSources("")
	if len(given) == 0 {
		return nil
	}
	raw, err := json.Marshal(given)
	settings[roleSourcesKey] = string(raw)
	return err
}

// SetSharedSettings takes over what another node has, and says whether that changed anything. A setting that this
// version does not know is left out.
func (s *Store) SetSharedSettings(ctx context.Context, actor string, theirs map[string]string) (bool, error) {
	mine, err := s.SharedSettings(ctx)
	if err != nil {
		return false, err
	}
	change := map[string]string{}
	for key, value := range mine {
		if their, sent := theirs[key]; sent && their != value {
			change[key] = their
		}
	}
	if len(change) == 0 {
		return false, nil
	}
	if roles, sent := change[projectRolesKey]; sent {
		delete(change, projectRolesKey)
		if err := s.useProjectRoles(ctx, actor, roles); err != nil || len(change) == 0 {
			return true, err
		}
	}
	return true, s.UpdateSettings(ctx, actor, change)
}

// SharedMark says when what the nodes share was last changed, and where. The newest counts on every node.
type SharedMark struct {
	Changed int64  `json:"changed"` // Unix ms; 0 for never
	By      string `json:"by"`
	// Print is a checksum of what this node had then. Another one now means that the owner has changed something.
	Print string `json:"-"`
}

// SharedMark is the zero mark on a node that never shared anything.
func (s *Store) SharedMark(ctx context.Context) (SharedMark, error) {
	var m SharedMark
	err := s.db.QueryRowContext(ctx, "SELECT changed,node,print FROM cluster_shared").Scan(&m.Changed, &m.By, &m.Print)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	return m, err
}

func (s *Store) SetSharedMark(ctx context.Context, m SharedMark) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO cluster_shared(one,changed,node,print) VALUES(1,?,?,?)
		ON CONFLICT(one) DO UPDATE SET changed=excluded.changed, node=excluded.node, print=excluded.print`, m.Changed, m.By, m.Print)
	return err
}
