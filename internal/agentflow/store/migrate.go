package store

import (
	"database/sql"
	"fmt"
)

// migration is one numbered schema step. Versions are positive, strictly
// increasing and never renumbered once released.
type migration struct {
	version int
	sql     string
}

// migrations is the append-only schema history. Numbering is owned per story:
//
//	1  B1  events (audit log)
//	2  B2  settings, backends, backend_models, role_candidates, projects, project_limits
//	3  B3  efforts, documents, approvals, queues, tasks, task_deps, attempts, stages, ...
//	4  C8  backend_cooldown setting
//	5  F1  backend_models.max_concurrent
//	6  F2  stages.role gains 'cleanup' (table rebuild); projects.cleanup_enabled
//	7  F3  stages.tokens; efforts.budget_tokens, efforts.budget_seconds
//	8  F4  project_plugins
//	9  P2  backends.api_key, browse_roots setting
//	10 P3  backend_models.context_tokens, projects.definition_of_done_json, frd_parts
//	11     backends.api_type may be 'opencode' (opencode's own built-in provider)
//	26     backends.api_type may be 'grok' (the Grok CLI)
//	27     backends.api_type may be 'codex' (the Codex CLI)
//	34 AF-6 projects.toolchains_json, projects.feedback_env_json, projects.verify_in_copy
//	35 AF-11 backends.api_type may be 'botchat_seat' or 'freebuff_seat'; seat and notify settings
//	36 AF-12 projects.sandbox, docker_image, docker_network, docker_mounts_json, docker_selinux
//	37 AF-6b tasks.toolchains_json, stages.relaxations_json
//	38 AF-10 service_hold
//	39 AF-13 role_candidates.role may be 'resolver'; stuck_threshold default 3 -> 2
//	40 AF-13 resolver_mode setting (off | advise | auto), default advise
//	41 AF-14 reviews (a branch checked by verify and one independent reviewer)
//	42 AF-14 projects.worker_env_json (environment for worker stages)
//	43 AF-14b backends.cli_path, backends.api_type may be 'kilo' (opencode fork)
//	46 AF-18 merger role (role_candidates and stages), merger_timeout setting
//	47 AF-15b stage-home pruning and disk-watchdog settings
//	48 AF-19 coordinator role (role_candidates and stages), coordinator settings
//	49 AF-20 backends.metered, daily_token_cap, monthly_token_cap
//	50 AF-19b coordinator_runbook and coordinator_actions_per_run settings
//	57 AF-26 tasks.risk, tasks.risk_reason
//	58 AF-26 auto_risk, risky_paths, risky_words settings
//	59 AF-26 risky_review_panel setting
//
// Later stories append the next integer; they never edit an earlier entry.
var migrations = []migration{
	{1, migration1SQL},
	{2, migration2SQL},
	{3, migration3SQL},
	{4, migration4SQL},
	{5, migration5SQL},
	{6, migration6SQL},
	{7, migration7SQL},
	{8, migration8SQL},
	{9, migration9SQL},
	{10, migration10SQL},
	{11, migration11SQL},
	{12, migration12SQL},
	{13, migration13SQL},
	{14, migration14SQL},
	{15, migration15SQL},
	{16, migration16SQL},
	{17, migration17SQL},
	{18, migration18SQL},
	{19, migration19SQL},
	{20, migration20SQL},
	{21, migration21SQL},
	{22, migration22SQL},
	{23, migration23SQL},
	{24, migration24SQL},
	{25, migration25SQL},
	{26, migration26SQL},
	{27, migration27SQL},
	{28, migration28SQL},
	{29, migration29SQL},
	{30, migration30SQL},
	{31, migration31SQL},
	{32, migration32SQL},
	{33, migration33SQL},
	{34, migration34SQL},
	{35, migration35SQL},
	{36, migration36SQL},
	{37, migration37SQL},
	{38, migration38SQL},
	{39, migration39SQL},
	{40, migration40SQL},
	{41, migration41SQL},
	{42, migration42SQL},
	{43, migration43SQL},
	{44, migration44SQL},
	{45, migration45SQL},
	{46, migration46SQL},
	{47, migration47SQL},
	{48, migration48SQL},
	{49, migration49SQL},
	{50, migration50SQL},
	{51, migration51SQL},
	{52, migration52SQL},
	{53, migration53SQL},
	{54, migration54SQL},
	{55, migration55SQL},
	{56, migration56SQL},
	{57, migration57SQL},
	{58, migration58SQL},
	{59, migration59SQL},
	{60, migration60SQL},
	{61, migration61SQL},
	{62, migration62SQL},
	{63, migration57PeerVisibilitySQL},
	{64, `DROP TABLE IF EXISTS delegations;` + transferSchema()}, // retires the AF-25 table of migration 60: the native transfer design replaces it
	{65, peerResultsSQL},
	{66, `ALTER TABLE projects ADD COLUMN release_branch TEXT NOT NULL DEFAULT '';`},
	{67, migration67SQL},
	{68, `ALTER TABLE projects ADD COLUMN allow_same_family_review INTEGER NOT NULL DEFAULT 0 CHECK (allow_same_family_review IN (0, 1));`},
	{69, `ALTER TABLE projects ADD COLUMN publish_remote TEXT NOT NULL DEFAULT ''; ALTER TABLE projects ADD COLUMN keep_merged_branches INTEGER NOT NULL DEFAULT 0 CHECK (keep_merged_branches IN (0, 1));`},
	{70, `ALTER TABLE projects ADD COLUMN unsandboxed INTEGER NOT NULL DEFAULT 0 CHECK (unsandboxed IN (0, 1));`},
	{71, `INSERT OR IGNORE INTO settings (key, value) VALUES ('cleanup_after_merge', 'on'); INSERT OR IGNORE INTO settings (key, value) VALUES ('cleaner_mode', 'script'); ALTER TABLE efforts ADD COLUMN cleanup_after_merge TEXT NOT NULL DEFAULT '';`},
	{72, migration72SQL},
	{73, migration73SQL},
	{74, migration74SQL},
	{75, migration75SQL},
	// The script cleaner is gone: cleanup runs in process, so a stored 'script' becomes 'live'.
	{76, `UPDATE settings SET value = 'live' WHERE key = 'cleaner_mode' AND value <> 'live';`},
	{77, migration77SQL},
	{78, migration78SQL},
	{79, migration79SQL},
	{80, migration80SQL},
	{81, migration81SQL},
	{82, migration82SQL},
	{83, migration83SQL},
	{84, "INSERT OR IGNORE INTO settings (key, value) VALUES ('lint_mode', 'warn');"},
	{85, migration85SQL},
	{86, migration86SQL},
	{87, migration87SQL},
	{88, migration88SQL},
	{89, migration89SQL},
	{90, migration90SQL},
	{91, migration91SQL},
	{92, migration92SQL},
	{93, migration93SQL},
	{94, migration94SQL},
	{95, migration95SQL},
	{96, migration96SQL},
	{97, migration97SQL},
	{98, migration98SQL},
	{99, migration99SQL},
	{100, migration100SQL},
	{101, migration101SQL},
	{102, migration102SQL},
	{103, migration103SQL},
	{104, migration104SQL},
	{105, migration105SQL},
	// The owner's code rules are binding (S2): work that breaks one goes back.
	{106, "UPDATE settings SET value = 'enforce' WHERE key = 'lint_mode' AND value = 'warn';"},
}

