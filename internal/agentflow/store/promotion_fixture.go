package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// fixtureSchemaDDL is the fixed version 56 schema. It is deliberately independent
// of the live migration list: reviewing a schema change must also update this
// fixture contract before a source with new fields can be exported.
const fixtureSchemaDDL = `
CREATE TABLE approvals (
  effort INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('frd', 'plan')),
  revision INTEGER NOT NULL,
  approved_by TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (effort, kind, revision),
  FOREIGN KEY (effort, kind, revision) REFERENCES documents(effort, kind, revision) ON DELETE CASCADE
);
CREATE TABLE attempts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  n INTEGER NOT NULL CHECK (n >= 1),
  kind TEXT NOT NULL CHECK (kind IN ('normal', 'repair')),
  worktree TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'passed', 'failed', 'blocked', 'policy_violation', 'abandoned')),
  fingerprint TEXT NOT NULL DEFAULT '',
  worker_model TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  UNIQUE (task, n)
);
CREATE TABLE backend_models (
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)), max_concurrent INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrent >= 0), context_tokens INTEGER NOT NULL DEFAULT 0 CHECK (context_tokens >= 0), tier INTEGER NOT NULL DEFAULT 0 CHECK (tier BETWEEN 0 AND 3), tools TEXT NOT NULL DEFAULT '' CHECK (tools IN ('', 'yes', 'no')), window_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_tokens >= 0), window_source TEXT NOT NULL DEFAULT '' CHECK (window_source IN ('', 'set', 'observed', 'host')), too_big INTEGER NOT NULL DEFAULT 0 CHECK (too_big IN (0, 1)),
  PRIMARY KEY (backend, model)
);
CREATE TABLE "backends" (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'kilo', 'grok', 'codex', 'claude', 'muse', 'agy', 'botchat_seat', 'freebuff_seat')),
  cli_path TEXT NOT NULL DEFAULT '',
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
, metered INTEGER NOT NULL DEFAULT 0 CHECK (metered IN (0, 1)), daily_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (daily_token_cap >= 0), monthly_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (monthly_token_cap >= 0));
CREATE TABLE baselines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  commit_sha TEXT NOT NULL,
  report_json TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE botchat_state (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE decision_inbox (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  ruling_id TEXT NOT NULL,
  proposed_by TEXT NOT NULL,
  proposed_text TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'rejected')),
  created INTEGER NOT NULL
);
CREATE TABLE documents (
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('frd', 'plan', 'review')),
  revision INTEGER NOT NULL CHECK (revision >= 1),
  json TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (effort, kind, revision)
);
CREATE TABLE "efforts" (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL REFERENCES projects(slug),
  title TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'planning', 'plan_ready', 'plan_approved', 'compiling', 'queue_draft', 'queue_approved', 'ready', 'running', 'paused', 'complete', 'abandoned')),
  run_state TEXT NOT NULL DEFAULT 'stopped' CHECK (run_state IN ('stopped', 'running', 'pausing', 'paused')),
  integration_branch TEXT NOT NULL DEFAULT '',
  base_commit TEXT NOT NULL DEFAULT '',
  yolo INTEGER NOT NULL DEFAULT 0 CHECK (yolo IN (0, 1)),
  deliberate INTEGER NOT NULL DEFAULT 0 CHECK (deliberate IN (0, 1)),
  budget_tokens INTEGER NOT NULL DEFAULT 0 CHECK (budget_tokens >= 0),
  budget_seconds INTEGER NOT NULL DEFAULT 0 CHECK (budget_seconds >= 0),
  priority INTEGER NOT NULL DEFAULT 0,
  start_condition TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE TABLE events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  subject_type TEXT NOT NULL,
  subject_id TEXT NOT NULL,
  detail_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE frd_parts (
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  n INTEGER NOT NULL CHECK (n >= 1),
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  json TEXT NOT NULL,
  tokens INTEGER NOT NULL DEFAULT 0,
  started_effort INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (effort, n)
);
CREATE TABLE infra_retries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  stage INTEGER REFERENCES stages(id) ON DELETE SET NULL,
  reason TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE model_checks (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  ok INTEGER NOT NULL CHECK (ok IN (0, 1)),
  class TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  millis INTEGER NOT NULL DEFAULT 0,
  checked INTEGER NOT NULL,
  PRIMARY KEY (backend, model)
);
CREATE TABLE model_hold (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  PRIMARY KEY (backend, model)
);
CREATE TABLE model_installs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  tier INTEGER NOT NULL DEFAULT 0 CHECK (tier BETWEEN 0 AND 3),
  state TEXT NOT NULL CHECK (state IN ('running', 'done', 'failed', 'cancelled')),
  status TEXT NOT NULL DEFAULT '',
  completed INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE model_rest (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  until INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  streak INTEGER NOT NULL DEFAULT 1,
  since INTEGER NOT NULL,
  PRIMARY KEY (backend, model)
);
CREATE TABLE overrides (
  task INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  actor TEXT NOT NULL,
  reason TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE peer_inbound (
  peer_name TEXT PRIMARY KEY,
  key_hash TEXT NOT NULL
);
CREATE TABLE peer_pairing_codes (
  code_hash TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  expires INTEGER NOT NULL,
  used INTEGER NOT NULL DEFAULT 0 CHECK (used IN (0, 1)),
  created INTEGER NOT NULL
);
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
CREATE TABLE progress_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  attempt INTEGER REFERENCES attempts(id) ON DELETE SET NULL,
  entry TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE project_limits (
  project TEXT NOT NULL REFERENCES projects(slug),
  key TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (project, key)
);
CREATE TABLE project_plugins (
  project TEXT NOT NULL REFERENCES projects(slug),
  name TEXT NOT NULL,
  version TEXT NOT NULL,
  PRIMARY KEY (project, name)
);
CREATE TABLE "projects" (
  slug TEXT PRIMARY KEY,
  repo_path TEXT NOT NULL,
  model_scope TEXT NOT NULL CHECK (model_scope IN ('local', 'any')),
  feedback_cmds_json TEXT NOT NULL DEFAULT '[]',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  definition_of_done_json TEXT NOT NULL DEFAULT '',
  cleanup_enabled INTEGER NOT NULL DEFAULT 0 CHECK (cleanup_enabled IN (0, 1))
, toolchains_json TEXT NOT NULL DEFAULT '[]', feedback_env_json TEXT NOT NULL DEFAULT '{}', verify_in_copy INTEGER NOT NULL DEFAULT 0 CHECK (verify_in_copy IN (0, 1)), sandbox TEXT NOT NULL DEFAULT 'host' CHECK (sandbox IN ('host', 'docker')), docker_image TEXT NOT NULL DEFAULT '', docker_network TEXT NOT NULL DEFAULT 'none' CHECK (docker_network IN ('none', 'provider', 'full')), docker_mounts_json TEXT NOT NULL DEFAULT '[]', docker_selinux INTEGER NOT NULL DEFAULT 0 CHECK (docker_selinux IN (0, 1)), worker_env_json TEXT NOT NULL DEFAULT '{}', base_branch TEXT NOT NULL DEFAULT '', max_running_efforts INTEGER NOT NULL DEFAULT 1 CHECK (max_running_efforts >= 1));
CREATE TABLE queues (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL UNIQUE REFERENCES efforts(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL CHECK (revision >= 1),
  hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'approved')),
  approved_by TEXT NOT NULL DEFAULT '',
  approved_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE reviewer_evals (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  layer TEXT NOT NULL,
  case_id TEXT NOT NULL,
  variant TEXT NOT NULL,
  run INTEGER NOT NULL,
  outcome TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  millis INTEGER NOT NULL DEFAULT 0,
  ran INTEGER NOT NULL,
  PRIMARY KEY (backend, model, layer, case_id, variant, run)
);
CREATE TABLE reviews (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL,
  repo_path TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL,
  base TEXT NOT NULL DEFAULT '',
  commit_sha TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  objective TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  exclusions TEXT NOT NULL DEFAULT '',
  author_model TEXT NOT NULL DEFAULT '',
  author_family TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed')),
  verify_json TEXT NOT NULL DEFAULT '',
  verdict TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'PASS', 'CHANGES-REQUESTED')),
  findings TEXT NOT NULL DEFAULT '',
  reviewer_backend TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  notify_room TEXT NOT NULL DEFAULT '',
  notify_prefix TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE "role_candidates" (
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
CREATE TABLE schema_version (version INTEGER PRIMARY KEY);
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
, fed_to TEXT NOT NULL DEFAULT '', fed_at INTEGER NOT NULL DEFAULT 0, done_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE service_hold (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  reason TEXT NOT NULL DEFAULT '',
  since INTEGER NOT NULL,
  paused TEXT NOT NULL DEFAULT '[]',
  restart INTEGER NOT NULL DEFAULT 0 CHECK (restart IN (0, 1))
);
CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE "stages" (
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
CREATE TABLE strike_resets (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  role TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (backend, model, role)
);
CREATE TABLE task_deps (
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  depends_on INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  PRIMARY KEY (task, depends_on),
  CHECK (task <> depends_on)
);
CREATE TABLE task_resets (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  after_attempt_id INTEGER NOT NULL,
  after_infra_id INTEGER NOT NULL,
  clean INTEGER NOT NULL DEFAULT 0 CHECK (clean IN (0, 1)),
  actor TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  queue INTEGER NOT NULL REFERENCES queues(id) ON DELETE CASCADE,
  task_key TEXT NOT NULL,
  phase TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  prompt TEXT NOT NULL,
  acceptance_json TEXT NOT NULL,
  files_touched_json TEXT NOT NULL,
  waiting_reason TEXT NOT NULL DEFAULT '', toolchains_json TEXT NOT NULL DEFAULT '',
  UNIQUE (queue, task_key)
);
CREATE UNIQUE INDEX idx_attempts_one_open ON attempts(task) WHERE outcome = '';
CREATE INDEX idx_baselines_effort ON baselines(effort);
CREATE INDEX idx_decision_inbox_pending ON decision_inbox(status) WHERE status = 'pending';
CREATE UNIQUE INDEX idx_efforts_one_active ON efforts(project) WHERE status NOT IN ('complete', 'abandoned');
CREATE INDEX idx_events_subject ON events(subject_type, subject_id, id);
CREATE INDEX idx_infra_retries_task ON infra_retries(task);
CREATE INDEX idx_model_installs_backend ON model_installs(backend);
CREATE INDEX idx_progress_log_task ON progress_log(task);
CREATE INDEX idx_projects_repo_path ON projects(repo_path);
CREATE INDEX idx_reviews_project ON reviews(project, id DESC);
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
CREATE INDEX idx_task_deps_on ON task_deps(depends_on);
CREATE INDEX idx_task_resets_task ON task_resets(task);
INSERT INTO schema_version (version) VALUES (56);
`

// fixtureAllowedFields lists every source field that may be considered for export.
var fixtureAllowedFields = map[string][]string{
	"approvals":          {"effort", "kind", "revision", "approved_by", "at"},
	"attempts":           {"id", "task", "n", "kind", "worktree", "outcome", "fingerprint", "worker_model", "reviewer_model", "started", "finished"},
	"backend_models":     {"backend", "model", "paid", "max_concurrent", "context_tokens", "tier", "tools", "window_tokens", "window_source", "too_big"},
	"backends":           {"name", "host", "api_type", "cli_path", "hosted", "paid", "slots", "retired", "created", "updated", "api_key", "memory_budget_mb", "window_cap_tokens", "duty_percent", "metered", "daily_token_cap", "monthly_token_cap"},
	"baselines":          {"id", "effort", "commit_sha", "report_json", "at"},
	"botchat_state":      {"key", "value"},
	"decision_inbox":     {"id", "effort", "task", "ruling_id", "proposed_by", "proposed_text", "status", "created"},
	"documents":          {"effort", "kind", "revision", "json", "created_by", "created"},
	"efforts":            {"id", "project", "title", "status", "run_state", "integration_branch", "base_commit", "yolo", "deliberate", "budget_tokens", "budget_seconds", "priority", "start_condition", "created", "updated"},
	"events":             {"id", "ts", "actor", "action", "subject_type", "subject_id", "detail_json"},
	"frd_parts":          {"effort", "n", "title", "summary", "json", "tokens", "started_effort"},
	"infra_retries":      {"id", "task", "stage", "reason", "at"},
	"model_checks":       {"backend", "model", "ok", "class", "message", "millis", "checked"},
	"model_hold":         {"backend", "model"},
	"model_installs":     {"id", "backend", "model", "tier", "state", "status", "completed", "total", "error", "started", "finished"},
	"model_rest":         {"backend", "model", "until", "reason", "streak", "since"},
	"overrides":          {"task", "actor", "reason", "at"},
	"peer_inbound":       {"peer_name", "key_hash"},
	"peer_pairing_codes": {"code_hash", "name", "expires", "used", "created"},
	"peers":              {"name", "base_url", "host_header", "enabled", "protocol", "remote_build", "paired_at", "last_seen", "last_ok", "last_error", "insecure_skip_verify", "delegable_json"},
	"progress_log":       {"id", "task", "attempt", "entry", "at"},
	"project_limits":     {"project", "key", "value"},
	"project_plugins":    {"project", "name", "version"},
	"projects":           {"slug", "repo_path", "model_scope", "feedback_cmds_json", "created", "updated", "definition_of_done_json", "cleanup_enabled", "toolchains_json", "feedback_env_json", "verify_in_copy", "sandbox", "docker_image", "docker_network", "docker_mounts_json", "docker_selinux", "worker_env_json", "base_branch", "max_running_efforts"},
	"queues":             {"id", "effort", "revision", "hash", "status", "approved_by", "approved_at"},
	"reviewer_evals":     {"backend", "model", "layer", "case_id", "variant", "run", "outcome", "detail", "millis", "ran"},
	"reviews":            {"id", "project", "repo_path", "branch", "base", "commit_sha", "task_id", "title", "objective", "acceptance", "exclusions", "author_model", "author_family", "state", "verify_json", "verdict", "findings", "reviewer_backend", "reviewer_model", "notify_room", "notify_prefix", "error", "created", "finished"},
	"role_candidates":    {"scope", "project_id", "role", "position", "backend", "model"},
	"schema_version":     {"version"},
	"seat_tasks":         {"id", "title", "objective", "acceptance", "exclusions", "eligible_seats", "eligible_kinds", "priority", "state", "created", "updated", "fed_to", "fed_at", "done_at"},
	"service_hold":       {"id", "reason", "since", "paused", "restart"},
	"settings":           {"key", "value"},
	"stages":             {"id", "attempt", "effort", "role", "backend", "model", "lane_job_id", "queue_hash", "state", "outcome", "raw_output", "parsed_json", "prompt_path", "started", "finished", "tokens", "relaxations_json"},
	"strike_resets":      {"backend", "model", "role", "at"},
	"task_deps":          {"task", "depends_on"},
	"task_resets":        {"id", "task", "after_attempt_id", "after_infra_id", "clean", "actor", "at"},
	"tasks":              {"id", "queue", "task_key", "phase", "title", "prompt", "acceptance_json", "files_touched_json", "waiting_reason", "toolchains_json"},
}