// migrate applies every migration in migs newer than the stored version, each
// with its schema_version bump in a single transaction. A database whose
// version exceeds the newest migration is refused with ErrSchemaTooNew before
// anything is changed.
func migrate(db *sql.DB, migs []migration) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}
	var current int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&current); err != nil {
		return fmt.Errorf("read schema_version: %w", err)
	}
	latest := 0
	if len(migs) > 0 {
		latest = migs[len(migs)-1].version
	}
	if current > latest {
		return fmt.Errorf("%w: database is at version %d, this build knows up to %d", ErrSchemaTooNew, current, latest)
	}
	for _, m := range migs {
		if m.version <= current {
			continue
		}
		if err := applyMigrationTx(db, m); err != nil {
			return err
		}
	}
	return nil
}

// runMigrationSQL runs a migration's SQL, unless what it adds is there already.
func runMigrationSQL(tx *sql.Tx, m migration) error {
	if query := alreadyThere[m.version]; query != "" {
		var there int
		if err := tx.QueryRow(query).Scan(&there); err != nil || there > 0 {
			return err
		}
	}
	_, err := tx.Exec(m.sql)
	return err
}

// applyMigrationTx runs one migration's SQL and its version bump in one
// transaction, so a failure leaves the schema and version unchanged.
func applyMigrationTx(db *sql.DB, m migration) error {
	if rebuildsTables[m.version] {
		// The pool holds one connection, so the pragma and the transaction
		// below share it.
		if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		defer db.Exec(`PRAGMA foreign_keys = ON`)
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	if err := runMigrationSQL(tx, m); err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	if rebuildsTables[m.version] {
		var bad int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil || bad > 0 {
			tx.Rollback()
			return fmt.Errorf("migration %d: foreign key check failed (%d violations): %v", m.version, bad, err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO schema_version (version) VALUES (?)`, m.version); err != nil {
		tx.Rollback()
		return fmt.Errorf("record migration %d: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	return nil
}

// migration45SQL (AF-17) adds self-driving settings keys.
const migration45SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_allow_files', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_budget', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_retry', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_approve', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_replan', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('budget_raise_percent', '50');
INSERT OR IGNORE INTO settings (key, value) VALUES ('budget_raise_cap', '3');
`

// migration52SQL (AF-22) seeds the rulings oracle defaults: the default rulings
// file path (relative to the repo) and an empty area map (path prefix -> area
// tag). Empty rulings_file means the oracle is off for that project.
const migration52SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file', 'docs/rulings/RULINGS.md');
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file_area_map', '{}');
`

// migration46SQL (AF-18) adds the merger role: the agent that resolves a merge
// too hairy for the deterministic merge. It has its own candidate list and
// timeout, and stages may carry the role.
const migration46SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, role, position, backend, model FROM role_candidates;
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup', 'merger')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0 CHECK (tokens >= 0),
  relaxations_json TEXT NOT NULL DEFAULT '',
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new (id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json)
  SELECT id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
INSERT OR IGNORE INTO settings (key, value) VALUES ('merger_timeout', '30m0s');
`

// migration47SQL (AF-15b) adds stage-home pruning and disk-watchdog settings.
const migration47SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('stage_home_keep_days', '1');
INSERT OR IGNORE INTO settings (key, value) VALUES ('min_free_space_gb', '20');
`

// migration49SQL (AF-20) marks a backend whose tokens cost money and caps what
// it may spend per UTC day and per UTC month. 0 means no cap; metered is off by
// default so an existing backend keeps behaving exactly as it did.
const migration49SQL = `
ALTER TABLE backends ADD COLUMN metered INTEGER NOT NULL DEFAULT 0 CHECK (metered IN (0, 1));
ALTER TABLE backends ADD COLUMN daily_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (daily_token_cap >= 0);
ALTER TABLE backends ADD COLUMN monthly_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (monthly_token_cap >= 0);
`

// migration48SQL (AF-19) adds the coordinator role: an agent that runs the
// coordination self-check on a schedule. It has its own candidate list and
// timeout, and stages may carry the role.
const migration48SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger', 'coordinator')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, role, position, backend, model FROM role_candidates;
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup', 'merger', 'coordinator')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0 CHECK (tokens >= 0),
  relaxations_json TEXT NOT NULL DEFAULT '',
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new (id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json)
  SELECT id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_check_minutes', '60');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_runs_per_day', '24');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_timeout', '30m0s');
`

// migration50SQL (AF-19b) adds the coordinator run's two knobs: the runbook file
// its prompt points at, and how many of a run's declared actions the engine may
// apply.
const migration50SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_runbook', '~/work/coordinator/BEAM-COORD.md');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_actions_per_run', '20');
`

// migration53SQL (AF-21) adds the seat task backlog.
const migration53SQL = `
CREATE TABLE seat_tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL,
  objective TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  exclusions TEXT NOT NULL DEFAULT '',
  eligible_seats TEXT NOT NULL DEFAULT '[]',
  eligible_kinds TEXT NOT NULL DEFAULT '[]',
  priority INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'fed', 'done')),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
`

// migration54SQL (AF-21) adds cutover/comparison settings for the coordinator module.
const migration54SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_live', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_compare', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_rollback', 'on');
`

// migration57SQL (AF-26) adds tasks.risk and tasks.risk_reason. A task is
// normal unless a caller marks it risky; nothing derives the value.
const migration57SQL = `
ALTER TABLE tasks ADD COLUMN risk TEXT NOT NULL DEFAULT 'normal' CHECK (risk IN ('normal', 'risky'));
ALTER TABLE tasks ADD COLUMN risk_reason TEXT NOT NULL DEFAULT '';
`

// migration58SQL (AF-26) seeds the auto-risk settings: the switch and the paths
// and words that make a task risky on its own. The same defaults are in
// DefaultRiskyPaths and DefaultRiskyWords, for a database without the keys.
const migration58SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_risk', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_paths', 'internal/agentflow/store/migrate.go, migrations/, internal/platform/auth/, internal/platform/config/, deploy/');
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_words', 'migration, promote, auth, key, credential');
`

// migration59SQL (AF-26) seeds the risky review panel: how many distinct
// reviewer families must each pass a risky task before it merges.
const migration59SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_review_panel', '2');
`

// migration55SQL (AF-24) adds peer pairing: a paired peer node and one-time
// pairing codes. Outbound keys live only in 0600 files. Inbound hashes live in
// peer_inbound (agentflow validates them itself) and are mirrored into
// auth.api_keys as "peer:<name>" so the platform gate accepts a peer key.
const migration55SQL = `
CREATE TABLE peers (
  name TEXT PRIMARY KEY,
  base_url TEXT NOT NULL,
  host_header TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  protocol INTEGER NOT NULL DEFAULT 1,
  remote_build TEXT NOT NULL DEFAULT '',
  paired_at INTEGER NOT NULL,
  last_seen INTEGER NOT NULL DEFAULT 0,
  last_ok INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  insecure_skip_verify INTEGER NOT NULL DEFAULT 0 CHECK (insecure_skip_verify IN (0, 1)),
  delegable_json TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE peer_pairing_codes (
  code_hash TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  expires INTEGER NOT NULL,
  used INTEGER NOT NULL DEFAULT 0 CHECK (used IN (0, 1)),
  created INTEGER NOT NULL
);
CREATE TABLE peer_inbound (
  peer_name TEXT PRIMARY KEY,
  key_hash TEXT NOT NULL
);
INSERT OR IGNORE INTO settings (key, value) VALUES ('peers_enabled', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('node_name', '');
INSERT OR IGNORE INTO settings (key, value) VALUES ('peer_poll_seconds', '60');
`

// migration56SQL (AF-21) records who a seat task was fed to, and the switch
// that turns native queue rendering and feeding on. Default false: coord/feed.go
// keeps writing queue files until the owner sets seat_feed_native to true.
const migration56SQL = `
ALTER TABLE seat_tasks ADD COLUMN fed_to TEXT NOT NULL DEFAULT '';
ALTER TABLE seat_tasks ADD COLUMN fed_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE seat_tasks ADD COLUMN done_at INTEGER NOT NULL DEFAULT 0;
INSERT OR IGNORE INTO settings (key, value) VALUES ('seat_feed_native', 'false');
`

// migration62SQL (AF-27b) adds the API read deadline and slow-request log
// thresholds: a GET handler that runs past the first answers 503, and every
// request past the second is logged once.
const migration62SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('api_read_timeout_ms', '5000');
INSERT OR IGNORE INTO settings (key, value) VALUES ('api_slow_log_ms', '2000');
`

// migration60SQL (AF-25 rework) adds delegation tracking and load-gate
// settings.
const migration60SQL = `
CREATE TABLE delegations (
  id TEXT PRIMARY KEY,
  peer TEXT NOT NULL,
  project TEXT NOT NULL,
  effort INTEGER NOT NULL,
  task_keys TEXT NOT NULL DEFAULT '[]',
  reason TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  remote_effort INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE INDEX idx_delegations_peer ON delegations(peer);
INSERT OR IGNORE INTO settings (key, value) VALUES ('load_cap_tenths', '15');
INSERT OR IGNORE INTO settings (key, value) VALUES ('min_free_mem_gb', '2');
INSERT OR IGNORE INTO settings (key, value) VALUES ('delegation_timeout_minutes', '30');
INSERT OR IGNORE INTO settings (key, value) VALUES ('account_group', '');
`

// migration61SQL (AF-25 rework) records the direction and remote identity of a
// delegation on both nodes, and marks a shadow effort with the node it was
// delegated from.
const migration61SQL = `
ALTER TABLE delegations ADD COLUMN direction TEXT NOT NULL DEFAULT 'out';
ALTER TABLE delegations ADD COLUMN source_effort INTEGER NOT NULL DEFAULT 0;
ALTER TABLE delegations ADD COLUMN last_contact INTEGER NOT NULL DEFAULT 0;
ALTER TABLE delegations ADD COLUMN detail TEXT NOT NULL DEFAULT '';
ALTER TABLE delegations ADD COLUMN base_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE efforts ADD COLUMN delegated_from TEXT NOT NULL DEFAULT '';
`

// migration67SQL (QA2) scopes stage invalidation to the stage's effective
// inputs. Legacy rows keep an empty input_hash and the queue-hash rule; new
// attempt stages record the task, dependency, policy, worktree and reviewer
// inputs they actually depend on.
const migration67SQL = `
ALTER TABLE stages ADD COLUMN input_hash TEXT NOT NULL DEFAULT '';
`

// migration72SQL (FR-9) links an effort to its tracker issue and queues a
// single comment for an unreachable tracker, so the summary survives.
const migration72SQL = `
ALTER TABLE efforts ADD COLUMN issue TEXT NOT NULL DEFAULT '';
CREATE TABLE tracker_outbox (
  effort INTEGER NOT NULL,
  issue TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  attempts INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_tracker_outbox_state ON tracker_outbox(state);
`

// migration73SQL adds the monthly effort rollup. DeleteEffortRows adds an
// effort's counts to its row in the same transaction that deletes the effort,
// so a cleaned effort is counted once. The table starts empty on purpose:
// efforts that still have rows are read live, and backfilling them here would
// count them twice when they are cleaned later.
const migration73SQL = `
CREATE TABLE effort_rollups (
  month TEXT NOT NULL,
  month_int INTEGER NOT NULL DEFAULT 0,
  project TEXT NOT NULL,
  efforts INTEGER NOT NULL DEFAULT 0,
  tasks INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0,
  cost REAL NOT NULL DEFAULT 0,
  seconds INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_effort_rollups_month_project ON effort_rollups(month, project);
`

// migration74SQL (FR-6) stores the reason a task is in the needs-repair state
// (D9). It stays on the task until the owner resets the task or a later retry
// clean succeeds.
const migration74SQL = `
ALTER TABLE tasks ADD COLUMN needs_repair_reason TEXT NOT NULL DEFAULT '';
`

// migration75SQL adds the per-effort auto_start flag (FR5): whether a ready
// effort is auto-started from the backlog. Off by default.
const migration75SQL = `
ALTER TABLE efforts ADD COLUMN auto_start INTEGER NOT NULL DEFAULT 0;
`

// migration77SQL (families) creates the families table, adds the family label
// to backend_models, and seeds the families the name table already knows.
const migration77SQL = `
CREATE TABLE IF NOT EXISTS families (
  name TEXT PRIMARY KEY,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
ALTER TABLE backend_models ADD COLUMN family TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('qwen', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('mistral', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('gpt-oss', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('openai', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('llama', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('deepseek', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('gemma', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('phi', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('kimi', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('claude', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('glm', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('minimax', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('granite', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('cohere', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('nemotron', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
`

// migration80SQL creates the seats table (seat records).
const migration80SQL = `
CREATE TABLE seats (
  callsign TEXT PRIMARY KEY,
  node TEXT NOT NULL DEFAULT 'local',
  provider TEXT NOT NULL,
  command_json TEXT NOT NULL DEFAULT '[]',
  workdir TEXT NOT NULL,
  backend TEXT NOT NULL,
  profile TEXT NOT NULL,
  session TEXT NOT NULL,
  desired_state TEXT NOT NULL CHECK (desired_state IN ('running','stopped')),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
`

// migration81SQL adds the tasks.reference column: the path and name of the
// nearest existing code that does a similar job, filled by the compiler for
// tasks that add UI or API code (D7).
const migration81SQL = `
ALTER TABLE tasks ADD COLUMN reference TEXT NOT NULL DEFAULT '';
`

// migration82SQL (AF-??) creates the seat_rest table: a seat (backend/model)
// that is resting is given no new stage until Until. Strike counts the failures
// in a row, and each one lengthens the rest.
const migration82SQL = `
CREATE TABLE seat_rest (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  until INTEGER NOT NULL,
  strike INTEGER NOT NULL DEFAULT 1,
  since INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (backend, model)
);
`

// migration83SQL removes the names migration 77 seeded: the prefix table is
// gone, so a family exists only when the owner added it. A seeded name that a
// model still references as an explicit label is kept.
const migration83SQL = `
DELETE FROM families WHERE name IN ('qwen','mistral','gpt-oss','openai','llama','deepseek','gemma','phi','kimi','claude','glm','minimax','granite','cohere','nemotron') AND NOT EXISTS (SELECT 1 FROM backend_models WHERE family = families.name);
`

// migration86SQL creates the jobs table: a-la-carte jobs an agent hands to a seat or runs as a
// deterministic check outside every effort. body holds the job's status as JSON.
const migration86SQL = `
CREATE TABLE jobs (
  id TEXT PRIMARY KEY,
  state TEXT NOT NULL,
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  body TEXT NOT NULL
);
`

// migration87SQL adds the optional account label on backends and the two job
// concurrency limits: jobs per account and jobs per node.
const migration87SQL = `
ALTER TABLE backends ADD COLUMN account TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_per_account_limit', '4');
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_node_limit', '4');
`

// migration88SQL seeds the per-node build (verify job) limit.
const migration88SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_build_limit', '2');
`

// migration89SQL stores effort clean summaries in SQLite (DBS1) instead of
// loose files under <data>/clean-summaries, and seeds the seat_in_use_rest
// setting (R3) with its 10-minute default.
const migration89SQL = `
CREATE TABLE effort_clean_summaries (
  effort INTEGER PRIMARY KEY,
  body TEXT NOT NULL,
  updated INTEGER NOT NULL
);
INSERT OR IGNORE INTO settings (key, value) VALUES ('seat_in_use_rest', '10m');
`