var fixtureAllowedIndexes = map[string]struct{ table, definition string }{
	"idx_attempts_one_open":      {"attempts", `CREATE UNIQUE INDEX idx_attempts_one_open ON attempts(task) WHERE outcome = ''`},
	"idx_baselines_effort":       {"baselines", `CREATE INDEX idx_baselines_effort ON baselines(effort)`},
	"idx_decision_inbox_pending": {"decision_inbox", `CREATE INDEX idx_decision_inbox_pending ON decision_inbox(status) WHERE status = 'pending'`},
	"idx_efforts_one_active":     {"efforts", `CREATE UNIQUE INDEX idx_efforts_one_active ON efforts(project) WHERE status NOT IN ('complete', 'abandoned')`},
	"idx_events_subject":         {"events", `CREATE INDEX idx_events_subject ON events(subject_type, subject_id, id)`},
	"idx_infra_retries_task":     {"infra_retries", `CREATE INDEX idx_infra_retries_task ON infra_retries(task)`},
	"idx_model_installs_backend": {"model_installs", `CREATE INDEX idx_model_installs_backend ON model_installs(backend)`},
	"idx_progress_log_task":      {"progress_log", `CREATE INDEX idx_progress_log_task ON progress_log(task)`},
	"idx_projects_repo_path":     {"projects", `CREATE INDEX idx_projects_repo_path ON projects(repo_path)`},
	"idx_reviews_project":        {"reviews", `CREATE INDEX idx_reviews_project ON reviews(project, id DESC)`},
	"idx_stages_attempt":         {"stages", `CREATE INDEX idx_stages_attempt ON stages(attempt)`},
	"idx_stages_effort":          {"stages", `CREATE INDEX idx_stages_effort ON stages(effort)`},
	"idx_stages_open":            {"stages", `CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done'`},
	"idx_task_deps_on":           {"task_deps", `CREATE INDEX idx_task_deps_on ON task_deps(depends_on)`},
	"idx_task_resets_task":       {"task_resets", `CREATE INDEX idx_task_resets_task ON task_resets(task)`},
}

// validateFixtureSourceSchema rejects schema drift before any source data is read.
// SQLite's internal autoindexes and sqlite_sequence are implementation objects;
// all application tables and explicit indexes must be in the fixed contract.
func validateFixtureSourceSchema(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT type, name, tbl_name, sql FROM sqlite_schema WHERE substr(name, 1, 7) <> 'sqlite_'`)
	if err != nil {
		return fmt.Errorf("inspect source schema: %w", err)
	}
	seen := make(map[string]bool)
	for rows.Next() {
		var kind, name, table string
		var definition sql.NullString
		if err := rows.Scan(&kind, &name, &table, &definition); err != nil {
			rows.Close()
			return fmt.Errorf("read source schema: %w", err)
		}
		switch kind {
		case "table":
			if _, ok := fixtureAllowedFields[name]; !ok || name != table || !definition.Valid || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(definition.String)), "CREATE VIRTUAL TABLE") {
				rows.Close()
				return fmt.Errorf("unexpected source table %q", name)
			}
			seen[name] = true
		case "index":
			if expected, ok := fixtureAllowedIndexes[name]; !ok || expected.table != table || !definition.Valid || expected.definition != definition.String {
				rows.Close()
				return fmt.Errorf("unexpected source index %q on %q", name, table)
			}
		default:
			rows.Close()
			return fmt.Errorf("unexpected source %s %q", kind, name)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read source schema: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close source schema: %w", err)
	}
	for table, fields := range fixtureAllowedFields {
		if !seen[table] {
			return fmt.Errorf("missing source table %q", table)
		}
		allowed := make(map[string]bool, len(fields))
		for _, field := range fields {
			allowed[field] = true
		}
		columns, err := db.QueryContext(ctx, `SELECT name, hidden FROM pragma_table_xinfo(?)`, table)
		if err != nil {
			return fmt.Errorf("inspect source table %q: %w", table, err)
		}
		for columns.Next() {
			var name string
			var hidden int
			if err := columns.Scan(&name, &hidden); err != nil {
				columns.Close()
				return fmt.Errorf("read source table %q: %w", table, err)
			}
			if !allowed[name] || hidden != 0 {
				columns.Close()
				return fmt.Errorf("unexpected source column %q in %q", name, table)
			}
			delete(allowed, name)
		}
		if err := columns.Err(); err != nil {
			columns.Close()
			return fmt.Errorf("read source table %q: %w", table, err)
		}
		if err := columns.Close(); err != nil {
			return fmt.Errorf("close source table %q: %w", table, err)
		}
		if len(allowed) != 0 {
			return fmt.Errorf("missing source columns in %q", table)
		}
	}
	return nil
}
